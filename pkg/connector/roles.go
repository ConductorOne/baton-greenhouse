package connector

import (
	"context"
	"fmt"
	"strconv"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	"github.com/conductorone/baton-sdk/pkg/pagination"
	"github.com/conductorone/baton-sdk/pkg/types/entitlement"
	resourceSdk "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type roleBuilder struct {
	client client.Client
}

const (
	rolePermissionName = "assigned"

	// User Roles can be type 'interviewer' or 'job_admin' (Harvest v1), or
	// 'deprecated_interviewer', 'job_admin' or 'site_admin' (Harvest v3).
	roleTypeJobAdmin = "job_admin"

	// This is a constant used to map the Entitlement created for the Site Admins.
	roleTypeSiteAdmin = "site_admin"
)

func (b *roleBuilder) ResourceType(_ context.Context) *v2.ResourceType {
	return roleResourceType
}

func (b *roleBuilder) List(ctx context.Context, _ *v2.ResourceId, pToken *pagination.Token) ([]*v2.Resource, string, annotations.Annotations, error) {
	var roleResources []*v2.Resource
	var outAnnotations annotations.Annotations
	logger := ctxzap.Extract(ctx)
	userRoles, rateLimitData, nextPageURL, err := b.client.ListUserRoles(ctx, pToken.Token)
	if err != nil {
		if rateLimitData != nil {
			outAnnotations.WithRateLimiting(rateLimitData)
		}
		return nil, "", outAnnotations, fmt.Errorf("baton-greenhouse: failed to list user roles: %w", err)
	}

	for _, userRole := range userRoles {
		// Only the roles of type "Job Admin" will be created.
		if userRole.RoleType != roleTypeJobAdmin {
			continue
		}

		newRoleResource, err := createRoleResource(
			strconv.Itoa(userRole.ID),
			userRole.Name,
			userRole.RoleType,
		)
		if err != nil {
			logger.Debug(
				fmt.Sprintf("Role resource creation failed. UserRoleID: %d; UserRoleType: %s", userRole.ID, userRole.RoleType),
				zap.Error(err),
			)
			return nil, "", nil, fmt.Errorf("baton-greenhouse: failed to build role resource: %w", err)
		}
		roleResources = append(roleResources, newRoleResource)

		// Creates the entitlement for the future job permission.
		newRoleResource, err = createRoleResource(
			fmt.Sprintf("future-job:%d", userRole.ID),
			fmt.Sprintf("Future Job: %s", userRole.Name),
			userRole.RoleType,
		)
		if err != nil {
			logger.Debug(
				fmt.Sprintf("Role resource (future-job) creation failed. UserRoleID: %d; UserRoleType: %s", userRole.ID, userRole.RoleType),
				zap.Error(err),
			)
			return nil, "", nil, fmt.Errorf("baton-greenhouse: failed to build future job role resource: %w", err)
		}
		roleResources = append(roleResources, newRoleResource)
	}

	// Creates the Role Resource for the 'Site Admin'
	siteAdminResource, err := createRoleResource(
		"site_admin",
		"Site Admin",
		roleTypeSiteAdmin,
	)
	if err != nil {
		return nil, "", nil, fmt.Errorf("baton-greenhouse: failed to build site admin role resource: %w", err)
	}

	roleResources = append(roleResources, siteAdminResource)

	outAnnotations.WithRateLimiting(rateLimitData)
	return roleResources, nextPageURL, outAnnotations, nil
}

func (b *roleBuilder) Entitlements(_ context.Context, resource *v2.Resource, _ *pagination.Token) ([]*v2.Entitlement, string, annotations.Annotations, error) {
	var roleEntitlements []*v2.Entitlement

	assigmentOptions := []entitlement.EntitlementOption{
		entitlement.WithGrantableTo(userResourceType),
		entitlement.WithDescription(resource.Description),
		entitlement.WithDisplayName(resource.DisplayName),
	}

	roleEntitlements = append(roleEntitlements, entitlement.NewPermissionEntitlement(resource, rolePermissionName, assigmentOptions...))

	return roleEntitlements, "", nil, nil
}

// Grants function is implemented in the users.go file.
func (b *roleBuilder) Grants(_ context.Context, _ *v2.Resource, _ *pagination.Token) ([]*v2.Grant, string, annotations.Annotations, error) {
	return nil, "", nil, nil
}

// Grant is not supported: job roles are assigned per job (the API needs a job_id
// this entitlement doesn't carry), and Site Admin cannot be granted through the API.
func (b *roleBuilder) Grant(_ context.Context, _ *v2.Resource, entitlement *v2.Entitlement) (annotations.Annotations, error) {
	return nil, status.Errorf(codes.Unimplemented,
		"baton-greenhouse: granting role %q is not supported", entitlement.GetResource().GetId().GetResource())
}

// Revoke removes the Site Admin role from the user. Only the site_admin role is
// revocable. Both API versions do it by demoting the user to Basic, which also
// removes their job and future job permissions; Greenhouse has no call that removes
// only Site Admin, and the demotion cannot be undone through the API.
//
// Job admin and future job role grants are refused rather than revoked, because the
// only calls available would demote the user's whole account instead of removing
// that single role.
func (b *roleBuilder) Revoke(ctx context.Context, grant *v2.Grant) (annotations.Annotations, error) {
	roleID := grant.GetEntitlement().GetResource().GetId().GetResource()
	if roleID != roleTypeSiteAdmin {
		return nil, status.Errorf(codes.Unimplemented,
			"baton-greenhouse: revoking role %q is not supported; only the site admin role can be revoked", roleID)
	}

	id := grant.GetPrincipal().GetId().GetResource()
	userID, err := strconv.Atoi(id)
	if err != nil {
		return nil, fmt.Errorf("baton-greenhouse: failed to convert user ID to int: %w", err)
	}

	err = b.client.RevokeUserSiteAdmin(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("baton-greenhouse: failed to revoke site admin role: %w", err)
	}

	return nil, nil
}

// uniqueRoleIDs returns the distinct role IDs referenced by a list of permissions.
func uniqueRoleIDs[T any](perms []T, roleID func(T) int) []int {
	seen := make(map[int]struct{}, len(perms))
	ids := make([]int, 0, len(perms))
	for _, p := range perms {
		id := roleID(p)
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func createRoleResource(roleID, name, roleType string) (*v2.Resource, error) {
	profile := map[string]interface{}{
		"id":   roleID,
		"name": name,
		"type": roleType,
	}

	return resourceSdk.NewRoleResource(
		name,
		roleResourceType,
		roleID,
		nil,
		resourceSdk.WithResourceProfile(profile),
	)
}

func newRoleBuilder(c client.Client) *roleBuilder {
	return &roleBuilder{
		client: c,
	}
}
