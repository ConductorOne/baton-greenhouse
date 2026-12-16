package main

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// Role kinds. The v3 API reports interviewer roles as deprecated_interviewer and
// lists the Site Admin role; v1 lists only the roles that can be assigned per job.
const (
	roleJobAdmin    = "job_admin"
	roleInterviewer = "interviewer"
	roleSiteAdmin   = "site_admin"
)

type user struct {
	ID            int64
	FirstName     string
	LastName      string
	PrimaryEmail  string
	Emails        []string
	Deactivated   bool
	SiteAdmin     bool
	EmployeeID    *string
	OfficeIDs     []int64
	DepartmentIDs []int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type role struct {
	ID        int64
	Kind      string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type jobPermission struct {
	ID        int64
	JobID     int64
	UserID    int64
	RoleID    int64
	Automated bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

type futureJobPermission struct {
	ID           int64
	OfficeID     *int64
	DepartmentID *int64
	UserID       int64
	RoleID       int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// store holds all mock state. Every read takes mu.RLock and every write mu.Lock.
// Slices are kept sorted by ascending ID.
type store struct {
	mu sync.RWMutex

	users       []*user
	roles       []role
	jobPerms    []jobPermission
	futurePerms []futureJobPermission

	nextUserID int64
	nextPermID int64
}

const (
	seedUserCount = 50
	seedJobCount  = 75
	officeCount   = 5
	deptCount     = 4
)

func newStore(seed int64) *store {
	rng := rand.New(rand.NewSource(seed)) //nolint:gosec // test server generating non-cryptographic mock data
	now := time.Now().UTC().Truncate(time.Millisecond)
	s := &store{}

	s.roles = []role{
		{ID: 101, Kind: roleInterviewer, Name: "Interviewer"},
		{ID: 102, Kind: roleJobAdmin, Name: "Standard"},
		{ID: 103, Kind: roleJobAdmin, Name: "Private"},
		{ID: 104, Kind: roleJobAdmin, Name: "Recruiter"},
		{ID: 105, Kind: roleJobAdmin, Name: "Coordinator"},
		{ID: 106, Kind: roleJobAdmin, Name: "Hiring Manager"},
		{ID: 107, Kind: roleInterviewer, Name: "Technical Interviewer"},
		{ID: 108, Kind: roleSiteAdmin, Name: "Site Admin"},
	}
	for i := range s.roles {
		s.roles[i].CreatedAt = now.Add(-365 * 24 * time.Hour)
		s.roles[i].UpdatedAt = now.Add(-30 * 24 * time.Hour)
	}
	var jobAdminRoles []int64
	for _, r := range s.roles {
		if r.Kind == roleJobAdmin {
			jobAdminRoles = append(jobAdminRoles, r.ID)
		}
	}

	s.nextPermID = 1000
	for i := 1; i <= seedUserCount; i++ {
		email := fmt.Sprintf("user%d@example-corp.com", i)
		u := &user{
			ID:           int64(i),
			FirstName:    fmt.Sprintf("UserFirst%d", i),
			LastName:     fmt.Sprintf("UserLast%d", i),
			PrimaryEmail: email,
			Emails:       []string{email},
			Deactivated:  i%10 == 0,
			SiteAdmin:    i%15 == 0 || i == 1,
			CreatedAt:    now.Add(-time.Duration(i*7*24) * time.Hour),
			UpdatedAt:    now.Add(-time.Duration(i*24) * time.Hour),
		}
		if i%3 != 0 {
			empID := fmt.Sprintf("EMP%04d", i)
			u.EmployeeID = &empID
		}
		if i%4 == 1 {
			u.Emails = append(u.Emails, fmt.Sprintf("alias%d@example-corp.com", i))
		}
		if rng.Intn(2) == 0 {
			u.OfficeIDs = []int64{int64(rng.Intn(officeCount) + 1)}
		}
		if rng.Intn(2) == 0 {
			u.DepartmentIDs = []int64{int64(rng.Intn(deptCount) + 1)}
		}
		s.users = append(s.users, u)

		// Basic users hold no per-job roles. Site Admins have implicit access to every
		// job, so they never appear in job permissions.
		basic := i%4 == 0 && !u.SiteAdmin
		if basic {
			continue
		}
		if !u.SiteAdmin {
			jobs := rng.Perm(seedJobCount)
			n := rng.Intn(seedJobCount/3) + 3
			for j := 0; j < n; j++ {
				s.nextPermID++
				s.jobPerms = append(s.jobPerms, jobPermission{
					ID:        s.nextPermID,
					JobID:     int64(jobs[j] + 1),
					UserID:    u.ID,
					RoleID:    jobAdminRoles[rng.Intn(len(jobAdminRoles))],
					Automated: rng.Intn(5) == 0,
					CreatedAt: u.CreatedAt,
					UpdatedAt: u.UpdatedAt,
				})
			}
		}
		for j := rng.Intn(4); j > 0; j-- {
			s.nextPermID++
			fp := futureJobPermission{
				ID:        s.nextPermID,
				UserID:    u.ID,
				RoleID:    jobAdminRoles[rng.Intn(len(jobAdminRoles))],
				CreatedAt: u.CreatedAt,
				UpdatedAt: u.UpdatedAt,
			}
			if rng.Intn(3) > 0 {
				id := int64(rng.Intn(officeCount) + 1)
				fp.OfficeID = &id
			}
			if rng.Intn(3) > 0 {
				id := int64(rng.Intn(deptCount) + 1)
				fp.DepartmentID = &id
			}
			s.futurePerms = append(s.futurePerms, fp)
		}
	}
	s.nextUserID = seedUserCount
	return s
}

// The helpers below expect the caller to hold mu.

func (s *store) userByID(id int64) *user {
	i := sort.Search(len(s.users), func(i int) bool { return s.users[i].ID >= id })
	if i < len(s.users) && s.users[i].ID == id {
		return s.users[i]
	}
	return nil
}

func (s *store) userByEmail(email string) *user {
	for _, u := range s.users {
		for _, e := range u.Emails {
			if strings.EqualFold(e, email) {
				return u
			}
		}
	}
	return nil
}

func (s *store) userByEmployeeID(empID string) *user {
	for _, u := range s.users {
		if u.EmployeeID != nil && *u.EmployeeID == empID {
			return u
		}
	}
	return nil
}

func (s *store) createUser(firstName, lastName, email string, employeeID *string, officeIDs, deptIDs []int64) *user {
	now := time.Now().UTC().Truncate(time.Millisecond)
	s.nextUserID++
	u := &user{
		ID:            s.nextUserID,
		FirstName:     firstName,
		LastName:      lastName,
		PrimaryEmail:  email,
		Emails:        []string{email},
		EmployeeID:    employeeID,
		OfficeIDs:     officeIDs,
		DepartmentIDs: deptIDs,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	s.users = append(s.users, u)
	return u
}

// demoteToBasic removes Site Admin access and every job and future job permission.
func (s *store) demoteToBasic(u *user) {
	changed := u.SiteAdmin
	u.SiteAdmin = false

	jp := s.jobPerms[:0]
	for _, p := range s.jobPerms {
		if p.UserID == u.ID {
			changed = true
			continue
		}
		jp = append(jp, p)
	}
	s.jobPerms = jp

	fp := s.futurePerms[:0]
	for _, p := range s.futurePerms {
		if p.UserID == u.ID {
			changed = true
			continue
		}
		fp = append(fp, p)
	}
	s.futurePerms = fp

	if changed {
		u.UpdatedAt = time.Now().UTC().Truncate(time.Millisecond)
	}
}
