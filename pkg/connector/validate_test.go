package connector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cfg "github.com/conductorone/baton-greenhouse/pkg/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// greenhouseStub answers the token endpoint and the v1/v3 user roles and users
// endpoints. tokenStatus and rolesStatus pick the HTTP status of each; 200 means
// success. usersBody is the users page.
func greenhouseStub(t *testing.T, tokenStatus, rolesStatus int, usersBody string) (*httptest.Server, *int) {
	t.Helper()
	rolesCalls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if tokenStatus != http.StatusOK {
			w.WriteHeader(tokenStatus)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer","expires_in":3600}`))
	})
	roles := func(w http.ResponseWriter, _ *http.Request) {
		rolesCalls++
		w.Header().Set("Content-Type", "application/json")
		if rolesStatus != http.StatusOK {
			w.WriteHeader(rolesStatus)
			_, _ = w.Write([]byte(`{"message":"nope"}`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":1,"name":"Job Admin: Standard","role_type":"job_admin","type":"job_admin"}]`))
	}
	users := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(usersBody))
	}
	mux.HandleFunc("/v3/users", users)
	mux.HandleFunc("/v1/users", users)
	mux.HandleFunc("/v3/user_roles", roles)
	mux.HandleFunc("/v1/user_roles", roles)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &rolesCalls
}

const oneUser = `[{"id":1,"first_name":"Ada","last_name":"Admin","primary_email":"ada@example.com"}]`

// Validate exercises the credentials for both auth methods and surfaces the
// failure codes setup needs: bad credentials and a missing scope.
func TestValidateExercisesCredentials(t *testing.T) {
	cases := []struct {
		name        string
		authMethod  string
		tokenStatus int
		rolesStatus int
		usersBody   string
		want        codes.Code
		wantCalls   int
	}{
		{"v3 ok", cfg.OAuthClientCredsGroup, http.StatusOK, http.StatusOK, oneUser, codes.OK, 1},
		{"v3 bad client credentials", cfg.OAuthClientCredsGroup, http.StatusUnauthorized, http.StatusOK, oneUser, codes.Unauthenticated, 0},
		{"v3 missing scope", cfg.OAuthClientCredsGroup, http.StatusOK, http.StatusForbidden, oneUser, codes.PermissionDenied, 1},
		{"v3 on-behalf-of user not a Site Admin", cfg.OAuthClientCredsGroup, http.StatusOK, http.StatusOK, `[]`, codes.FailedPrecondition, 1},
		{"v1 ok", "", http.StatusOK, http.StatusOK, oneUser, codes.OK, 1},
		{"v1 bad API key", cfg.APITokenGroup, http.StatusOK, http.StatusUnauthorized, oneUser, codes.Unauthenticated, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv, calls := greenhouseStub(t, tc.tokenStatus, tc.rolesStatus, tc.usersBody)
			conf := &cfg.Greenhouse{Username: "key", GreenhouseClientId: "id", GreenhouseClientSecret: "secret", BaseUrl: srv.URL}

			c, err := New(ctx, conf, tc.authMethod)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Validate(ctx)
			if got := status.Code(err); got != tc.want {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
			if err != nil && !strings.HasPrefix(err.Error(), "baton-greenhouse: ") {
				t.Fatalf("error lacks connector prefix: %v", err)
			}
			if *calls != tc.wantCalls {
				t.Fatalf("expected %d user roles calls, got %d", tc.wantCalls, *calls)
			}
		})
	}
}
