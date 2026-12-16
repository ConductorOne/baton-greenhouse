package connector

import (
	"context"
	"testing"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	cfg "github.com/conductorone/baton-greenhouse/pkg/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// An empty auth method and the API token group use v1; the OAuth group uses v3;
// anything else is a configuration error rather than a silent fallback.
func TestNewSelectsClientByAuthMethod(t *testing.T) {
	ctx := context.Background()
	conf := &cfg.Greenhouse{Username: "token", GreenhouseClientId: "id", GreenhouseClientSecret: "secret", BaseUrl: "http://127.0.0.1:1"}

	for _, method := range []string{"", cfg.APITokenGroup} {
		c, err := New(ctx, conf, method)
		if err != nil {
			t.Fatalf("auth method %q: %v", method, err)
		}
		if _, ok := c.client.(*client.V1Client); !ok {
			t.Fatalf("auth method %q: expected V1Client, got %T", method, c.client)
		}
	}

	c, err := New(ctx, conf, cfg.OAuthClientCredsGroup)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.client.(*client.V3Client); !ok {
		t.Fatalf("expected V3Client, got %T", c.client)
	}

	if _, err := New(ctx, conf, "oauth"); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unknown auth method should be InvalidArgument, got %v", err)
	}
}

func TestRoleGrantNotSupported(t *testing.T) {
	ent := roleGrant(roleTypeSiteAdmin, "42").GetEntitlement()
	_, err := newRoleBuilder(&fakeClient{}).Grant(context.Background(), nil, ent)
	if status.Code(err) != codes.Unimplemented {
		t.Fatalf("expected Unimplemented, got %v", err)
	}
}
