package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newV1TestServer(t *testing.T) (*httptest.Server, *http.Header) {
	t.Helper()
	var lastCreate http.Header

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/users", func(w http.ResponseWriter, r *http.Request) {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("tok:"))
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost:
			lastCreate = r.Header.Clone()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 99, "first_name": "New", "primary_email_address": "new@example.com"})
		case r.URL.Query().Get("email") != "":
			// The v1 list endpoint returns an array even when filtered by email.
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "site_admin": true, "primary_email_address": r.URL.Query().Get("email")}})
		case r.URL.Query().Get("page") == "2":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 2, "primary_email_address": "b@example.com"}})
		default:
			w.Header().Set("Link", `<http://`+r.Host+`/v1/users?page=2&per_page=500>; rel="next", <http://`+r.Host+`/v1/users?page=2&per_page=500>; rel="last"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "first_name": "A", "primary_email_address": "a@example.com", "disabled": true}})
		}
	})
	mux.HandleFunc("/v1/user_roles", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 5, "type": "job_admin", "name": "Recruiter"}})
	})
	mux.HandleFunc("/v1/users/1/permissions/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 3, "job_id": 4, "user_role_id": 5}})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &lastCreate
}

func TestV1ClientMapsToSharedModels(t *testing.T) {
	ctx := context.Background()
	srv, lastCreate := newV1TestServer(t)

	c, err := NewV1(ctx, "tok", "admin@example.com", srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	users, _, next, err := c.ListUsers(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].PrimaryEmail != "a@example.com" || !users[0].Deactivated {
		t.Fatalf("v1 user not mapped to shared model: %+v", users)
	}
	if next == "" {
		t.Fatal("expected a next page link")
	}
	users, _, next, err = c.ListUsers(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].ID != 2 || next != "" {
		t.Fatalf("unexpected second page: %+v next=%q", users, next)
	}

	roles, _, _, err := c.ListUserRoles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 1 || roles[0].RoleType != "job_admin" {
		t.Fatalf("v1 role type not mapped: %+v", roles)
	}

	tokens := JobPermissionPaginationTokens{}
	perms, _, err := c.ListUserJobPermissions(ctx, &tokens, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(perms) != 1 || perms[0].RoleID != 5 || perms[0].UserID != 1 {
		t.Fatalf("v1 job permission not mapped: %+v", perms)
	}
	if tokens.JobPermissionsToken != RequestCompleted {
		t.Fatalf("expected job permissions to be completed, got %q", tokens.JobPermissionsToken)
	}

	created, err := c.CreateUserAccount(ctx, "new@example.com", "New", "User")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != 99 || created.PrimaryEmail != "new@example.com" {
		t.Fatalf("created user not mapped: %+v", created)
	}
	if got := lastCreate.Get("On-Behalf-Of"); got != "7" {
		t.Fatalf("expected On-Behalf-Of to be the Site Admin's ID 7, got %q", got)
	}
}
