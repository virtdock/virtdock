package auth

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	db "github.com/virtdock/virtdock/internal/store"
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

// record is a user as stored in the database.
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

// store keeps the users who have signed in, in the database (collection
// users). It reads through: nothing is cached, so a role change or a
// "sign out everywhere" made by another virtdock instance sharing the
// database applies at once. Changes run in a transaction on the
// collection, so checks like "not the last admin" hold across instances.
type store struct {
	db db.Store
}

func openStore(st db.Store) *store { return &store{db: st} }

// all returns every user; callers in a transaction pass it as d.
func all(ctx context.Context, d db.Docs) (map[string]*record, error) {
	list, err := db.ListJSON[*record](ctx, d, db.Users, func(id string, err error) {
		slog.Warn("skipping a user that doesn't decode", "user", id, "err", err)
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]*record, len(list))
	for _, r := range list {
		if !r.Role.Valid() {
			r.Role = RolePending
		}
		out[r.ID] = r
	}
	return out, nil
}

func one(ctx context.Context, d db.Docs, id string) (*record, error) {
	r, err := db.GetJSON[*record](ctx, d, db.Users, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil, errNoUser
	}
	if err != nil {
		return nil, err
	}
	if !r.Role.Valid() {
		r.Role = RolePending
	}
	return r, nil
}

func put(ctx context.Context, d db.Docs, r *record) error {
	return db.PutJSON(ctx, d, db.Users, r.ID, r)
}

func admins(users map[string]*record) int {
	n := 0
	for _, r := range users {
		if r.Role == RoleAdmin {
			n++
		}
	}
	return n
}

// update runs fn on one user in a transaction and saves it.
func (s *store) update(id string, fn func(r *record, users func() (map[string]*record, error)) error) (User, error) {
	ctx, cancel := db.Ctx()
	defer cancel()
	var out User
	err := s.db.Tx(ctx, db.Users, func(tx db.Docs) error {
		r, err := one(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(r, func() (map[string]*record, error) { return all(ctx, tx) }); err != nil {
			return err
		}
		out = r.User
		return put(ctx, tx, r)
	})
	return out, err
}

// get returns a user and their epoch. A database error counts as "no such
// user" (the request is refused), and is logged.
func (s *store) get(id string) (User, int, bool) {
	ctx, cancel := db.Ctx()
	defer cancel()
	r, err := one(ctx, s.db, id)
	if err != nil {
		if !errors.Is(err, errNoUser) {
			slog.Error("reading a user from the database", "user", id, "err", err)
		}
		return User{}, 0, false
	}
	return r.User, r.Epoch, true
}

func (s *store) list() []User {
	ctx, cancel := db.Ctx()
	defer cancel()
	users, err := all(ctx, s.db)
	if err != nil {
		slog.Error("reading users from the database", "err", err)
	}
	out := make([]User, 0, len(users))
	for _, r := range users {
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

// hasAdmin reports whether some user is an admin. On a database error it
// says yes: that keeps the setup token (which makes its holder admin)
// out of play rather than offering it by mistake.
func (s *store) hasAdmin() bool {
	ctx, cancel := db.Ctx()
	defer cancel()
	users, err := all(ctx, s.db)
	if err != nil {
		slog.Error("reading users from the database", "err", err)
		return true
	}
	return admins(users) > 0
}

// signIn records a sign-in. The profile (name, email, groups…) is refreshed
// from the identity provider every time. configAdmin is whether the config's
// admin rules match this user; def is the role for a new user.
func (s *store) signIn(u User, configAdmin bool, def Role) (User, int, error) {
	ctx, cancel := db.Ctx()
	defer cancel()
	var out User
	var epoch int
	err := s.db.Tx(ctx, db.Users, func(tx db.Docs) error {
		now := time.Now().UTC().Truncate(time.Second)
		r, err := one(ctx, tx, u.ID)
		switch {
		case errors.Is(err, errNoUser):
			r = &record{User: User{ID: u.ID, Role: def, Created: now}, Epoch: newEpoch()}
		case err != nil:
			return err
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
		out, epoch = r.User, r.Epoch
		return put(ctx, tx, r)
	})
	if err != nil {
		return User{}, 0, err
	}
	return out, epoch, nil
}

// reconcile drops the admin role of users who got it from the config's
// admin rules when the rules no longer match them, so a config change
// takes effect at startup rather than at their next sign-in. rulesFor
// returns the rules for a provider ID ("local" for host accounts).
func (s *store) reconcile(rulesFor func(provider string) (adminRules, bool)) error {
	ctx, cancel := db.Ctx()
	defer cancel()
	return s.db.Tx(ctx, db.Users, func(tx db.Docs) error {
		users, err := all(ctx, tx)
		if err != nil {
			return err
		}
		for _, r := range users {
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
			slog.Warn("admin role removed: the config no longer makes this user an admin", "user", r.ID, "role", def)
			if err := put(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *store) setRole(id string, role Role) (User, error) {
	if !role.Valid() {
		return User{}, fmt.Errorf("unknown role %q", role)
	}
	return s.update(id, func(r *record, users func() (map[string]*record, error)) error {
		if r.Role == role {
			return nil
		}
		if r.ConfigAdmin {
			return ErrManagedRole
		}
		if r.Role == RoleAdmin {
			u, err := users()
			if err != nil {
				return err
			}
			if admins(u) == 1 {
				return ErrLastAdmin
			}
		}
		r.Role = role
		return nil
	})
}

// claimAdmin makes id an admin, but only while there is none.
func (s *store) claimAdmin(id string) (User, error) {
	return s.update(id, func(r *record, users func() (map[string]*record, error)) error {
		u, err := users()
		if err != nil {
			return err
		}
		if admins(u) > 0 {
			return errors.New("virtdock already has an admin; ask them to approve you")
		}
		r.Role = RoleAdmin
		return nil
	})
}

// revoke signs the user out of every session.
func (s *store) revoke(id string) error {
	_, err := s.update(id, func(r *record, _ func() (map[string]*record, error)) error {
		r.Epoch = newEpoch()
		return nil
	})
	return err
}

func (s *store) remove(id string) error {
	ctx, cancel := db.Ctx()
	defer cancel()
	return s.db.Tx(ctx, db.Users, func(tx db.Docs) error {
		users, err := all(ctx, tx)
		if err != nil {
			return err
		}
		r, ok := users[id]
		if !ok {
			return errNoUser
		}
		if r.Role == RoleAdmin && admins(users) == 1 {
			return ErrLastAdmin
		}
		return tx.Delete(ctx, db.Users, id)
	})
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
