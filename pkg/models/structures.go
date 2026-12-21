package models

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// User is a Greenhouse user. JSON names follow Harvest v3, which V3Client decodes
// directly; V1Client maps its own payload into this type (see v1User.toModel).
type User struct {
	ID            int       `json:"id"`
	FirstName     string    `json:"first_name"`
	LastName      string    `json:"last_name"`
	PrimaryEmail  string    `json:"primary_email"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
	Deactivated   bool      `json:"deactivated"`
	SiteAdmin     bool      `json:"site_admin,omitempty"`
	Emails        []string  `json:"emails,omitempty"`
	EmployeeID    string    `json:"employee_id"`
	OfficeIDs     []int     `json:"office_ids,omitempty"`
	DepartmentIDs []int     `json:"department_ids,omitempty"`
	JobTitle      string    `json:"job_title,omitempty"`
}

// UserRole is a Greenhouse user role (shared by the v1 and v3 clients). JSON names
// follow Harvest v3; V1Client maps its "type" field into RoleType.
type UserRole struct {
	ID        int       `json:"id,omitempty"`
	RoleType  string    `json:"role_type,omitempty"`
	Name      string    `json:"name,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// JobPermission is a user's role on one job (shared by the v1 and v3 clients).
type JobPermission struct {
	ID        int   `json:"id,omitempty"`
	JobID     int   `json:"job_id,omitempty"`
	UserID    int   `json:"user_id,omitempty"`
	RoleID    int   `json:"role_id,omitempty"`
	Automated *bool `json:"automated,omitempty"`
}

// FutureJobPermission is a role a user gets on future jobs in an office or
// department (shared by the v1 and v3 clients).
type FutureJobPermission struct {
	ID           int  `json:"id,omitempty"`
	OfficeID     *int `json:"office_id,omitempty"`
	DepartmentID *int `json:"department_id,omitempty"`
	UserID       int  `json:"user_id,omitempty"`
	RoleID       int  `json:"role_id,omitempty"`
}

// TokenError is the error body the Greenhouse token endpoint returns. The endpoint's
// error format is undocumented, so besides the OAuth {"error", "error_description"}
// pair it accepts the Harvest {"message", "errors"} shape and keeps the raw body as
// a last resort.
type TokenError struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	api              APIError
	raw              string
}

// maxTokenErrorBody bounds how much of an unrecognized error body goes into the error.
const maxTokenErrorBody = 256

// UnmarshalJSON decodes the OAuth fields and the Harvest error shape from the same body.
func (e *TokenError) UnmarshalJSON(data []byte) error {
	type oauthFields TokenError
	var f oauthFields
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	var api APIError
	if err := json.Unmarshal(data, &api); err != nil {
		api = APIError{}
	}
	raw := strings.TrimSpace(string(data))
	if len(raw) > maxTokenErrorBody {
		raw = raw[:maxTokenErrorBody] + "..."
	}
	*e = TokenError{Error: f.Error, ErrorDescription: f.ErrorDescription, api: api, raw: raw}
	return nil
}

// Message implements uhttp.ErrorResponse.
func (e *TokenError) Message() string {
	switch {
	case e.Error != "" && e.ErrorDescription != "":
		return e.Error + ": " + e.ErrorDescription
	case e.Error != "":
		return e.Error
	case e.ErrorDescription != "":
		return e.ErrorDescription
	case e.api.APIMessage != "" || len(e.api.Errors) > 0:
		return e.api.Message()
	case e.raw != "" && e.raw != "{}":
		return e.raw
	default:
		return "no error detail in response"
	}
}

// TokenResponse represents the response from the Greenhouse auth token endpoint
// (POST https://auth.greenhouse.io/token). Greenhouse documents expires_in as
// seconds until expiry, but its own schema example shows an RFC 3339 timestamp
// in the same field, so both forms are accepted, as is an expires_at timestamp.
type TokenResponse struct {
	TokenType   string          `json:"token_type"`
	AccessToken string          `json:"access_token"`
	ExpiresIn   json.RawMessage `json:"expires_in,omitempty"`
	ExpiresAt   string          `json:"expires_at,omitempty"`
}

// Expiry returns when the token expires, relative to now. ok is false when the
// response carries no expiry the client can read.
func (t TokenResponse) Expiry(now time.Time) (time.Time, bool) {
	if len(t.ExpiresIn) > 0 {
		var seconds int64
		if err := json.Unmarshal(t.ExpiresIn, &seconds); err == nil && seconds > 0 {
			return now.Add(time.Duration(seconds) * time.Second), true
		}
		var str string
		if err := json.Unmarshal(t.ExpiresIn, &str); err == nil {
			if n, err := strconv.ParseInt(str, 10, 64); err == nil && n > 0 {
				return now.Add(time.Duration(n) * time.Second), true
			}
			if ts, err := time.Parse(time.RFC3339, str); err == nil {
				return ts, true
			}
		}
	}
	if t.ExpiresAt != "" {
		if ts, err := time.Parse(time.RFC3339, t.ExpiresAt); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}
