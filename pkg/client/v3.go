// Package client provides clients for the Greenhouse Harvest API (v1 and v3).
package client

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/uhttp"
	"github.com/grpc-ecosystem/go-grpc-middleware/logging/zap/ctxzap"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultBaseURL = "https://harvest.greenhouse.io"
	defaultAuthURL = "https://auth.greenhouse.io/token"

	// fallbackTokenLifetime is used when a token response has no readable expiry.
	fallbackTokenLifetime = 5 * time.Minute

	usersEP              = "v3/users"
	userRolesEP          = "v3/user_roles"
	userJobPermissionsEP = "v3/user_job_permissions"
	futureJobPermsEP     = "v3/future_job_permissions"
	revokePermissionsEP  = "v3/users/%d/revoke_permissions"
)

// V3Client is a client for the Greenhouse Harvest API v3.
type V3Client struct {
	clientID         string
	clientSecret     string
	onBehalfOfUserID string
	httpClient       *uhttp.BaseHttpClient
	baseURL          string
	authURL          string

	tokenMu     sync.RWMutex
	accessToken string
	tokenExpiry time.Time
}

// ensureToken obtains or refreshes the OAuth2 bearer token using the client credentials flow.
// cached reports whether the token came from the cache rather than a new request.
// POST https://auth.greenhouse.io/token with Basic auth (client_id:client_secret)
// and grant_type=client_credentials&sub=<user_id>.
func (c *V3Client) ensureToken(ctx context.Context) (string, bool, error) {
	c.tokenMu.RLock()
	if c.accessToken != "" && time.Now().Before(c.tokenExpiry.Add(-30*time.Second)) {
		token := c.accessToken
		c.tokenMu.RUnlock()
		return token, true, nil
	}
	c.tokenMu.RUnlock()

	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	// Double-check after acquiring write lock.
	if c.accessToken != "" && time.Now().Before(c.tokenExpiry.Add(-30*time.Second)) {
		return c.accessToken, true, nil
	}

	formData := url.Values{
		"grant_type": {"client_credentials"},
	}
	if c.onBehalfOfUserID != "" {
		formData.Set("sub", c.onBehalfOfUserID)
	}

	authURL, err := url.Parse(c.authURL)
	if err != nil {
		return "", false, fmt.Errorf("invalid token URL: %w", err)
	}

	basicAuth := base64.StdEncoding.EncodeToString([]byte(c.clientID + ":" + c.clientSecret))
	// Sent through the SDK client so a 429, 5xx or network failure on the token endpoint
	// comes back as a retryable status, and bad credentials as Unauthenticated.
	req, err := c.httpClient.NewRequest(ctx, http.MethodPost, authURL,
		uhttp.WithFormBody(formData.Encode()),
		uhttp.WithAcceptJSONHeader(),
		uhttp.WithHeader("Authorization", "Basic "+basicAuth),
	)
	if err != nil {
		return "", false, fmt.Errorf("failed to build token request: %w", err)
	}

	var tokenResp models.TokenResponse
	var tokenErr models.TokenError
	resp, err := c.httpClient.Do(req, uhttp.WithJSONResponse(&tokenResp), uhttp.WithErrorResponse(&tokenErr))
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return "", false, fmt.Errorf("token request failed: %w", err)
	}

	if tokenResp.AccessToken == "" {
		return "", false, errors.New("token response did not include an access token")
	}

	expiry, ok := tokenResp.Expiry(time.Now())
	if !ok {
		// No readable expiry: keep the token briefly rather than fail, and fetch a new one soon.
		expiry = time.Now().Add(fallbackTokenLifetime)
	}

	c.accessToken = tokenResp.AccessToken
	c.tokenExpiry = expiry

	l := ctxzap.Extract(ctx)
	l.Debug("obtained new Greenhouse API token", zap.Time("expires_at", expiry))

	return c.accessToken, false, nil
}

// ListUsers fetches one page of users, starting at next when it is set, and
// returns the next page URL ("" on the last page).
// https://harvestdocs.greenhouse.io/reference/get_v3-users
// Required scope: harvest:users:list.
func (c *V3Client) ListUsers(ctx context.Context, next string) ([]models.User, *v2.RateLimitDescription, string, error) {
	queryURL := next
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, usersEP, map[string]interface{}{"per_page": 500})
		if err != nil {
			return nil, nil, "", err
		}
	}

	var users []models.User
	rl := &v2.RateLimitDescription{}
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &users, rl)
	if err != nil {
		return nil, rl, "", err
	}
	// Greenhouse answers a list request authorized by a user who is not a Site Admin
	// with an empty list instead of an error. A real organization always has users,
	// so an empty first page is a misconfiguration; returning it as an empty result
	// would make a sync delete every account.
	if next == "" && nextLink == "" && len(users) == 0 {
		return nil, rl, "", status.Error(codes.FailedPrecondition,
			"list users returned no users; the on-behalf-of user (or, when none is set, the credentials' "+
				"integration service user) must be a Site Admin")
	}
	return users, rl, nextLink, nil
}

// CreateUserAccount creates a new user account in Greenhouse via the v3 API.
// https://harvestdocs.greenhouse.io/reference/post_v3-users
// Required scope: harvest:users:create.
func (c *V3Client) CreateUserAccount(ctx context.Context, email, firstName, lastName string) (*models.User, error) {
	body := map[string]interface{}{
		"first_name":        firstName,
		"last_name":         lastName,
		"primary_email":     email,
		"send_email_invite": true,
	}

	parsedURL, err := endpointURL(c.baseURL, usersEP, nil)
	if err != nil {
		return nil, err
	}

	var created models.User
	resp, err := c.doRequest(ctx, http.MethodPost, parsedURL, body, &created, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return &created, nil
}

// RevokeUserSiteAdmin demotes a user to Basic, which also removes their job and
// future job permissions. It cannot be undone through the API.
// https://harvestdocs.greenhouse.io/reference/post_v3-users-id-revoke-permissions
// Required scope: harvest:users:revoke_permissions.
func (c *V3Client) RevokeUserSiteAdmin(ctx context.Context, id int) error {
	parsedURL, err := endpointURL(c.baseURL, fmt.Sprintf(revokePermissionsEP, id), nil)
	if err != nil {
		return err
	}

	resp, err := c.doRequest(ctx, http.MethodPost, parsedURL, nil, nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return nil
}

// ListUserJobPermissions lists one page of a user's job permissions. Filters and
// per_page go on the first request only.
// https://harvestdocs.greenhouse.io/reference/get_v3-user-job-permissions
// Required scope: harvest:user_job_permissions:list.
func (c *V3Client) ListUserJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.JobPermission, *v2.RateLimitDescription, error) {
	if tokens.JobPermissionsToken == RequestCompleted {
		return nil, nil, nil
	}

	queryURL := tokens.JobPermissionsToken
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, userJobPermissionsEP, map[string]interface{}{"per_page": 500, "user_ids": userID})
		if err != nil {
			return nil, nil, err
		}
	}

	var perms []models.JobPermission
	rl := &v2.RateLimitDescription{}
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &perms, rl)
	if err != nil {
		return nil, rl, err
	}
	tokens.JobPermissionsToken = nextOrCompleted(nextLink)
	return perms, rl, nil
}

// ListFutureJobPermissions lists one page of a user's future job permissions.
// Filters and per_page go on the first request only.
// https://harvestdocs.greenhouse.io/reference/get_v3-future-job-permissions
// Required scope: harvest:future_job_permissions:list.
func (c *V3Client) ListFutureJobPermissions(ctx context.Context, tokens *JobPermissionPaginationTokens, userID int) ([]models.FutureJobPermission, *v2.RateLimitDescription, error) {
	if tokens.FutureJobPermissionsToken == RequestCompleted {
		return nil, nil, nil
	}

	queryURL := tokens.FutureJobPermissionsToken
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, futureJobPermsEP, map[string]interface{}{"per_page": 500, "user_ids": userID})
		if err != nil {
			return nil, nil, err
		}
	}

	var perms []models.FutureJobPermission
	rl := &v2.RateLimitDescription{}
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &perms, rl)
	if err != nil {
		return nil, rl, err
	}
	tokens.FutureJobPermissionsToken = nextOrCompleted(nextLink)
	return perms, rl, nil
}

// ListUserRoles fetches one page of user roles and returns the next page URL.
// https://harvestdocs.greenhouse.io/reference/get_v3-user-roles
// Required scope: harvest:user_roles:list.
func (c *V3Client) ListUserRoles(ctx context.Context, nextPageURL string) ([]models.UserRole, *v2.RateLimitDescription, string, error) {
	queryURL := nextPageURL
	if queryURL == "" {
		var err error
		queryURL, err = firstPageURL(c.baseURL, userRolesEP, map[string]interface{}{"per_page": 500})
		if err != nil {
			return nil, nil, "", err
		}
	}

	var roles []models.UserRole
	rl := &v2.RateLimitDescription{}
	nextLink, err := getCollectionPage(ctx, c.get, queryURL, &roles, rl)
	if err != nil {
		return nil, rl, "", err
	}
	return roles, rl, nextLink, nil
}

// doRequest sends a request with the OAuth bearer token. A 401 drops the cached
// token, since it may have been revoked or expired early, and Greenhouse's guidance
// is to request a new token on 401: when the rejected token came from the cache,
// the request is retried once with a fresh one. A 401 on a fresh token is returned.
func (c *V3Client) doRequest(
	ctx context.Context,
	method string,
	u *url.URL,
	body any,
	target any,
	rl *v2.RateLimitDescription,
) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		token, cached, err := c.ensureToken(ctx)
		if err != nil {
			return nil, err
		}

		res, err := send(ctx, c.httpClient, method, u, []uhttp.RequestOption{uhttp.WithBearerToken(token)}, body, target, rl)
		if err == nil || res == nil || res.StatusCode != http.StatusUnauthorized {
			return res, err
		}
		c.clearToken(token)
		if !cached || attempt > 0 {
			return res, err
		}
		ctxzap.Extract(ctx).Debug("Greenhouse rejected the cached API token; retrying with a new token")
	}
}

func (c *V3Client) get(ctx context.Context, u *url.URL, target any, rl *v2.RateLimitDescription) (*http.Response, error) {
	return c.doRequest(ctx, http.MethodGet, u, nil, target, rl)
}

// clearToken drops the cached token if it is still the one that was rejected.
func (c *V3Client) clearToken(rejected string) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.accessToken == rejected {
		c.accessToken = ""
		c.tokenExpiry = time.Time{}
	}
}

// NewV3 creates a new V3Client with the given OAuth2 credentials.
func NewV3(ctx context.Context, clientID, clientSecret, onBehalfOfUserID, baseURL string) (*V3Client, error) {
	// The token request's sub is a numeric Greenhouse user ID. v1 configs carry an
	// email for the on-behalf-of user, so catch one pasted here before every token
	// request fails with an error that doesn't name the field.
	if onBehalfOfUserID != "" {
		if _, err := strconv.ParseUint(onBehalfOfUserID, 10, 64); err != nil {
			return nil, status.Errorf(codes.InvalidArgument,
				"on-behalf-of-user-id must be a numeric Greenhouse user ID, got %q", onBehalfOfUserID)
		}
	}

	authURL := defaultAuthURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	} else {
		// A base URL override points at a mock server, which also serves the token endpoint.
		joined, err := url.JoinPath(baseURL, "token")
		if err != nil {
			return nil, fmt.Errorf("invalid base URL: %w", err)
		}
		authURL = joined
	}

	httpClient, err := uhttp.NewClient(ctx, uhttp.WithLogger(true, ctxzap.Extract(ctx)))
	if err != nil {
		return nil, err
	}

	return &V3Client{
		clientID:         clientID,
		clientSecret:     clientSecret,
		onBehalfOfUserID: onBehalfOfUserID,
		httpClient:       uhttp.NewBaseHttpClient(httpClient),
		baseURL:          baseURL,
		authURL:          authURL,
	}, nil
}
