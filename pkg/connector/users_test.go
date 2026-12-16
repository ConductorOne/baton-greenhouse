package connector

import (
	"context"
	"testing"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/pagination"
)

// permsClient records which user's permissions were listed.
type permsClient struct {
	client.Client
	listedFor []int
}

func (p *permsClient) ListUserJobPermissions(_ context.Context, tokens *client.JobPermissionPaginationTokens, userID int) ([]models.JobPermission, *v2.RateLimitDescription, error) {
	p.listedFor = append(p.listedFor, userID)
	tokens.JobPermissionsToken = client.RequestCompleted
	return []models.JobPermission{{ID: 1, JobID: 10, UserID: userID, RoleID: 3}}, nil, nil
}

func (p *permsClient) ListFutureJobPermissions(_ context.Context, tokens *client.JobPermissionPaginationTokens, userID int) ([]models.FutureJobPermission, *v2.RateLimitDescription, error) {
	tokens.FutureJobPermissionsToken = client.RequestCompleted
	return nil, nil, nil
}

// Grants reads is_admin from the user resource List built, without fetching the user again.
func TestUserGrantsUsesStoredProfile(t *testing.T) {
	ctx := context.Background()

	admin, err := parseIntoUserResource(models.User{ID: 5, SiteAdmin: true, FirstName: "A", LastName: "B"})
	if err != nil {
		t.Fatal(err)
	}
	pc := &permsClient{}
	grants, _, _, err := newUserBuilder(pc).Grants(ctx, admin, &pagination.Token{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].GetEntitlement().GetResource().GetId().GetResource() != roleTypeSiteAdmin {
		t.Fatalf("site admin should get only the site_admin grant, got %v", grants)
	}
	if len(pc.listedFor) != 0 {
		t.Fatalf("site admin should not list job permissions, listed for %v", pc.listedFor)
	}

	basic, err := parseIntoUserResource(models.User{ID: 6, FirstName: "C", LastName: "D"})
	if err != nil {
		t.Fatal(err)
	}
	grants, _, _, err = newUserBuilder(pc).Grants(ctx, basic, &pagination.Token{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.listedFor) != 1 || pc.listedFor[0] != 6 {
		t.Fatalf("expected job permissions listed for user 6, got %v", pc.listedFor)
	}
	if len(grants) != 1 || grants[0].GetEntitlement().GetResource().GetId().GetResource() != "3" {
		t.Fatalf("expected one grant on role 3, got %v", grants)
	}
}
