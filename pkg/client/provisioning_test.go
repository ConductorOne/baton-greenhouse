package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func v3TokenHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "jwt", "expires_in": 3600})
}

// POST /v3/users takes primary_email and rejects unknown properties.
// https://harvestdocs.greenhouse.io/reference/post_v3-users
func TestV3CreateUserAccountBody(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", v3TokenHandler)
	mux.HandleFunc("/v3/users", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		allowed := map[string]bool{"first_name": true, "last_name": true, "primary_email": true, "send_email_invite": true}
		for k := range body {
			if !allowed[k] {
				t.Errorf("unexpected property %q in create body", k)
			}
		}
		if body["primary_email"] != "new@example.com" || body["first_name"] != "New" || body["last_name"] != "User" {
			t.Errorf("unexpected create body %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 99, "first_name": "New", "last_name": "User", "primary_email": "new@example.com"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	user, err := c.CreateUserAccount(ctx, "new@example.com", "New", "User")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != 99 || user.PrimaryEmail != "new@example.com" {
		t.Fatalf("unexpected created user %+v", user)
	}
}

// revoke_permissions answers 204 with no body, which is success.
// https://harvestdocs.greenhouse.io/reference/post_v3-users-id-revoke-permissions
func TestV3RevokeUserSiteAdminNoContent(t *testing.T) {
	ctx := context.Background()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/token", v3TokenHandler)
	mux.HandleFunc("/v3/users/42/revoke_permissions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV3(ctx, "id", "secret", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeUserSiteAdmin(ctx, 42); err != nil {
		t.Fatalf("204 from revoke_permissions should be success: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected one revoke request, got %d", hits.Load())
	}
}

// PATCH users/permission_level answers {"success": true} and needs On-Behalf-Of.
// https://developers.greenhouse.io/harvest.html#patch-change-user-permission-level
func TestV1RevokeUserSiteAdminSuccessBody(t *testing.T) {
	ctx := context.Background()
	var patched atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("email") != "admin@example.com" {
			t.Errorf("unexpected lookup %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "site_admin": true}})
	})
	mux.HandleFunc("/v1/users/permission_level", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.Header.Get("On-Behalf-Of") != "7" {
			t.Errorf("unexpected %s with On-Behalf-Of %q", r.Method, r.Header.Get("On-Behalf-Of"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["level"] != "basic" {
			t.Errorf("unexpected body %v", body)
		}
		patched.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success": true}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, err := NewV1(ctx, "token", "admin@example.com", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeUserSiteAdmin(ctx, 42); err != nil {
		t.Fatalf("200 {\"success\": true} should be success: %v", err)
	}
	if patched.Load() != 1 {
		t.Fatalf("expected one PATCH, got %d", patched.Load())
	}
}
