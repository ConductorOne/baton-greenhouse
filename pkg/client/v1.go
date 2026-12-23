package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/uhttp"
	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
)

// Harvest v1 endpoints. Greenhouse deprecated v1/v2 and cuts organizations off on
// their own schedule; this client keeps connectors configured with a legacy API
// token working until their organization is cut off and they move to v3 credentials.
const (
	usersEPv1                    = "v1/users"
	userRolesEPv1                = "v1/user_roles"
	userPermissionLevelEPv1      = "v1/users/permission_level"
	userJobPermissionsEPv1       = "v1/users/%d/permissions/jobs"
	userFutureJobPermissionsEPv1 = "v1/users/%d/permissions/future_jobs"
)

// v1User is the Harvest v1 user payload.
type v1User struct {
	ID                  int       `json:"id"`
	FirstName           string    `json:"first_name"`
	LastName            string    `json:"last_name"`
	PrimaryEmailAddress string    `json:"primary_email_address"`
	UpdatedAt           time.Time `json:"updated_at,omitempty"`
	CreatedAt           time.Time `json:"created_at,omitempty"`
	Disabled            bool      `json:"disabled"`
	SiteAdmin           bool      `json:"site_admin,omitempty"`
	Emails              []string  `json:"emails,omitempty"`
	EmployeeID          string    `json:"employee_id"`
}

func (u v1User) toModel() models.User {
	return models.User{
		ID:           u.ID,
		FirstName:    u.FirstName,
		LastName:     u.LastName,
		PrimaryEmail: u.PrimaryEmailAddress,
		UpdatedAt:    u.UpdatedAt,
		CreatedAt:    u.CreatedAt,
		Deactivated:  u.Disabled,
		SiteAdmin:    u.SiteAdmin,
		Emails:       u.Emails,
		EmployeeID:   u.EmployeeID,
	}
}

// v1UserRole is the Harvest v1 user role payload.
type v1UserRole struct {
	ID   int    `json:"id,omitempty"`
	Type string `json:"type,omitempty"`
	Name string `json:"name,omitempty"`
}

// v1JobPermission is the Harvest v1 job permission payload.
type v1JobPermission struct {
	ID         int `json:"id,omitempty"`
	JobID      int `json:"job_id,omitempty"`
	UserRoleID int `json:"user_role_id,omitempty"`
}

// v1FutureJobPermission is the Harvest v1 future job permission payload.
type v1FutureJobPermission struct {
	ID           int  `json:"id,omitempty"`
	OfficeID     *int `json:"office_id,omitempty"`
	DepartmentID *int `json:"department_id,omitempty"`
	UserRoleID   int  `json:"user_role_id,omitempty"`
}

// V1Client is a client for the Greenhouse Harvest v1 API, authenticated with a legacy API token.
type V1Client struct {
	apiToken        string
	onBehalfOfEmail string
	httpClient      *uhttp.BaseHttpClient
	baseURL         string
}

// NewV1 creates a client for the Harvest v1 API.
func NewV1(ctx context.Context, apiToken, onBehalfOfEmail, baseURL string) (*V1Client, error) {
	httpClient, err := uhttp.NewClient(ctx, uhttp.WithLogger(true, ctxzap.Extract(ctx)))
	if err != nil {
		return nil, err
	}

	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	return &V1Client{
		apiToken:        apiToken,
		onBehalfOfEmail: onBehalfOfEmail,
		httpClient:      uhttp.NewBaseHttpClient(httpClient),
		baseURL:         baseURL,
	}, nil
}

// ListUsers lists users. https://developers.greenhouse.io/harvest.html#get-list-users
func (c *V1Client) ListUsers(ctx context.Context, next string) ([]models.User, *v2.RateLimitDescription, string, error) {
	queryURL := next
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, usersEPv1, map[string]interface{}{
			"per_page":        500,
			"page":            1,
			"user_attributes": true,
		})
		if err != nil {
			return nil, nil, "", err
		}
	}

	var users []v1User
	rl := &v2.RateLimitDescription{}
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &users, rl)
	if err != nil {
		return nil, rl, "", err
	}

	out := make([]models.User, 0, len(users))
	for _, u := range users {
		out = append(out, u.toModel())
	}
	return out, rl, nextLink, nil
}

// CreateUserAccount creates a user on behalf of the configured Site Admin.
// https://developers.greenhouse.io/harvest.html#post-add-user
func (c *V1Client) CreateUserAccount(ctx context.Context, email, firstName, lastName string) (*models.User, error) {
	admin, err := c.getAdminByEmail(ctx, c.onBehalfOfEmail)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve on-behalf-of user: %w", err)
	}

	parsedURL, err := endpointURL(c.baseURL, usersEPv1, nil)
	if err != nil {
		return nil, err
	}

	body := map[string]interface{}{
		"first_name":        firstName,
		"last_name":         lastName,
		"email":             email,
		"send_email_invite": true,
	}

	var created v1User
	resp, err := c.doRequest(ctx, http.MethodPost, parsedURL, &admin.ID, body, &created, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	m := created.toModel()
	return &m, nil
}

// RevokeUserSiteAdmin sets a user's permission level to Basic, which also removes
// their job-based permissions and job roles. It cannot be undone through the API.
// https://developers.greenhouse.io/harvest.html#patch-change-user-permission-level
func (c *V1Client) RevokeUserSiteAdmin(ctx context.Context, id int) error {
	admin, err := c.getAdminByEmail(ctx, c.onBehalfOfEmail)
	if err != nil {
		return fmt.Errorf("failed to resolve on-behalf-of user: %w", err)
	}

	parsedURL, err := endpointURL(c.baseURL, userPermissionLevelEPv1, nil)
	if err != nil {
		return err
	}

	body := map[string]interface{}{
		"user":  map[string]int{"user_id": id},
		"level": "basic",
	}

	resp, err := c.doRequest(ctx, http.MethodPatch, parsedURL, &admin.ID, body, nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return nil
}

// ListUserJobPermissions lists a user's job permissions.
// https://developers.greenhouse.io/harvest.html#get-list-job-permissions
func (c *V1Client) ListUserJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.JobPermission, *v2.RateLimitDescription, error) {
	if tokens.JobPermissionsToken == RequestCompleted {
		return nil, nil, nil
	}

	queryURL := tokens.JobPermissionsToken
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, fmt.Sprintf(userJobPermissionsEPv1, userID), map[string]interface{}{"per_page": 500, "page": 1})
		if err != nil {
			return nil, nil, err
		}
	}

	var perms []v1JobPermission
	var rl v2.RateLimitDescription
	nextLink, err := getPage(ctx, c.get, queryURL, &perms, &rl)
	if err != nil {
		return nil, &rl, err
	}

	tokens.JobPermissionsToken = nextOrCompleted(nextLink)

	out := make([]models.JobPermission, 0, len(perms))
	for _, p := range perms {
		out = append(out, models.JobPermission{ID: p.ID, JobID: p.JobID, UserID: userID, RoleID: p.UserRoleID})
	}
	return out, &rl, nil
}

// ListFutureJobPermissions lists a user's future job permissions.
// https://developers.greenhouse.io/harvest.html#get-list-future-job-permissions
func (c *V1Client) ListFutureJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.FutureJobPermission, *v2.RateLimitDescription, error) {
	if tokens.FutureJobPermissionsToken == RequestCompleted {
		return nil, nil, nil
	}

	queryURL := tokens.FutureJobPermissionsToken
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, fmt.Sprintf(userFutureJobPermissionsEPv1, userID), map[string]interface{}{"per_page": 500, "page": 1})
		if err != nil {
			return nil, nil, err
		}
	}

	var perms []v1FutureJobPermission
	var rl v2.RateLimitDescription
	nextLink, err := getPage(ctx, c.get, queryURL, &perms, &rl)
	if err != nil {
		return nil, &rl, err
	}

	tokens.FutureJobPermissionsToken = nextOrCompleted(nextLink)

	out := make([]models.FutureJobPermission, 0, len(perms))
	for _, p := range perms {
		out = append(out, models.FutureJobPermission{
			ID:           p.ID,
			OfficeID:     p.OfficeID,
			DepartmentID: p.DepartmentID,
			UserID:       userID,
			RoleID:       p.UserRoleID,
		})
	}
	return out, &rl, nil
}

// ListUserRoles lists user roles. https://developers.greenhouse.io/harvest.html#get-list-user-roles
func (c *V1Client) ListUserRoles(ctx context.Context, nextPageURL string) ([]models.UserRole, *v2.RateLimitDescription, string, error) {
	queryURL := nextPageURL
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, userRolesEPv1, map[string]interface{}{"per_page": 500, "page": 1})
		if err != nil {
			return nil, nil, "", err
		}
	}

	var roles []v1UserRole
	var rl v2.RateLimitDescription
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &roles, &rl)
	if err != nil {
		return nil, &rl, "", err
	}

	out := make([]models.UserRole, 0, len(roles))
	for _, r := range roles {
		out = append(out, models.UserRole{ID: r.ID, RoleType: r.Type, Name: r.Name})
	}
	return out, &rl, nextLink, nil
}

// v1UserLookup decodes the response to GET /v1/users?email=. Greenhouse documents
// an array (holding at most the one matching user), but an earlier version of
// this connector decoded a single object, so both shapes are accepted. An object
// with no ID counts as no match.
type v1UserLookup []v1User

func (l *v1UserLookup) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var u v1User
		if err := json.Unmarshal(trimmed, &u); err != nil {
			return err
		}
		if u.ID == 0 {
			*l = v1UserLookup{}
			return nil
		}
		*l = v1UserLookup{u}
		return nil
	}
	var users []v1User
	if err := json.Unmarshal(trimmed, &users); err != nil {
		return err
	}
	*l = users
	return nil
}

// getAdminByEmail looks up a user by email and checks that they are a Site Admin.
func (c *V1Client) getAdminByEmail(ctx context.Context, email string) (*v1User, error) {
	if email == "" {
		return nil, errors.New("the on-behalf-of email is not configured")
	}

	parsedURL, err := endpointURL(c.baseURL, usersEPv1, map[string]interface{}{"email": email, "user_attributes": true})
	if err != nil {
		return nil, err
	}

	var users v1UserLookup
	resp, err := c.doRequest(ctx, http.MethodGet, parsedURL, nil, nil, &users, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if len(users) == 0 {
		return nil, fmt.Errorf("no user found with email '%s'", email)
	}
	if !users[0].SiteAdmin {
		return nil, fmt.Errorf("user with email '%s' is not a site admin", email)
	}
	return &users[0], nil
}

// doRequest sends a request authenticated with the API token as the Basic auth
// username, plus an optional On-Behalf-Of header for writes.
func (c *V1Client) doRequest(
	ctx context.Context,
	method string,
	u *url.URL,
	onBehalfOfID *int,
	body any,
	target any,
	rl *v2.RateLimitDescription,
) (*http.Response, error) {
	auth := []uhttp.RequestOption{
		uhttp.WithHeader("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.apiToken+":"))),
	}
	if onBehalfOfID != nil {
		auth = append(auth, uhttp.WithHeader("On-Behalf-Of", strconv.Itoa(*onBehalfOfID)))
	}
	return send(ctx, c.httpClient, method, u, auth, body, target, rl)
}

func (c *V1Client) get(ctx context.Context, u *url.URL, target any, rl *v2.RateLimitDescription) (*http.Response, error) {
	return c.doRequest(ctx, http.MethodGet, u, nil, nil, target, rl)
}
