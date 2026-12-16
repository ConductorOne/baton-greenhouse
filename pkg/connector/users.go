package connector

import (
	"context"
	"fmt"
	"strconv"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	"github.com/conductorone/baton-sdk/pkg/connectorbuilder"
	"github.com/conductorone/baton-sdk/pkg/pagination"
	"github.com/conductorone/baton-sdk/pkg/types/grant"
	"github.com/conductorone/baton-sdk/pkg/types/resource"
)

type userBuilder struct {
	client client.Client
}

var _ connectorbuilder.AccountManager = &userBuilder{}

func (b *userBuilder) ResourceType(_ context.Context) *v2.ResourceType {
	return userResourceType
}

func (b *userBuilder) List(ctx context.Context, _ *v2.ResourceId, pToken *pagination.Token) ([]*v2.Resource, string, annotations.Annotations, error) {
	var userResources []*v2.Resource
	var outAnnotations annotations.Annotations

	users, rateLimitData, next, err := b.client.ListUsers(ctx, pToken.Token)
	if err != nil {
		if rateLimitData != nil {
			outAnnotations.WithRateLimiting(rateLimitData)
		}
		return nil, "", outAnnotations, fmt.Errorf("baton-greenhouse: cannot list users: %w", err)
	}

	for _, user := range users {
		userResource, err := parseIntoUserResource(user)
		if err != nil {
			return nil, "", nil, fmt.Errorf("baton-greenhouse: failed to build user resource: %w", err)
		}

		userResources = append(userResources, userResource)
	}

	outAnnotations.WithRateLimiting(rateLimitData)

	return userResources, next, outAnnotations, nil
}

// Entitlements always returns an empty slice for users.
func (b *userBuilder) Entitlements(_ context.Context, _ *v2.Resource, _ *pagination.Token) ([]*v2.Entitlement, string, annotations.Annotations, error) {
	return nil, "", nil, nil
}

// Grants function will create the Grants for the Roles. This should upgrade performance and reduce sync time.
func (b *userBuilder) Grants(ctx context.Context, userResource *v2.Resource, pToken *pagination.Token) ([]*v2.Grant, string, annotations.Annotations, error) {
	// TODO: This functions requests all the Job Permissions of users and creates the Grants for the Roles with that data.
	//  However, users are likely to have assigned roles on jobs that are not 'job_admin' type.
	//  Creating Grants for them will cause trouble since those entitlements won't be found when trying to put the data together.
	//  We could have a cache with the available Roles and validate the IDs of the roles to only create Grants for those
	//  that are actually job admin roles.

	var roleGrants []*v2.Grant
	var outAnnotations annotations.Annotations
	userID := userResource.Id

	tokens, err := client.DeserializeTokens(pToken.Token)
	if err != nil {
		return nil, "", nil, fmt.Errorf("baton-greenhouse: invalid page token: %w", err)
	}

	// is_admin comes from the profile List stored on the resource the SDK passes in.
	isAdmin, ok := resource.GetProfile(userResource).GetFields()["is_admin"]
	if !ok {
		return nil, "", nil, fmt.Errorf("baton-greenhouse: user %s has no is_admin profile field", userResource.GetId().GetResource())
	}

	numericUserID, err := strconv.Atoi(userResource.GetId().GetResource())
	if err != nil {
		return nil, "", nil, fmt.Errorf("baton-greenhouse: invalid user ID %q: %w", userResource.GetId().GetResource(), err)
	}

	if isAdmin.GetBoolValue() {
		roleResource := &v2.Resource{
			Id: &v2.ResourceId{
				ResourceType: roleResourceType.Id,
				Resource:     "site_admin",
			},
		}

		membershipGrant := grant.NewGrant(roleResource, rolePermissionName, userID)
		roleGrants = append(roleGrants, membershipGrant)

		return roleGrants, "", outAnnotations, nil
	}

	// All the Job Permissions of the user will be requested in order to create a grant for any role
	// for which the user has at least one Job with it.
	userJobPermissions, rateLimitData, err := b.client.ListUserJobPermissions(ctx, &tokens, numericUserID)
	if err != nil {
		if rateLimitData != nil {
			outAnnotations.WithRateLimiting(rateLimitData)
		}
		return nil, "", outAnnotations, fmt.Errorf("baton-greenhouse: failed to list job permissions: %w", err)
	}
	outAnnotations.WithRateLimiting(rateLimitData)

	uniqueUserRoleIDs := uniqueRoleIDs(userJobPermissions, func(p models.JobPermission) int { return p.RoleID })
	for _, userRoleID := range uniqueUserRoleIDs {
		roleResource := &v2.Resource{
			Id: &v2.ResourceId{
				ResourceType: roleResourceType.Id,
				Resource:     strconv.Itoa(userRoleID),
			},
		}

		membershipGrant := grant.NewGrant(roleResource, rolePermissionName, userID)
		roleGrants = append(roleGrants, membershipGrant)
	}

	// Retrieves the list of 'Future Job Permissions' assigned to the user.
	// These are Job Permissions that will be granted to the user when a job is created in a particular Department/Office combination.
	userFutureJobPermissions, rateLimitData, err := b.client.ListFutureJobPermissions(ctx, &tokens, numericUserID)
	if err != nil {
		if rateLimitData != nil {
			outAnnotations.WithRateLimiting(rateLimitData)
		}
		return nil, "", outAnnotations, fmt.Errorf("baton-greenhouse: failed to list future job permissions: %w", err)
	}
	outAnnotations.WithRateLimiting(rateLimitData)

	uniqueUserRoleIDs = uniqueRoleIDs(userFutureJobPermissions, func(p models.FutureJobPermission) int { return p.RoleID })
	for _, userRoleID := range uniqueUserRoleIDs {
		futureRoleUserID := fmt.Sprintf("future-job:%d", userRoleID)
		roleResource := &v2.Resource{
			Id: &v2.ResourceId{
				ResourceType: roleResourceType.Id,
				Resource:     futureRoleUserID,
			},
		}

		membershipGrant := grant.NewGrant(roleResource, rolePermissionName, userID)
		roleGrants = append(roleGrants, membershipGrant)
	}

	var nextToken string
	if tokens.JobPermissionsToken == client.RequestCompleted && tokens.FutureJobPermissionsToken == client.RequestCompleted {
		nextToken = ""
	} else {
		nextToken, err = client.SerializeTokens(tokens)
		if err != nil {
			return nil, "", outAnnotations, fmt.Errorf("baton-greenhouse: failed to serialize page token: %w", err)
		}
	}

	return roleGrants, nextToken, outAnnotations, nil
}

// CreateAccountCapabilityDetails returns the account provisioning capabilities of this connector.
// In this case, only account creation without password is supported.
func (b *userBuilder) CreateAccountCapabilityDetails(
	_ context.Context,
) (*v2.CredentialDetailsAccountProvisioning, annotations.Annotations, error) {
	return &v2.CredentialDetailsAccountProvisioning{
		SupportedCredentialOptions: []v2.CapabilityDetailCredentialOption{
			v2.CapabilityDetailCredentialOption_CAPABILITY_DETAIL_CREDENTIAL_OPTION_NO_PASSWORD,
		},
		PreferredCredentialOption: v2.CapabilityDetailCredentialOption_CAPABILITY_DETAIL_CREDENTIAL_OPTION_NO_PASSWORD,
	}, nil, nil
}

func (b *userBuilder) CreateAccount(
	ctx context.Context,
	accountInfo *v2.AccountInfo,
	_ *v2.LocalCredentialOptions,
) (
	connectorbuilder.CreateAccountResponse,
	[]*v2.PlaintextData,
	annotations.Annotations,
	error,
) {
	profile := accountInfo.GetProfile().AsMap()

	email, ok := profile["email"].(string)
	if !ok {
		return nil, nil, nil, fmt.Errorf("baton-greenhouse: missing or invalid 'email' in profile")
	}
	firstName, ok := profile["first_name"].(string)
	if !ok {
		return nil, nil, nil, fmt.Errorf("baton-greenhouse: missing or invalid 'first_name' in profile")
	}
	lastName, ok := profile["last_name"].(string)
	if !ok {
		return nil, nil, nil, fmt.Errorf("baton-greenhouse: missing or invalid 'last_name' in profile")
	}

	createdUser, err := b.client.CreateUserAccount(ctx, email, firstName, lastName)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("baton-greenhouse: failed to create user: %w", err)
	}

	res, err := parseIntoUserResource(*createdUser)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("baton-greenhouse: failed to build resource: %w", err)
	}

	return &v2.CreateAccountResponse_SuccessResult{Resource: res}, nil, nil, nil
}

func newUserBuilder(c client.Client) *userBuilder {
	return &userBuilder{
		client: c,
	}
}
