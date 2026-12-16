package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const v1DefaultPerPage = 100

func v1Error(w http.ResponseWriter, status int, message string, fieldErrs ...v1FieldError) {
	if fieldErrs == nil {
		fieldErrs = []v1FieldError{}
	}
	writeJSON(w, status, map[string]any{"message": message, "errors": fieldErrs})
}

type v1FieldError struct {
	Message string `json:"message"`
	Field   string `json:"field"`
}

func (s *server) registerV1(mux *http.ServeMux, limiter *rateLimiter) {
	protect := func(h http.HandlerFunc) http.HandlerFunc { return s.requireV1Basic(limiter.wrap(h)) }
	mux.HandleFunc("/v1/users", protect(s.handleV1Users))
	mux.HandleFunc("/v1/users/permission_level", protect(s.handleV1PermissionLevel))
	mux.HandleFunc("/v1/users/{id}/permissions/jobs", protect(s.handleV1JobPermissions))
	mux.HandleFunc("/v1/users/{id}/permissions/future_jobs", protect(s.handleV1FutureJobPermissions))
	mux.HandleFunc("/v1/user_roles", protect(s.handleV1UserRoles))
	mux.HandleFunc("/v1/", protect(func(w http.ResponseWriter, r *http.Request) {
		v1Error(w, http.StatusNotFound, "Resource not found")
	}))
}

// requireV1Basic enforces Harvest v1 auth: Basic with the API key as username and a blank password.
func (s *server) requireV1Basic(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, password, ok := r.BasicAuth()
		if !ok || key != s.creds.apiKey || password != "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="Harvest"`)
			v1Error(w, http.StatusUnauthorized, "Invalid Basic Auth credentials")
			return
		}
		next(w, r)
	}
}

func v1MethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	v1Error(w, http.StatusMethodNotAllowed, "Method not allowed")
}

// v1Page validates page and per_page and returns the slice bounds for total items.
func v1Page(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	q := r.URL.Query()
	page, perPage := 1, v1DefaultPerPage
	if raw := q.Get("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			v1Error(w, http.StatusUnprocessableEntity, "Validation error", v1FieldError{Message: "Must be a positive integer", Field: "page"})
			return 0, 0, false
		}
		page = n
	}
	if raw := q.Get("per_page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxPerPage {
			v1Error(w, http.StatusUnprocessableEntity, "Validation error", v1FieldError{Message: "Must be an integer between 1 and 500", Field: "per_page"})
			return 0, 0, false
		}
		perPage = n
	}
	return page, perPage, true
}

// writeV1Page writes one page of items with the v1 Link header. With nextOnly the
// header carries only rel="next", as for endpoints on the newer paging method.
func writeV1Page[T any](w http.ResponseWriter, r *http.Request, items []T, page, perPage int, nextOnly bool) {
	total := len(items)
	lastPage := (total + perPage - 1) / perPage
	if lastPage < 1 {
		lastPage = 1
	}
	pageURL := func(p int) string {
		q := r.URL.Query()
		q.Set("page", strconv.Itoa(p))
		q.Set("per_page", strconv.Itoa(perPage))
		u := url.URL{Scheme: requestScheme(r), Host: r.Host, Path: r.URL.Path, RawQuery: q.Encode()}
		return u.String()
	}
	var links []string
	if page < lastPage {
		links = append(links, fmt.Sprintf(`<%s>; rel="next"`, pageURL(page+1)))
	}
	if !nextOnly {
		if page > 1 {
			links = append(links, fmt.Sprintf(`<%s>; rel="prev"`, pageURL(min(page-1, lastPage))))
		}
		skipCount, _ := strconv.ParseBool(r.URL.Query().Get("skip_count"))
		if lastPage > 1 && !skipCount {
			links = append(links, fmt.Sprintf(`<%s>; rel="last"`, pageURL(lastPage)))
		}
	}
	if len(links) > 0 {
		w.Header().Set("Link", strings.Join(links, ","))
	}

	start := (page - 1) * perPage
	out := []T{}
	if start < total {
		out = items[start:min(start+perPage, total)]
	}
	writeJSON(w, http.StatusOK, out)
}

// --- v1 wire types ---

type v1Office struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	ExternalID *string `json:"external_id"`
}

type v1Department struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	ExternalID *string `json:"external_id"`
}

type v1User struct {
	ID                  int64          `json:"id"`
	Name                string         `json:"name"`
	FirstName           string         `json:"first_name"`
	LastName            string         `json:"last_name"`
	PrimaryEmailAddress string         `json:"primary_email_address"`
	UpdatedAt           time.Time      `json:"updated_at"`
	CreatedAt           time.Time      `json:"created_at"`
	Disabled            bool           `json:"disabled"`
	SiteAdmin           bool           `json:"site_admin"`
	Emails              []string       `json:"emails"`
	EmployeeID          *string        `json:"employee_id"`
	LinkedCandidateIDs  []int64        `json:"linked_candidate_ids"`
	Offices             []v1Office     `json:"offices"`
	Departments         []v1Department `json:"departments"`
	CustomFields        map[string]any `json:"custom_fields,omitempty"`
	KeyedCustomFields   map[string]any `json:"keyed_custom_fields,omitempty"`
}

func toV1User(u *user, withAttributes bool) v1User {
	out := v1User{
		ID:                  u.ID,
		Name:                strings.TrimSpace(u.FirstName + " " + u.LastName),
		FirstName:           u.FirstName,
		LastName:            u.LastName,
		PrimaryEmailAddress: u.PrimaryEmail,
		UpdatedAt:           u.UpdatedAt,
		CreatedAt:           u.CreatedAt,
		Disabled:            u.Deactivated,
		SiteAdmin:           u.SiteAdmin,
		Emails:              append([]string{}, u.Emails...),
		EmployeeID:          u.EmployeeID,
		LinkedCandidateIDs:  []int64{},
		Offices:             []v1Office{},
		Departments:         []v1Department{},
	}
	for _, id := range u.OfficeIDs {
		out.Offices = append(out.Offices, v1Office{ID: id, Name: fmt.Sprintf("Office %d", id)})
	}
	for _, id := range u.DepartmentIDs {
		out.Departments = append(out.Departments, v1Department{ID: id, Name: fmt.Sprintf("Department %d", id)})
	}
	if withAttributes {
		out.CustomFields = map[string]any{}
		out.KeyedCustomFields = map[string]any{}
	}
	return out
}

type v1UserRole struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
}

type v1JobPermission struct {
	ID         int64 `json:"id"`
	JobID      int64 `json:"job_id"`
	UserRoleID int64 `json:"user_role_id"`
}

type v1FutureJobPermission struct {
	ID                   int64   `json:"id"`
	OfficeID             *int64  `json:"office_id"`
	ExternalOfficeID     *string `json:"external_office_id"`
	DepartmentID         *int64  `json:"department_id"`
	ExternalDepartmentID *string `json:"external_department_id"`
	UserRoleID           int64   `json:"user_role_id"`
}

// --- v1 handlers ---

func (s *server) handleV1Users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleV1ListUsers(w, r)
	case http.MethodPost:
		s.handleV1CreateUser(w, r)
	default:
		v1MethodNotAllowed(w, "GET, POST")
	}
}

func (s *server) handleV1ListUsers(w http.ResponseWriter, r *http.Request) {
	page, perPage, ok := v1Page(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	withAttrs, _ := strconv.ParseBool(q.Get("user_attributes"))
	email := q.Get("email")
	empID := q.Get("employee_id")

	s.store.mu.RLock()
	users := make([]v1User, 0, len(s.store.users))
	for _, u := range s.store.users {
		if email != "" && !hasEmail(u, email) {
			continue
		}
		if empID != "" && (u.EmployeeID == nil || *u.EmployeeID != empID) {
			continue
		}
		users = append(users, toV1User(u, withAttrs))
	}
	s.store.mu.RUnlock()

	writeV1Page(w, r, users, page, perPage, false)
}

func hasEmail(u *user, email string) bool {
	for _, e := range u.Emails {
		if strings.EqualFold(e, email) {
			return true
		}
	}
	return false
}

func (s *server) handleV1UserRoles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		v1MethodNotAllowed(w, http.MethodGet)
		return
	}
	page, perPage, ok := v1Page(w, r)
	if !ok {
		return
	}
	s.store.mu.RLock()
	roles := make([]v1UserRole, 0, len(s.store.roles))
	for _, ro := range s.store.roles {
		if ro.Kind == roleSiteAdmin {
			continue
		}
		roles = append(roles, v1UserRole{ID: ro.ID, Type: ro.Kind, Name: ro.Name})
	}
	s.store.mu.RUnlock()

	writeV1Page(w, r, roles, page, perPage, true)
}

// v1UserFromPath resolves {id} under the read lock the caller holds.
func (s *server) v1UserFromPath(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || s.store.userByID(id) == nil {
		return 0, false
	}
	return id, true
}

func (s *server) handleV1JobPermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		v1MethodNotAllowed(w, http.MethodGet)
		return
	}
	page, perPage, ok := v1Page(w, r)
	if !ok {
		return
	}
	s.store.mu.RLock()
	id, found := s.v1UserFromPath(r)
	perms := []v1JobPermission{}
	if found {
		for _, p := range s.store.jobPerms {
			if p.UserID == id {
				perms = append(perms, v1JobPermission{ID: p.ID, JobID: p.JobID, UserRoleID: p.RoleID})
			}
		}
	}
	s.store.mu.RUnlock()

	if !found {
		v1Error(w, http.StatusNotFound, "Resource not found")
		return
	}
	writeV1Page(w, r, perms, page, perPage, false)
}

func (s *server) handleV1FutureJobPermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		v1MethodNotAllowed(w, http.MethodGet)
		return
	}
	page, perPage, ok := v1Page(w, r)
	if !ok {
		return
	}
	s.store.mu.RLock()
	id, found := s.v1UserFromPath(r)
	perms := []v1FutureJobPermission{}
	if found {
		for _, p := range s.store.futurePerms {
			if p.UserID == id {
				perms = append(perms, v1FutureJobPermission{
					ID: p.ID, OfficeID: p.OfficeID, DepartmentID: p.DepartmentID, UserRoleID: p.RoleID,
				})
			}
		}
	}
	s.store.mu.RUnlock()

	if !found {
		v1Error(w, http.StatusNotFound, "Resource not found")
		return
	}
	writeV1Page(w, r, perms, page, perPage, false)
}

// onBehalfOf checks the On-Behalf-Of header names an existing user. It takes the read lock itself.
func (s *server) onBehalfOf(w http.ResponseWriter, r *http.Request) bool {
	raw := strings.TrimSpace(r.Header.Get("On-Behalf-Of"))
	if raw == "" {
		v1Error(w, http.StatusForbidden, "The On-Behalf-Of header is required")
		return false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	s.store.mu.RLock()
	found := err == nil && s.store.userByID(id) != nil
	s.store.mu.RUnlock()
	if !found {
		v1Error(w, http.StatusForbidden, fmt.Sprintf("The On-Behalf-Of user %q was not found", raw))
		return false
	}
	return true
}

func decodeV1Body(w http.ResponseWriter, r *http.Request, target any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		v1Error(w, http.StatusBadRequest, "Could not read request body")
		return false
	}
	if err := json.Unmarshal(body, target); err != nil {
		v1Error(w, http.StatusUnprocessableEntity, "Validation error", v1FieldError{Message: "Request body must be valid JSON: " + err.Error()})
		return false
	}
	return true
}

func (s *server) handleV1CreateUser(w http.ResponseWriter, r *http.Request) {
	if !s.onBehalfOf(w, r) {
		return
	}
	var req struct {
		FirstName       string  `json:"first_name"`
		LastName        string  `json:"last_name"`
		Email           string  `json:"email"`
		SendEmailInvite bool    `json:"send_email_invite"`
		EmployeeID      *string `json:"employee_id"`
		OfficeIDs       []int64 `json:"office_ids"`
		DepartmentIDs   []int64 `json:"department_ids"`
	}
	if !decodeV1Body(w, r, &req) {
		return
	}
	var errs []v1FieldError
	if req.FirstName == "" {
		errs = append(errs, v1FieldError{Message: "Missing required field: first_name", Field: "first_name"})
	}
	if req.LastName == "" {
		errs = append(errs, v1FieldError{Message: "Missing required field: last_name", Field: "last_name"})
	}
	if !v3EmailPattern.MatchString(req.Email) {
		errs = append(errs, v1FieldError{Message: "Must be a valid email address", Field: "email"})
	}
	if len(errs) > 0 {
		v1Error(w, http.StatusUnprocessableEntity, "Validation error", errs...)
		return
	}

	s.store.mu.Lock()
	if s.store.userByEmail(req.Email) != nil {
		s.store.mu.Unlock()
		v1Error(w, http.StatusUnprocessableEntity, "Validation error", v1FieldError{Message: "Email has already been taken", Field: "email"})
		return
	}
	u := s.store.createUser(req.FirstName, req.LastName, req.Email, req.EmployeeID, req.OfficeIDs, req.DepartmentIDs)
	out := toV1User(u, false)
	s.store.mu.Unlock()

	writeJSON(w, http.StatusCreated, out)
}

func (s *server) handleV1PermissionLevel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		v1MethodNotAllowed(w, http.MethodPatch)
		return
	}
	if !s.onBehalfOf(w, r) {
		return
	}
	var req struct {
		User *struct {
			Email      string      `json:"email"`
			UserID     json.Number `json:"user_id"`
			EmployeeID string      `json:"employee_id"`
		} `json:"user"`
		Level string `json:"level"`
	}
	if !decodeV1Body(w, r, &req) {
		return
	}
	if req.User == nil || (req.User.Email == "" && req.User.UserID == "" && req.User.EmployeeID == "") {
		v1Error(w, http.StatusUnprocessableEntity, "Validation error",
			v1FieldError{Message: "One of email, user_id, or employee_id is required", Field: "user"})
		return
	}
	if req.Level != "basic" {
		v1Error(w, http.StatusUnprocessableEntity, "Validation error", v1FieldError{Message: "Must be one of: basic", Field: "level"})
		return
	}

	s.store.mu.Lock()
	var target *user
	switch {
	case req.User.UserID != "":
		if id, err := req.User.UserID.Int64(); err == nil {
			target = s.store.userByID(id)
		}
	case req.User.Email != "":
		target = s.store.userByEmail(req.User.Email)
	default:
		target = s.store.userByEmployeeID(req.User.EmployeeID)
	}
	if target != nil {
		s.store.demoteToBasic(target)
	}
	s.store.mu.Unlock()

	if target == nil {
		v1Error(w, http.StatusNotFound, "Resource not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}
