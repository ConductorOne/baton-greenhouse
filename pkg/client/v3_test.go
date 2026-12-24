package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// v3 pagination: filters and per_page go on the first request only; the next page
// is the Link header's rel="next" URL, which carries only an opaque cursor.
// https://harvestdocs.greenhouse.io/docs/pagination
func TestV3ClientPaginationAndFilters(t *testing.T) {
	ctx := context.Background()

	var mu sync.Mutex
	var seen []url.Values

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"token_type": "Bearer", "access_token": "jwt", "expires_in": 3600})
	})
	mux.HandleFunc("/v3/user_job_permissions", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		seen = append(seen, q)
		mu.Unlock()

		if q.Get("cursor") != "" && len(q) != 1 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if q.Get("cursor") == "" {
			w.Header().Set("Link", `<http://`+r.Host+`/v3/user_job_permissions?cursor=abc>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "job_id": 10, "user_id": 7, "role_id": 3}})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 2, "job_id": 11, "user_id": 7, "role_id": 4}})
	})
	mux.HandleFunc("/v3/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("per_page") != "500" {
			t.Errorf("expected per_page=500, got %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "primary_email": "u@example.com", "deactivated": true}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	tokens := JobPermissionPaginationTokens{}
	var all []int
	for tokens.JobPermissionsToken != RequestCompleted {
		perms, _, err := c.ListUserJobPermissions(ctx, &tokens, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range perms {
			all = append(all, p.RoleID)
		}
	}
	if len(all) != 2 || all[0] != 3 || all[1] != 4 {
		t.Fatalf("expected role ids [3 4] across two pages, got %v", all)
	}

	if len(seen) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(seen))
	}
	if seen[0].Get("user_ids") != "7" || seen[0].Get("per_page") != "500" || seen[0].Has("user_id") {
		t.Fatalf("first page should filter with user_ids and per_page, got %v", seen[0])
	}
	if len(seen[1]) != 1 || seen[1].Get("cursor") != "abc" {
		t.Fatalf("next page should carry only the cursor, got %v", seen[1])
	}

	users, _, next, err := c.ListUsers(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].ID != 7 || users[0].PrimaryEmail != "u@example.com" || !users[0].Deactivated || next != "" {
		t.Fatalf("unexpected users %+v, next %q", users, next)
	}
}

// Token endpoint failures come back with gRPC codes the SDK acts on: temporary
// failures are retryable (Unavailable), bad credentials are Unauthenticated.
func TestV3TokenErrorCodes(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   codes.Code
	}{
		{"server error is retryable", http.StatusServiceUnavailable, `{}`, codes.Unavailable},
		{"rate limited is retryable", http.StatusTooManyRequests, `{}`, codes.Unavailable},
		{"bad credentials", http.StatusUnauthorized, `{"error":"invalid_client"}`, codes.Unauthenticated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/token" {
					t.Errorf("unexpected request to %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c, err := NewV3(ctx, "id", "secret", "", srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, err = c.ListUsers(ctx, "")
			if got := status.Code(err); got != tc.want {
				t.Fatalf("expected %s, got %s (%v)", tc.want, got, err)
			}
		})
	}
}

// The token request carries the client credentials as Basic auth and the acting
// user as sub; a 401 from the API drops the cached token so the next call gets a new one.
func TestV3TokenRequestAndRefreshOn401(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	tokenCalls := 0
	usersCalls := 0

	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "id" || pass != "secret" {
			t.Errorf("token request missing client credentials")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("sub") != "99" {
			t.Errorf("unexpected token form %v", r.PostForm)
		}
		mu.Lock()
		tokenCalls++
		n := tokenCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "jwt-" + strconv.Itoa(n), "expires_in": 3600})
	})
	mux.HandleFunc("/v3/users", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		usersCalls++
		first := usersCalls == 1
		mu.Unlock()
		if first {
			if r.Header.Get("Authorization") != "Bearer jwt-1" {
				t.Errorf("unexpected auth header on first call")
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer jwt-2" {
			t.Errorf("expected a refreshed token after the 401")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":1}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "99", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.ListUsers(ctx, ""); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated from the 401, got %v", err)
	}
	if _, _, _, err := c.ListUsers(ctx, ""); err != nil {
		t.Fatalf("second call should succeed with a new token: %v", err)
	}
	if tokenCalls != 2 {
		t.Fatalf("expected 2 token requests, got %d", tokenCalls)
	}
}

// A 401 on a cached token (revoked or rotated early) is retried once with a new
// token, so the call succeeds. If the new token is rejected too, the 401 is returned
// without further retries.
func TestV3RetriesOnceAfter401OnCachedToken(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	tokenCalls, usersCalls := 0, 0
	accepted := "jwt-1"
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		tokenCalls++
		n := tokenCalls
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "jwt-" + strconv.Itoa(n), "expires_in": 3600})
	})
	mux.HandleFunc("/v3/users", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		usersCalls++
		ok := r.Header.Get("Authorization") == "Bearer "+accepted
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":1}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.ListUsers(ctx, ""); err != nil {
		t.Fatalf("first call: %v", err)
	}

	// The cached jwt-1 is revoked; Greenhouse now accepts only the next token.
	mu.Lock()
	accepted = "jwt-2"
	mu.Unlock()
	// Distinct URLs per call: uhttp caches successful GETs.
	if _, _, _, err := c.ListUsers(ctx, srv.URL+"/v3/users?cursor=b"); err != nil {
		t.Fatalf("call after revocation should succeed on retry: %v", err)
	}
	if tokenCalls != 2 || usersCalls != 3 {
		t.Fatalf("token calls = %d, users calls = %d; want 2 and 3", tokenCalls, usersCalls)
	}

	// Every token is now rejected: one retry, then the 401 comes back.
	mu.Lock()
	accepted = "none"
	mu.Unlock()
	if _, _, _, err := c.ListUsers(ctx, srv.URL+"/v3/users?cursor=c"); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated, got %v", err)
	}
	if tokenCalls != 3 || usersCalls != 5 {
		t.Fatalf("token calls = %d, users calls = %d; want 3 and 5", tokenCalls, usersCalls)
	}
}
