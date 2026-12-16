package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Every v3 list endpoint maps Greenhouse failures to codes the SDK acts on.
// A 404 on a collection is FailedPrecondition so a sync never reads it as "empty".
func TestV3ListEndpointErrorCodes(t *testing.T) {
	statuses := []struct {
		status int
		want   codes.Code
	}{
		{http.StatusForbidden, codes.PermissionDenied},
		{http.StatusNotFound, codes.FailedPrecondition},
		{http.StatusTooManyRequests, codes.Unavailable},
		{http.StatusInternalServerError, codes.Unavailable},
	}
	calls := map[string]func(ctx context.Context, c *V3Client) error{
		"users": func(ctx context.Context, c *V3Client) error {
			_, _, _, err := c.ListUsers(ctx, "")
			return err
		},
		"user_roles": func(ctx context.Context, c *V3Client) error {
			_, _, _, err := c.ListUserRoles(ctx, "")
			return err
		},
		"user_job_permissions": func(ctx context.Context, c *V3Client) error {
			_, _, err := c.ListUserJobPermissions(ctx, &JobPermissionPaginationTokens{}, 7)
			return err
		},
		"future_job_permissions": func(ctx context.Context, c *V3Client) error {
			_, _, err := c.ListFutureJobPermissions(ctx, &JobPermissionPaginationTokens{}, 7)
			return err
		},
	}
	for endpoint, call := range calls {
		for _, st := range statuses {
			t.Run(endpoint+"/"+http.StatusText(st.status), func(t *testing.T) {
				ctx := context.Background()
				mux := http.NewServeMux()
				mux.HandleFunc("/token", v3TokenHandler)
				mux.HandleFunc("/v3/"+endpoint, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(st.status)
					_, _ = w.Write([]byte(`{"message":"nope"}`))
				})
				srv := httptest.NewServer(mux)
				defer srv.Close()

				c, err := NewV3(ctx, "id", "secret", "", srv.URL)
				if err != nil {
					t.Fatal(err)
				}
				if got := status.Code(call(ctx, c)); got != st.want {
					t.Fatalf("expected %s, got %s", st.want, got)
				}
			})
		}
	}
}

// Greenhouse's error message appears in the error exactly once.
func TestAPIErrorDetailNotRepeated(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"errors":[{"message":"Email is taken","field":"email"}]}`))
	}))
	defer srv.Close()

	c, err := NewV1(ctx, "token", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = c.ListUsers(ctx, "")
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := strings.Count(err.Error(), "Email is taken (field: email)"); n != 1 {
		t.Fatalf("expected the API detail once, got %d times: %v", n, err)
	}
}

// v1's per-user permission endpoints keep NotFound: there a 404 means that user is gone.
func TestV1PerUserNotFoundKept(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Resource not found"}`))
	}))
	defer srv.Close()

	c, err := NewV1(ctx, "token", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = c.ListUserJobPermissions(ctx, &JobPermissionPaginationTokens{}, 7)
	if status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}
	if _, _, _, err := c.ListUserRoles(ctx, ""); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition for a collection 404, got %v", err)
	}
}

// v3 user roles decode role_type and follow the cursor to a second page.
func TestV3ListUserRolesTwoPages(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", v3TokenHandler)
	mux.HandleFunc("/v3/user_roles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("cursor") == "" {
			w.Header().Set("Link", `<http://`+r.Host+`/v3/user_roles?cursor=p2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "name": "Job Admin: Standard", "role_type": "job_admin"}})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 2, "name": "Interviewer", "role_type": "deprecated_interviewer"}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	roles, _, next, err := c.ListUserRoles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].RoleType != "job_admin" || next == "" {
		t.Fatalf("unexpected first page %+v next %q", roles, next)
	}
	roles, _, next, err = c.ListUserRoles(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].RoleType != "deprecated_interviewer" || next != "" {
		t.Fatalf("unexpected second page %+v next %q", roles, next)
	}
}

// A v3 validation error, whose "errors" entries are strings or {field: message}
// objects, reaches the caller as Greenhouse's message.
func TestV3ValidationErrorMessage(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", v3TokenHandler)
	mux.HandleFunc("/v3/users", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"Unprocessable Content","errors":[{"primary_email":"has already been taken"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.CreateUserAccount(ctx, "a@example.com", "A", "B")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "has already been taken (field: primary_email)") || strings.Contains(err.Error(), "unmarshal") {
		t.Fatalf("unexpected error text: %v", err)
	}
}
