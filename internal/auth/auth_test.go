package auth

import (
	"testing"

	"github.com/virtdock/virtdock/internal/config"
)

func TestSafeRedirect(t *testing.T) {
	for in, want := range map[string]string{
		"/nodes/a?tab=vms":    "/nodes/a?tab=vms",
		"//evil.com":          "/",
		"https://evil.com":    "/",
		`/\evil.com`:          "/",
		"":                    "/",
		"javascript:alert(1)": "/",
		"/\t/evil.com":        "/", // browsers drop the tab: //evil.com
		"/\n/evil.com":        "/",
	} {
		if got := safeRedirect(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestAllowed(t *testing.T) {
	p := &provider{cfg: config.ProviderConfig{
		AllowedUsers:   []string{"Alice"},
		AllowedDomains: []string{"example.com"},
		AllowedGroups:  []string{"admins"},
	}}
	cases := []struct {
		u    User
		want bool
	}{
		{User{Login: "alice"}, true},
		{User{Login: "x", Email: "a@example.com", EmailVerified: true}, true},
		{User{Login: "x", Email: "a@example.com", EmailVerified: false}, false}, // unverified email ignored
		{User{Login: "x", Email: "a@notexample.com", EmailVerified: true}, false},
		{User{Login: "x", Groups: []string{"admins"}}, true},
		{User{Login: "x"}, false},
	}
	for _, c := range cases {
		if got := p.allowed(&c.u); got != c.want {
			t.Errorf("%+v: got %v", c.u, got)
		}
	}
	if (&provider{}).allowed(&User{Login: "anyone"}) {
		t.Error("provider without rules must deny")
	}
}

func TestSignVerify(t *testing.T) {
	s := &Service{secret: []byte("0123456789abcdef0123456789abcdef")}
	tok, err := s.sign(session{UID: "a", Exp: 1})
	if err != nil {
		t.Fatal(err)
	}
	var out session
	if err := s.verify(tok, &out); err != nil || out.UID != "a" {
		t.Fatalf("verify: %v %+v", err, out)
	}
	if err := s.verify(tok[:len(tok)-2]+"xx", &out); err == nil {
		t.Error("tampered token accepted")
	}
}

func TestOIDCMatching(t *testing.T) {
	// OIDC: preferred_username never matches, the subject and verified
	// emails do.
	p := &provider{cfg: config.ProviderConfig{Type: "oidc", AllowedUsers: []string{"alice", "abc-123", "a@example.com"}}}
	for _, c := range []struct {
		u    User
		want bool
	}{
		{User{ID: "kc:zzz", Login: "alice"}, false},
		{User{ID: "kc:abc-123", Login: "x"}, true},
		{User{ID: "kc:zzz", Email: "a@example.com", EmailVerified: true}, true},
		{User{ID: "kc:zzz", Email: "a@example.com"}, false},
	} {
		if got := p.allowed(&c.u); got != c.want {
			t.Errorf("%+v: got %v", c.u, got)
		}
	}
}

func TestKnownHost(t *testing.T) {
	cfg := config.Default()
	cfg.BaseURL = "https://virtdock.example.com"
	ok := knownHost(cfg)
	for host, want := range map[string]bool{
		"127.0.0.1:8080":            true,
		"[::1]:8080":                true,
		"localhost:8080":            true,
		"app.localhost":             true,
		"192.168.1.5":               true,
		"virtdock.example.com":      true,
		"VIRTDOCK.example.com.:443": true,
		"evil.com:8080":             false,
		"127.0.0.1.evil.com":        false,
		"localhost.evil.com:8080":   false,
	} {
		if got := ok(host); got != want {
			t.Errorf("%s: got %v", host, got)
		}
	}
}
