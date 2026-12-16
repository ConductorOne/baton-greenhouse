package connector

import (
	"context"
	"testing"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeClient struct {
	client.Client
	revoked []int
}

func (f *fakeClient) RevokeUserSiteAdmin(_ context.Context, id int) error {
	f.revoked = append(f.revoked, id)
	return nil
}

func roleGrant(roleID, userID string) *v2.Grant {
	return &v2.Grant{
		Entitlement: &v2.Entitlement{
			Resource: &v2.Resource{Id: &v2.ResourceId{ResourceType: roleResourceType.Id, Resource: roleID}},
		},
		Principal: &v2.Resource{Id: &v2.ResourceId{ResourceType: userResourceType.Id, Resource: userID}},
	}
}

func TestRevokeOnlySiteAdmin(t *testing.T) {
	ctx := context.Background()
	fc := &fakeClient{}
	b := newRoleBuilder(fc)

	if _, err := b.Revoke(ctx, roleGrant(roleTypeSiteAdmin, "42")); err != nil {
		t.Fatalf("site admin revoke: %v", err)
	}
	if len(fc.revoked) != 1 || fc.revoked[0] != 42 {
		t.Fatalf("expected one site admin revoke for user 42, got %v", fc.revoked)
	}

	for _, roleID := range []string{"123", "future-job:123"} {
		_, err := b.Revoke(ctx, roleGrant(roleID, "42"))
		if status.Code(err) != codes.Unimplemented {
			t.Fatalf("revoke of role %q: expected Unimplemented, got %v", roleID, err)
		}
	}
	if len(fc.revoked) != 1 {
		t.Fatalf("job admin / future job revokes must not demote the user, got calls %v", fc.revoked)
	}
}
