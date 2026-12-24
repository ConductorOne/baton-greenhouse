package client

import (
	"context"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
)

// Client is the set of Greenhouse Harvest operations the connector uses.
// It is implemented by V1Client (legacy API token, Harvest v1) and V3Client
// (OAuth client credentials, Harvest v3). Both return the same models, so the
// connector does not need to know which API version it is talking to.
type Client interface {
	ListUsers(ctx context.Context, next string) ([]models.User, *v2.RateLimitDescription, string, error)
	CreateUserAccount(ctx context.Context, email, firstName, lastName string) (*models.User, error)
	// RevokeUserSiteAdmin demotes the user to Basic in both API versions, which also
	// removes their job and future job permissions. It cannot be undone through the API.
	RevokeUserSiteAdmin(ctx context.Context, id int) error
	ListUserJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.JobPermission, *v2.RateLimitDescription, error)
	ListFutureJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.FutureJobPermission, *v2.RateLimitDescription, error)
	ListUserRoles(ctx context.Context, nextPageURL string) ([]models.UserRole, *v2.RateLimitDescription, string, error)
}

var (
	_ Client = (*V1Client)(nil)
	_ Client = (*V3Client)(nil)
)
