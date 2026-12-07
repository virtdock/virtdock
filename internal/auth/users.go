package auth

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Role is what a user may do. Each role includes the ones before it.
type Role string

const (
	// RolePending is a user who signed in but has not been approved yet.
	RolePending Role = "pending"
	// RoleViewer sees dashboards, metrics and logs.
	RoleViewer Role = "viewer"
	// RoleOperator runs VMs: power, consoles, create and change them through
	// the forms, snapshots, migration between nodes, images in pools.
	RoleOperator Role = "operator"
	// RoleAdmin manages the hosts themselves (terminal, power, firewall,
	// networks, pools, raw XML, passthrough, host paths) and the users.
	RoleAdmin Role = "admin"
)

var roleRank = map[Role]int{RolePending: 0, RoleViewer: 1, RoleOperator: 2, RoleAdmin: 3}

// Valid reports whether r is one of the four roles.
func (r Role) Valid() bool { _, ok := roleRank[r]; return ok }

// AtLeast reports whether r includes min.
func (r Role) AtLeast(min Role) bool { return roleRank[r] >= roleRank[min] }

// ErrLastAdmin is returned when a change would leave virtdock without an
// admin.
var ErrLastAdmin = errors.New("virtdock needs at least one admin")

// ErrManagedRole is returned when the UI tries to change a role that comes
// from the config (adminUsers / adminGroups).
var ErrManagedRole = errors.New("this user is an admin through the config file (adminUsers / adminGroups); change it there")

// record is a user as stored in users.json.
type record struct {
	User
	// Epoch is part of every session cookie; a new random value signs the
	// user out everywhere. It is random rather than a counter so that a
	// removed user who signs in again does not revive old cookies.
	Epoch int `json:"epoch"`
}

func newEpoch() int {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int(binary.BigEndian.Uint64(b[:]) >> 2)
}

// store keeps the users who have signed in, in <dataDir>/users.json.
type store struct {
	mu    sync.Mutex
	path  string
	users map[string]*record
}

func openStore(dataDir string) (*store, error) {
	s := &store{path: filepath.Join(dataDir, "users.json"), users: map[string]*record{}}
	raw, err := os.ReadFile(s.path)
	switch {
	case os.IsNotExist(err):
		return s, nil
	case err != nil:
		return nil, err
	}
	var file struct {
		Users []*record `json:"users"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	for _, r := range file.Users {
		if !r.Role.Valid() {
			r.Role = RolePending
		}
		s.users[r.ID] = r
	}
	return s, nil
}

// save writes the file atomically; callers hold s.mu.
func (s *store) save() error {
	list := make([]*record, 0, len(s.users))
	for _, r := range s.users {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	b, err := json.MarshalIndent(map[string]any{"users": list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *store) get(id string) (User, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return User{}, 0, false
	}
	return r.User, r.Epoch, true
}

func (s *store) list() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]User, 0, len(s.users))
	for _, r := range s.users {
		out = append(out, r.User)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return roleRank[out[i].Role] > roleRank[out[j].Role]
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (s *store) adminsLocked() int {
	n := 0
	for _, r := range s.users {
		if r.Role == RoleAdmin {
			n++
		}
	}
	return n
}

func (s *store) hasAdmin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.adminsLocked() > 0
}

// signIn records a sign-in. The profile (name, email, groups…) is refreshed
// from the identity provider every time. configAdmin is whether the config's
// admin rules match this user; def is the role for a new user.
func (s *store) signIn(u User, configAdmin bool, def Role) (User, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC().Truncate(time.Second)
	r, ok := s.users[u.ID]
	if !ok {
		r = &record{User: User{ID: u.ID, Role: def, Created: now}, Epoch: newEpoch()}
		s.users[u.ID] = r
	}
	r.Login, r.Name, r.Email, r.Avatar, r.Provider, r.Groups = u.Login, u.Name, u.Email, u.Avatar, u.Provider, u.Groups
	r.LastLogin = now
	switch {
	case configAdmin:
		r.Role, r.ConfigAdmin = RoleAdmin, true
	case r.ConfigAdmin:
		// The config no longer makes this user an admin.
		r.Role, r.ConfigAdmin = def, false
	}
	if err := s.save(); err != nil {
		return User{}, 0, err
	}
	return r.User, r.Epoch, nil
}

// reconcile drops the admin role of users who got it from the config's
// admin rules when the rules no longer match them, so a config change
// takes effect at startup rather than at their next sign-in. rulesFor
// returns the rules for a provider ID ("local" for host accounts).
func (s *store) reconcile(rulesFor func(provider string) (adminRules, bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, r := range s.users {
		if !r.ConfigAdmin {
			continue
		}
		rr, ok := rulesFor(r.Provider)
		if ok && matchesAdmin(rr, &r.User) {
			continue
		}
		def := rr.def
		if !def.Valid() || !ok {
			def = RolePending
		}
		r.Role, r.ConfigAdmin, r.Epoch = def, false, newEpoch()
		changed = true
		slog.Warn("admin role removed: the config no longer makes this user an admin", "user", r.ID, "role", def)
	}
	if !changed {
		return nil
	}
	return s.save()
}

func (s *store) setRole(id string, role Role) (User, error) {
	if !role.Valid() {
		return User{}, fmt.Errorf("unknown role %q", role)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return User{}, errNoUser
	}
	if r.Role == role {
		return r.User, nil
	}
	if r.ConfigAdmin {
		return User{}, ErrManagedRole
	}
	if r.Role == RoleAdmin && s.adminsLocked() == 1 {
		return User{}, ErrLastAdmin
	}
	r.Role = role
	return r.User, s.save()
}

// claimAdmin makes id an admin, but only while there is none.
func (s *store) claimAdmin(id string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return User{}, errNoUser
	}
	if s.adminsLocked() > 0 {
		return User{}, errors.New("virtdock already has an admin; ask them to approve you")
	}
	r.Role = RoleAdmin
	return r.User, s.save()
}

// revoke signs the user out of every session.
func (s *store) revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return errNoUser
	}
	r.Epoch = newEpoch()
	return s.save()
}

func (s *store) remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return errNoUser
	}
	if r.Role == RoleAdmin && s.adminsLocked() == 1 {
		return ErrLastAdmin
	}
	delete(s.users, id)
	return s.save()
}

var errNoUser = errors.New("no such user")

// matchesAdmin reports whether u matches the admin rules.
func matchesAdmin(rr adminRules, u *User) bool {
	if matchesUser(rr.users, u, rr.oidc) {
		return true
	}
	for _, g := range rr.groups {
		if slices.Contains(u.Groups, g) {
			return true
		}
	}
	return false
}

// matchesUser reports whether one of entries names u: by login, by verified
// email, or by subject (the part of the ID after "<provider>:"). For OIDC
// providers the login is preferred_username, which users can often change
// themselves, so it never matches there.
func matchesUser(entries []string, u *User, oidc bool) bool {
	email := ""
	if u.EmailVerified {
		email = strings.ToLower(u.Email)
	}
	_, subject, _ := strings.Cut(u.ID, ":")
	for _, a := range entries {
		switch {
		case !oidc && strings.EqualFold(a, u.Login),
			email != "" && strings.ToLower(a) == email,
			oidc && subject != "" && a == subject:
			return true
		}
	}
	return false
}

type adminRules struct {
	users, groups []string
	def           Role
	oidc          bool // match users by subject or verified email only
}
