package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tokenLifetime = time.Hour

	v3DefaultPerPage = 100
	maxPerPage       = 500
	maxFilterItems   = 50
)

// tokenStore remembers the access tokens /token has issued.
type tokenStore struct {
	mu     sync.RWMutex
	tokens map[string]time.Time
}

func newTokenStore() *tokenStore {
	return &tokenStore{tokens: make(map[string]time.Time)}
}

func (t *tokenStore) issue() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	t.mu.Lock()
	t.tokens[tok] = time.Now().Add(tokenLifetime)
	t.mu.Unlock()
	return tok, nil
}

func (t *tokenStore) valid(tok string) bool {
	t.mu.RLock()
	exp, ok := t.tokens[tok]
	t.mu.RUnlock()
	return ok && time.Now().Before(exp)
}

func v3Error(w http.ResponseWriter, status int, errs ...any) {
	if errs == nil {
		errs = []any{}
	}
	message := http.StatusText(status)
	if status == http.StatusUnprocessableEntity {
		message = "Unprocessable Content"
	}
	writeJSON(w, status, map[string]any{"message": message, "errors": errs})
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	v3Error(w, http.StatusMethodNotAllowed)
}

func (s *server) registerV3(mux *http.ServeMux, limiter *rateLimiter) {
	mux.HandleFunc("/token", s.handleToken)

	protect := func(h http.HandlerFunc) http.HandlerFunc { return s.requireBearer(limiter.wrap(h)) }
	mux.HandleFunc("/v3/users", protect(s.handleV3Users))
	mux.HandleFunc("/v3/user_roles", protect(getOnly(s.handleV3UserRoles)))
	mux.HandleFunc("/v3/user_job_permissions", protect(getOnly(s.handleV3JobPermissions)))
	mux.HandleFunc("/v3/future_job_permissions", protect(getOnly(s.handleV3FutureJobPermissions)))
	mux.HandleFunc("/v3/users/{id}/revoke_permissions", protect(s.handleV3RevokePermissions))
	mux.HandleFunc("/v3/", protect(func(w http.ResponseWriter, r *http.Request) {
		v3Error(w, http.StatusNotFound)
	}))
}

func getOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		h(w, r)
	}
}

// handleToken implements the OAuth2 client credentials grant of auth.greenhouse.io/token.
func (s *server) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "invalid_request"})
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok || id != s.creds.clientID || secret != s.creds.clientSecret {
		w.Header().Set("WWW-Authenticate", `Basic realm="greenhouse"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if gt := r.PostForm.Get("grant_type"); gt != "client_credentials" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	if sub := r.PostForm.Get("sub"); sub != "" {
		subID, err := strconv.ParseInt(sub, 10, 64)
		s.store.mu.RLock()
		found := err == nil && s.store.userByID(subID) != nil
		s.store.mu.RUnlock()
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	}
	tok, err := s.tokens.issue()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"token_type":   "Bearer",
		"access_token": tok,
		"expires_in":   int(tokenLifetime.Seconds()),
	})
}

func (s *server) requireBearer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !s.tokens.valid(strings.TrimSpace(tok)) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="greenhouse"`)
			v3Error(w, http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// --- v3 wire types ---

type v3User struct {
	ID                    int64      `json:"id"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
	FirstName             string     `json:"first_name"`
	LastName              string     `json:"last_name"`
	PrimaryEmail          string     `json:"primary_email"`
	JobTitle              *string    `json:"job_title"`
	AgencyID              *int64     `json:"agency_id"`
	Name                  string     `json:"name"`
	Deactivated           bool       `json:"deactivated"`
	SiteAdmin             bool       `json:"site_admin"`
	EmployeeID            *string    `json:"employee_id"`
	LinkedCandidateIDs    []int64    `json:"linked_candidate_ids"`
	OfficeIDs             []int64    `json:"office_ids"`
	DepartmentIDs         []int64    `json:"department_ids"`
	ExternalOfficeIDs     []string   `json:"external_office_ids"`
	ExternalDepartmentIDs []string   `json:"external_department_ids"`
	InterviewerTags       []struct{} `json:"interviewer_tags"`
	Emails                []string   `json:"emails"`
	CustomFields          struct{}   `json:"custom_fields"`
}

func toV3User(u *user) v3User {
	return v3User{
		ID:                    u.ID,
		CreatedAt:             u.CreatedAt,
		UpdatedAt:             u.UpdatedAt,
		FirstName:             u.FirstName,
		LastName:              u.LastName,
		PrimaryEmail:          u.PrimaryEmail,
		Name:                  strings.TrimSpace(u.FirstName + " " + u.LastName),
		Deactivated:           u.Deactivated,
		SiteAdmin:             u.SiteAdmin,
		EmployeeID:            u.EmployeeID,
		LinkedCandidateIDs:    []int64{},
		OfficeIDs:             nonNil(u.OfficeIDs),
		DepartmentIDs:         nonNil(u.DepartmentIDs),
		ExternalOfficeIDs:     []string{},
		ExternalDepartmentIDs: []string{},
		InterviewerTags:       []struct{}{},
		Emails:                append([]string{}, u.Emails...),
	}
}

func nonNil(ids []int64) []int64 {
	return append([]int64{}, ids...)
}

type v3UserRole struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	RoleType  string    `json:"role_type"`
	Name      string    `json:"name"`
}

type v3JobPermission struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	JobID     int64     `json:"job_id"`
	UserID    int64     `json:"user_id"`
	RoleID    int64     `json:"role_id"`
	Automated bool      `json:"automated"`
}

type v3FutureJobPermission struct {
	ID           int64     `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	DepartmentID *int64    `json:"department_id"`
	UserID       int64     `json:"user_id"`
	OfficeID     *int64    `json:"office_id"`
	RoleID       int64     `json:"role_id"`
}

// --- v3 cursor pagination ---

type filterKind int

const (
	intListFilter filterKind = iota
	strListFilter
	stringFilter
	boolFilter
)

// listFilters holds the validated filters of a list request.
type listFilters struct {
	ints  map[string]map[int64]bool
	strs  map[string]map[string]bool
	str   map[string]string
	bools map[string]bool
}

// matchInt reports whether v passes the integer-list filter named key (absent filters pass).
func (f listFilters) matchInt(key string, v int64) bool {
	set, ok := f.ints[key]
	return !ok || set[v]
}

func (f listFilters) matchAnyInt(key string, vs []int64) bool {
	set, ok := f.ints[key]
	if !ok {
		return true
	}
	for _, v := range vs {
		if set[v] {
			return true
		}
	}
	return false
}

func (f listFilters) matchIntPtr(key string, v *int64) bool {
	set, ok := f.ints[key]
	if !ok {
		return true
	}
	return v != nil && set[*v]
}

// v3Cursor is the opaque cursor payload: the next page holds rows with id < Before.
type v3Cursor struct {
	Before  int64      `json:"b"`
	PerPage int        `json:"n"`
	Filters url.Values `json:"f,omitempty"`
}

type v3Row struct {
	id   int64
	body any
}

type listSpec struct {
	filters map[string]filterKind
	// collect returns every row that passes the filters. It runs under the store read lock.
	collect func(f listFilters) []v3Row
}

func parseFilters(raw url.Values, spec map[string]filterKind) (listFilters, url.Values, any) {
	f := listFilters{
		ints:  map[string]map[int64]bool{},
		strs:  map[string]map[string]bool{},
		str:   map[string]string{},
		bools: map[string]bool{},
	}
	kept := url.Values{}
	for key, kind := range spec {
		if !raw.Has(key) {
			continue
		}
		val := raw.Get(key)
		kept.Set(key, val)
		switch kind {
		case intListFilter, strListFilter:
			parts := strings.Split(val, ",")
			if len(parts) > maxFilterItems {
				return f, nil, map[string]string{key: fmt.Sprintf("size must be less than or equal to %d", maxFilterItems)}
			}
			if kind == strListFilter {
				set := map[string]bool{}
				for _, p := range parts {
					set[strings.TrimSpace(p)] = true
				}
				f.strs[key] = set
				continue
			}
			set := map[int64]bool{}
			for _, p := range parts {
				n, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
				if err != nil {
					return f, nil, map[string]string{key: fmt.Sprintf("`%s` is not a valid integer", p)}
				}
				set[n] = true
			}
			f.ints[key] = set
		case boolFilter:
			b, err := strconv.ParseBool(val)
			if err != nil {
				return f, nil, map[string]string{key: fmt.Sprintf("`%s` is not a valid boolean", val)}
			}
			f.bools[key] = b
		default:
			f.str[key] = val
		}
	}
	return f, kept, nil
}

func encodeCursor(c v3Cursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (v3Cursor, error) {
	var c v3Cursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if c.PerPage < 1 || c.PerPage > maxPerPage || c.Before < 1 {
		return c, errors.New("cursor out of range")
	}
	return c, nil
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func (s *server) serveV3List(w http.ResponseWriter, r *http.Request, spec listSpec) {
	q := r.URL.Query()
	var cur v3Cursor
	if q.Has("cursor") {
		if len(q) > 1 {
			v3Error(w, http.StatusUnprocessableEntity, "When passing a cursor, do not include other query params.")
			return
		}
		c, err := decodeCursor(q.Get("cursor"))
		if err != nil {
			v3Error(w, http.StatusUnprocessableEntity, "Invalid cursor.")
			return
		}
		cur = c
	} else {
		cur.PerPage = v3DefaultPerPage
		if q.Has("per_page") {
			raw := q.Get("per_page")
			n, err := strconv.Atoi(raw)
			switch {
			case err != nil:
				v3Error(w, http.StatusUnprocessableEntity, map[string]string{"per_page": fmt.Sprintf("`%s` is not a valid integer", raw)})
				return
			case n > maxPerPage:
				v3Error(w, http.StatusUnprocessableEntity, map[string]string{"per_page": fmt.Sprintf("`%d` number is greater than: %d", n, maxPerPage)})
				return
			case n < 1:
				v3Error(w, http.StatusUnprocessableEntity, map[string]string{"per_page": fmt.Sprintf("`%d` number is less than: 1", n)})
				return
			}
			cur.PerPage = n
		}
		cur.Filters = q
	}

	filters, kept, ferr := parseFilters(cur.Filters, spec.filters)
	if ferr != nil {
		v3Error(w, http.StatusUnprocessableEntity, ferr)
		return
	}

	s.store.mu.RLock()
	rows := spec.collect(filters)
	s.store.mu.RUnlock()

	sort.Slice(rows, func(i, j int) bool { return rows[i].id > rows[j].id })
	if cur.Before > 0 {
		i := sort.Search(len(rows), func(i int) bool { return rows[i].id < cur.Before })
		rows = rows[i:]
	}
	page := rows
	if len(page) > cur.PerPage {
		page = rows[:cur.PerPage]
		next := encodeCursor(v3Cursor{Before: page[len(page)-1].id, PerPage: cur.PerPage, Filters: kept})
		link := url.URL{Scheme: requestScheme(r), Host: r.Host, Path: r.URL.Path, RawQuery: "cursor=" + next}
		w.Header().Set("Link", fmt.Sprintf(`<%s>; rel="next"`, link.String()))
	}
	out := make([]any, 0, len(page))
	for _, row := range page {
		out = append(out, row.body)
	}
	writeJSON(w, http.StatusOK, out)
}

// --- v3 handlers ---

var usersFilters = map[string]filterKind{
	"ids":            intListFilter,
	"office_ids":     intListFilter,
	"department_ids": intListFilter,
	"employee_ids":   strListFilter,
	"primary_email":  stringFilter,
	"deactivated":    boolFilter,
}

func (s *server) handleV3Users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.serveV3List(w, r, listSpec{filters: usersFilters, collect: func(f listFilters) []v3Row {
			var rows []v3Row
			for _, u := range s.store.users {
				if !f.matchInt("ids", u.ID) || !f.matchAnyInt("office_ids", u.OfficeIDs) || !f.matchAnyInt("department_ids", u.DepartmentIDs) {
					continue
				}
				if set, ok := f.strs["employee_ids"]; ok && (u.EmployeeID == nil || !set[*u.EmployeeID]) {
					continue
				}
				if email, ok := f.str["primary_email"]; ok && !strings.EqualFold(email, u.PrimaryEmail) {
					continue
				}
				if d, ok := f.bools["deactivated"]; ok && d != u.Deactivated {
					continue
				}
				rows = append(rows, v3Row{id: u.ID, body: toV3User(u)})
			}
			return rows
		}})
	case http.MethodPost:
		s.handleV3CreateUser(w, r)
	default:
		methodNotAllowed(w, "GET, POST")
	}
}

func (s *server) handleV3UserRoles(w http.ResponseWriter, r *http.Request) {
	s.serveV3List(w, r, listSpec{filters: map[string]filterKind{"ids": intListFilter}, collect: func(f listFilters) []v3Row {
		var rows []v3Row
		for _, ro := range s.store.roles {
			if !f.matchInt("ids", ro.ID) {
				continue
			}
			roleType := ro.Kind
			if roleType == roleInterviewer {
				roleType = "deprecated_interviewer"
			}
			rows = append(rows, v3Row{id: ro.ID, body: v3UserRole{
				ID: ro.ID, CreatedAt: ro.CreatedAt, UpdatedAt: ro.UpdatedAt, RoleType: roleType, Name: ro.Name,
			}})
		}
		return rows
	}})
}

func (s *server) handleV3JobPermissions(w http.ResponseWriter, r *http.Request) {
	spec := map[string]filterKind{"ids": intListFilter, "job_ids": intListFilter, "user_ids": intListFilter, "role_ids": intListFilter}
	s.serveV3List(w, r, listSpec{filters: spec, collect: func(f listFilters) []v3Row {
		var rows []v3Row
		for _, p := range s.store.jobPerms {
			if !f.matchInt("ids", p.ID) || !f.matchInt("job_ids", p.JobID) || !f.matchInt("user_ids", p.UserID) || !f.matchInt("role_ids", p.RoleID) {
				continue
			}
			rows = append(rows, v3Row{id: p.ID, body: v3JobPermission{
				ID: p.ID, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, JobID: p.JobID, UserID: p.UserID, RoleID: p.RoleID, Automated: p.Automated,
			}})
		}
		return rows
	}})
}

func (s *server) handleV3FutureJobPermissions(w http.ResponseWriter, r *http.Request) {
	spec := map[string]filterKind{
		"ids": intListFilter, "user_ids": intListFilter, "role_ids": intListFilter,
		"office_ids": intListFilter, "department_ids": intListFilter,
	}
	s.serveV3List(w, r, listSpec{filters: spec, collect: func(f listFilters) []v3Row {
		var rows []v3Row
		for _, p := range s.store.futurePerms {
			if !f.matchInt("ids", p.ID) || !f.matchInt("user_ids", p.UserID) || !f.matchInt("role_ids", p.RoleID) ||
				!f.matchIntPtr("office_ids", p.OfficeID) || !f.matchIntPtr("department_ids", p.DepartmentID) {
				continue
			}
			rows = append(rows, v3Row{id: p.ID, body: v3FutureJobPermission{
				ID: p.ID, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, DepartmentID: p.DepartmentID,
				UserID: p.UserID, OfficeID: p.OfficeID, RoleID: p.RoleID,
			}})
		}
		return rows
	}})
}

// createUserProperties are the requestBody properties of POST /v3/users.
var createUserProperties = map[string]bool{
	"send_email_invite":       true,
	"first_name":              true,
	"last_name":               true,
	"primary_email":           true,
	"job_title":               true,
	"employee_id":             true,
	"office_ids":              true,
	"external_office_ids":     true,
	"department_ids":          true,
	"external_department_ids": true,
	"interviewer_tag_ids":     true,
	"custom_fields":           true,
}

var v3EmailPattern = regexp.MustCompile(`^[^@\s]+@(?:[-A-Za-z0-9]+\.)+[A-Za-z]{2,}$`)

const maxNameLength = 255

func (s *server) handleV3CreateUser(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		v3Error(w, http.StatusBadRequest)
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		v3Error(w, http.StatusUnprocessableEntity, "Request body must be a JSON object.")
		return
	}
	var errs []any
	for key := range raw {
		if !createUserProperties[key] {
			errs = append(errs, map[string]string{key: "is not a permitted property"})
		}
	}
	for _, key := range []string{"first_name", "last_name", "primary_email"} {
		if _, ok := raw[key]; !ok {
			errs = append(errs, map[string]string{key: "is missing"})
		}
	}
	if len(errs) > 0 {
		v3Error(w, http.StatusUnprocessableEntity, errs...)
		return
	}

	var req struct {
		SendEmailInvite *bool    `json:"send_email_invite"`
		FirstName       string   `json:"first_name"`
		LastName        string   `json:"last_name"`
		PrimaryEmail    string   `json:"primary_email"`
		JobTitle        *string  `json:"job_title"`
		EmployeeID      *string  `json:"employee_id"`
		OfficeIDs       []int64  `json:"office_ids"`
		ExternalOffices []string `json:"external_office_ids"`
		DepartmentIDs   []int64  `json:"department_ids"`
		ExternalDepts   []string `json:"external_department_ids"`
		InterviewerTags []int64  `json:"interviewer_tag_ids"`
		CustomFields    []any    `json:"custom_fields"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			v3Error(w, http.StatusUnprocessableEntity, map[string]string{typeErr.Field: "has the wrong type"})
			return
		}
		v3Error(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if req.FirstName == "" || len(req.FirstName) > maxNameLength {
		errs = append(errs, map[string]string{"first_name": "must be between 1 and 255 characters"})
	}
	if req.LastName == "" || len(req.LastName) > maxNameLength {
		errs = append(errs, map[string]string{"last_name": "must be between 1 and 255 characters"})
	}
	if _, perr := mail.ParseAddress(req.PrimaryEmail); perr != nil || !v3EmailPattern.MatchString(req.PrimaryEmail) {
		errs = append(errs, map[string]string{"primary_email": "is not a valid email address"})
	}
	if len(errs) > 0 {
		v3Error(w, http.StatusUnprocessableEntity, errs...)
		return
	}

	s.store.mu.Lock()
	if s.store.userByEmail(req.PrimaryEmail) != nil {
		s.store.mu.Unlock()
		v3Error(w, http.StatusUnprocessableEntity, map[string]string{"primary_email": "has already been taken"})
		return
	}
	u := s.store.createUser(req.FirstName, req.LastName, req.PrimaryEmail, req.EmployeeID, req.OfficeIDs, req.DepartmentIDs)
	out := toV3User(u)
	s.store.mu.Unlock()
	out.JobTitle = req.JobTitle

	writeJSON(w, http.StatusCreated, out)
}

func (s *server) handleV3RevokePermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, http.MethodPost)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		v3Error(w, http.StatusNotFound)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		v3Error(w, http.StatusBadRequest)
		return
	}
	if len(strings.TrimSpace(string(body))) > 0 {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
			v3Error(w, http.StatusUnprocessableEntity, "Request body must be a JSON object.")
			return
		}
		for key := range obj {
			v3Error(w, http.StatusUnprocessableEntity, map[string]string{key: "is not a permitted property"})
			return
		}
	}

	s.store.mu.Lock()
	u := s.store.userByID(id)
	if u != nil {
		s.store.demoteToBasic(u)
	}
	s.store.mu.Unlock()

	if u == nil {
		v3Error(w, http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
