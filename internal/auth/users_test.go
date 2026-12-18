package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func newTestService(t *testing.T, mutate func(*config.Config)) *Service {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Auth.Local.Mode = "disabled"
	cfg.Auth.Local.DefaultRole = "pending"
	if mutate != nil {
		mutate(cfg)
	}
	s, err := New(cfg, storetest.New(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// signInRecorder signs u in and returns the session cookie.
func signInCookie(t *testing.T, s *Service, u User, rules adminRules) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	if _, err := s.signIn(w, httptest.NewRequest("GET", "/", nil), u, rules); err != nil {
		t.Fatal(err)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestRoles(t *testing.T) {
	if !RoleAdmin.AtLeast(RoleOperator) || RoleViewer.AtLeast(RoleOperator) || RolePending.AtLeast(RoleViewer) {
		t.Fatal("role order")
	}
	if Role("root").Valid() {
		t.Fatal("unknown role accepted")
	}
}

func TestStoreLifecycle(t *testing.T) {
	path := t.TempDir() + "/virtdock.db"
	st := openStore(storetest.Open(t, path))
	u, _, err := st.signIn(User{ID: "gh:1", Login: "alice"}, false, RolePending)
	if err != nil || u.Role != RolePending {
		t.Fatalf("new user: %+v %v", u, err)
	}
	if _, err := st.claimAdmin("gh:1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.signIn(User{ID: "gh:2", Login: "bob"}, false, RoleViewer); err != nil {
		t.Fatal(err)
	}
	if _, err := st.claimAdmin("gh:2"); err == nil {
		t.Fatal("second claim must fail while an admin exists")
	}
	if _, err := st.setRole("gh:1", RoleViewer); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demoting the last admin: %v", err)
	}
	if err := st.remove("gh:1"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("removing the last admin: %v", err)
	}
	if _, err := st.setRole("gh:2", RoleOperator); err != nil {
		t.Fatal(err)
	}
	// A sign-in keeps the role an admin gave.
	if u, _, _ := st.signIn(User{ID: "gh:2", Login: "bob", Name: "Bob"}, false, RolePending); u.Role != RoleOperator || u.Name != "Bob" {
		t.Fatalf("re-sign-in: %+v", u)
	}
	// Reopening reads the database back.
	st2 := openStore(storetest.Open(t, path))
	if u, _, ok := st2.get("gh:2"); !ok || u.Role != RoleOperator {
		t.Fatalf("persisted: %+v %v", u, ok)
	}
}

func TestConfigAdmin(t *testing.T) {
	st := openStore(storetest.New(t))
	u, _, _ := st.signIn(User{ID: "x:1", Login: "carol"}, true, RolePending)
	if u.Role != RoleAdmin || !u.ConfigAdmin {
		t.Fatalf("config admin: %+v", u)
	}
	if _, err := st.setRole("x:1", RoleViewer); !errors.Is(err, ErrManagedRole) {
		t.Fatalf("UI change of a config admin: %v", err)
	}
	// Removed from the config: back to the default role.
	if u, _, _ := st.signIn(User{ID: "x:1", Login: "carol"}, false, RolePending); u.Role != RolePending || u.ConfigAdmin {
		t.Fatalf("after config change: %+v", u)
	}
}

func TestRemovedUserOldCookie(t *testing.T) {
	s := newTestService(t, nil)
	u := User{ID: "gh:9", Login: "dave", Provider: "gh"}
	old := signInCookie(t, s, u, adminRules{def: RoleViewer})
	if err := s.users.remove(u.ID); err != nil {
		t.Fatal(err)
	}
	signInCookie(t, s, u, adminRules{def: RoleViewer})
	r := httptest.NewRequest("GET", "/api/auth/me", nil)
	r.AddCookie(old)
	if s.userFromRequest(r) != nil {
		t.Fatal("a cookie from before the user was removed still works")
	}
}

func TestReconcile(t *testing.T) {
	st := openStore(storetest.New(t))
	_, _, _ = st.signIn(User{ID: "local:carol", Login: "carol", Provider: "local"}, true, RolePending)
	_, _, _ = st.signIn(User{ID: "local:root", Login: "root", Provider: "local"}, true, RolePending)
	rules := adminRules{users: []string{"root"}, def: RoleViewer}
	if err := st.reconcile(func(string) (adminRules, bool) { return rules, true }); err != nil {
		t.Fatal(err)
	}
	if u, _, _ := st.get("local:carol"); u.Role != RoleViewer || u.ConfigAdmin {
		t.Fatalf("carol should lose admin: %+v", u)
	}
	if u, _, _ := st.get("local:root"); u.Role != RoleAdmin {
		t.Fatalf("root should stay admin: %+v", u)
	}
}

func TestMatchesAdmin(t *testing.T) {
	rr := adminRules{users: []string{"Alice", "boss@example.com"}, groups: []string{"wheel"}}
	for _, c := range []struct {
		u    User
		want bool
	}{
		{User{Login: "alice"}, true},
		{User{Login: "x", Email: "boss@example.com", EmailVerified: true}, true},
		{User{Login: "x", Email: "boss@example.com"}, false},
		{User{Login: "x", Groups: []string{"wheel"}}, true},
		{User{Login: "x"}, false},
	} {
		if got := matchesAdmin(rr, &c.u); got != c.want {
			t.Errorf("%+v: got %v", c.u, got)
		}
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(3, time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for range 3 {
		if b, _ := l.blocked("ip:1"); b {
			t.Fatal("blocked too early")
		}
		l.fail("ip:1", "user:a")
	}
	if b, _ := l.blocked("ip:2", "user:a"); !b {
		t.Fatal("user key not blocked")
	}
	now = now.Add(61 * time.Second)
	if b, _ := l.blocked("ip:1"); b {
		t.Fatal("still blocked after the window")
	}
}

func TestMiddlewareSessionsAndPending(t *testing.T) {
	s := newTestService(t, nil)
	if s.token() == "" {
		t.Fatal("no setup token without an admin")
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(string(RoleFrom(r.Context()))))
	})
	h := s.Middleware(ok)
	call := func(method, path string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"token":"`+s.token()+`"}`))
		r.Header.Set(CSRFHeader, "virtdock")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/api/nodes", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	c := signInCookie(t, s, User{ID: "gh:1", Login: "alice"}, adminRules{def: RolePending})
	if w := call("GET", "/api/nodes", c); w.Code != http.StatusForbidden {
		t.Fatalf("pending: %d", w.Code)
	}
	if w := call("GET", "/api/auth/me", c); w.Code != http.StatusOK {
		t.Fatalf("pending /me: %d", w.Code)
	}
	// An admin's change applies to the existing session.
	if _, err := s.users.setRole("gh:1", RoleViewer); err != nil {
		t.Fatal(err)
	}
	if w := call("GET", "/api/nodes", c); w.Code != http.StatusOK || w.Body.String() != "viewer" {
		t.Fatalf("approved: %d %s", w.Code, w.Body)
	}
	// Signing out everywhere invalidates the cookie.
	if err := s.users.revoke("gh:1"); err != nil {
		t.Fatal(err)
	}
	if w := call("GET", "/api/nodes", c); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked: %d", w.Code)
	}
}

func TestClaim(t *testing.T) {
	s := newTestService(t, func(c *config.Config) { c.Auth.SetupToken = "letmein" })
	c := signInCookie(t, s, User{ID: "gh:1", Login: "alice"}, adminRules{def: RolePending})
	mux := http.NewServeMux()
	s.Routes(mux)
	h := s.Middleware(mux)
	claim := func(tok string) int {
		r := httptest.NewRequest("POST", "/api/auth/claim", strings.NewReader(`{"token":"`+tok+`"}`))
		r.Header.Set(CSRFHeader, "virtdock")
		r.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := claim("wrong"); code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", code)
	}
	if code := claim("letmein"); code != http.StatusOK {
		t.Fatalf("right token: %d", code)
	}
	if u, _, _ := s.users.get("gh:1"); u.Role != RoleAdmin {
		t.Fatalf("role after claim: %s", u.Role)
	}
	if code := claim("letmein"); code != http.StatusConflict {
		t.Fatalf("second claim: %d", code)
	}
}

// Two virtdock instances sharing a database (replicas) accept each other's
// session cookies, and signing a user out on one applies on the other.
func TestSharedDatabase(t *testing.T) {
	st := storetest.New(t)
	newService := func() *Service {
		cfg := config.Default()
		cfg.DataDir = t.TempDir()
		cfg.Auth.Local.Mode = "disabled"
		s, err := New(cfg, st)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := newService(), newService()
	u := User{ID: "gh:7", Login: "erin", Provider: "gh"}
	c := signInCookie(t, a, u, adminRules{def: RoleViewer})
	req := func() *http.Request {
		r := httptest.NewRequest("GET", "/api/auth/me", nil)
		r.AddCookie(c)
		return r
	}
	if b.userFromRequest(req()) == nil {
		t.Fatal("the other instance refuses a valid cookie: different session keys?")
	}
	if err := a.users.revoke(u.ID); err != nil {
		t.Fatal(err)
	}
	if b.userFromRequest(req()) != nil {
		t.Fatal("signed out on one instance, still signed in on the other")
	}
}
