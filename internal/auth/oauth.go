package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/virtdock/virtdock/internal/config"
)

type provider struct {
	cfg config.ProviderConfig

	mu       sync.Mutex
	oidc     *oidc.Provider // lazily discovered
	endpoint oauth2.Endpoint
	scopes   []string
}

func newProvider(pc config.ProviderConfig) (*provider, error) {
	p := &provider{cfg: pc, scopes: pc.Scopes}
	if pc.ClientID == "" {
		return nil, errors.New("clientID is required")
	}
	switch pc.Type {
	case "google":
		if p.cfg.Issuer == "" {
			p.cfg.Issuer = "https://accounts.google.com"
		}
		fallthrough
	case "oidc":
		if p.cfg.Issuer == "" {
			return nil, errors.New("issuer is required for oidc providers")
		}
		if len(p.scopes) == 0 {
			p.scopes = []string{oidc.ScopeOpenID, "profile", "email"}
			if len(pc.AllowedGroups) > 0 && pc.Type == "oidc" {
				p.scopes = append(p.scopes, "groups")
			}
		}
	case "github":
		p.endpoint = oauth2.Endpoint{ // #nosec G101 -- public OAuth endpoint URLs, not credentials
			AuthURL:  "https://github.com/login/oauth/authorize",
			TokenURL: "https://github.com/login/oauth/access_token",
		}
		if len(p.scopes) == 0 {
			p.scopes = []string{"read:user", "user:email"}
			if len(pc.AllowedGroups) > 0 {
				p.scopes = append(p.scopes, "read:org")
			}
		}
	case "facebook":
		p.endpoint = oauth2.Endpoint{ // #nosec G101 -- public OAuth endpoint URLs, not credentials
			AuthURL:  "https://www.facebook.com/v21.0/dialog/oauth",
			TokenURL: "https://graph.facebook.com/v21.0/oauth/access_token",
		}
		if len(p.scopes) == 0 {
			p.scopes = []string{"public_profile", "email"}
		}
	default:
		return nil, fmt.Errorf("unknown provider type %q", pc.Type)
	}
	return p, nil
}

// rules are the provider's admin rules.
func (p *provider) rules() adminRules {
	return adminRules{users: p.cfg.AdminUsers, groups: p.cfg.AdminGroups, def: Role(p.cfg.DefaultRole), oidc: p.isOIDC()}
}

func (p *provider) isOIDC() bool { return p.cfg.Type == "oidc" || p.cfg.Type == "google" }

func (p *provider) oauthConfig(ctx context.Context, redirect string) (*oauth2.Config, error) {
	ep := p.endpoint
	if p.isOIDC() {
		p.mu.Lock()
		if p.oidc == nil {
			op, err := oidc.NewProvider(ctx, p.cfg.Issuer)
			if err != nil {
				p.mu.Unlock()
				return nil, fmt.Errorf("oidc discovery: %w", err)
			}
			p.oidc = op
		}
		ep = p.oidc.Endpoint()
		p.mu.Unlock()
	}
	return &oauth2.Config{
		ClientID: p.cfg.ClientID, ClientSecret: p.cfg.ClientSecret,
		Endpoint: ep, Scopes: p.scopes, RedirectURL: redirect,
	}, nil
}

type oauthState struct {
	Provider string `json:"p"`
	State    string `json:"s"`
	Verifier string `json:"v"`
	Nonce    string `json:"n"`
	Redirect string `json:"r"`
	Exp      int64  `json:"e"`
}

func randString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Service) baseURL(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return strings.TrimSuffix(s.cfg.BaseURL, "/")
	}
	scheme := "http"
	if s.Secure(r) {
		scheme = "https"
	}
	host := r.Host
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" && s.cfg.TrustProxy {
		host = fh
	}
	return scheme + "://" + host
}

// safeRedirect only allows local absolute paths to prevent open redirects.
// Browsers drop tabs and newlines from URLs, so "/\t/evil.com" would become
// "//evil.com": control characters are rejected too.
func safeRedirect(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, `\`) ||
		strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "/"
	}
	if u, err := url.Parse(p); err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return p
}

func (s *Service) handleOAuthLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.providers[id]
	if !ok {
		http.Error(w, "unknown provider", http.StatusNotFound)
		return
	}
	cb := s.baseURL(r) + "/api/auth/oauth/" + url.PathEscape(id) + "/callback"
	oc, err := p.oauthConfig(r.Context(), cb)
	if err != nil {
		slog.Error("oauth config", "provider", id, "err", err)
		http.Redirect(w, r, "/login?error="+url.QueryEscape("provider unavailable"), http.StatusFound)
		return
	}
	st := oauthState{
		Provider: id, State: randString(), Verifier: oauth2.GenerateVerifier(), Nonce: randString(),
		Redirect: safeRedirect(r.URL.Query().Get("redirect")), Exp: time.Now().Add(10 * time.Minute).Unix(),
	}
	tok, err := s.sign(st)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.setCookie(w, r, stateCookie, tok, 10*time.Minute)
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(st.Verifier)}
	if p.isOIDC() {
		opts = append(opts, oidc.Nonce(st.Nonce))
	}
	http.Redirect(w, r, oc.AuthCodeURL(st.State, opts...), http.StatusFound) // #nosec G710 -- the configured provider's authorize URL
}

func (s *Service) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	fail := func(msg string, err error) {
		slog.Warn("oauth login failed", "msg", msg, "err", err)
		http.Redirect(w, r, "/login?error="+url.QueryEscape(msg), http.StatusFound)
	}
	id := r.PathValue("id")
	p, ok := s.providers[id]
	if !ok {
		fail("unknown provider", nil)
		return
	}
	c, err := r.Cookie(stateCookie)
	if err != nil {
		fail("login session expired, try again", err)
		return
	}
	s.clearCookie(w, r, stateCookie)
	var st oauthState
	if err := s.verify(c.Value, &st); err != nil || st.Provider != id || time.Now().Unix() > st.Exp {
		fail("invalid login state", err)
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		fail(e+": "+q.Get("error_description"), nil)
		return
	}
	if q.Get("state") != st.State {
		fail("state mismatch", nil)
		return
	}
	cb := s.baseURL(r) + "/api/auth/oauth/" + url.PathEscape(id) + "/callback"
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	oc, err := p.oauthConfig(ctx, cb)
	if err != nil {
		fail("provider unavailable", err)
		return
	}
	token, err := oc.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		fail("token exchange failed", err)
		return
	}
	u, err := p.identity(ctx, oc, token, st.Nonce)
	if err != nil {
		fail("could not read user identity", err)
		return
	}
	u.Provider = id
	if !p.allowed(u) {
		slog.Warn("oauth user not allowed", "provider", id, "login", u.Login, "email", u.Email)
		fail("user "+firstNonEmpty(u.Email, u.Login)+" is not allowed to sign in", nil)
		return
	}
	if _, err := s.signIn(w, r, *u, p.rules()); err != nil {
		fail("session error", err)
		return
	}
	http.Redirect(w, r, st.Redirect, http.StatusFound)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (p *provider) identity(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token, nonce string) (*User, error) {
	switch p.cfg.Type {
	case "github":
		return githubIdentity(ctx, oc.Client(ctx, tok), p.cfg.ID, len(p.cfg.AllowedGroups) > 0)
	case "facebook":
		return facebookIdentity(ctx, oc.Client(ctx, tok), p.cfg.ID)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("no id_token in response")
	}
	idt, err := p.oidc.Verifier(&oidc.Config{ClientID: p.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	if idt.Nonce != nonce {
		return nil, errors.New("nonce mismatch")
	}
	var claims map[string]any
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	str := func(k string) string { v, _ := claims[k].(string); return v }
	u := &User{
		ID: p.cfg.ID + ":" + idt.Subject, Email: str("email"), Name: str("name"),
		Login: firstNonEmpty(str("preferred_username"), str("email"), idt.Subject), Avatar: str("picture"),
	}
	// Only an explicit email_verified: true counts. Some IdPs omit the
	// claim for addresses they never checked (Entra ID guests, for one).
	u.EmailVerified, _ = claims["email_verified"].(bool)
	gc := p.cfg.GroupsClaim
	if gc == "" {
		gc = "groups"
	}
	if gs, ok := claims[gc].([]any); ok {
		for _, g := range gs {
			if s, ok := g.(string); ok {
				u.Groups = append(u.Groups, s)
			}
		}
	}
	if u.Name == "" {
		u.Name = u.Login
	}
	return u, nil
}

func getJSON(ctx context.Context, c *http.Client, url string, v any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func githubIdentity(ctx context.Context, c *http.Client, providerID string, orgs bool) (*User, error) {
	var gu struct {
		ID     int64  `json:"id"`
		Login  string `json:"login"`
		Name   string `json:"name"`
		Email  string `json:"email"`
		Avatar string `json:"avatar_url"`
	}
	if err := getJSON(ctx, c, "https://api.github.com/user", &gu); err != nil {
		return nil, err
	}
	u := &User{ID: fmt.Sprintf("%s:%d", providerID, gu.ID), Login: gu.Login, Name: firstNonEmpty(gu.Name, gu.Login), Avatar: gu.Avatar}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := getJSON(ctx, c, "https://api.github.com/user/emails", &emails); err == nil {
		for _, e := range emails {
			if e.Primary && e.Verified {
				u.Email, u.EmailVerified = e.Email, true
			}
		}
	}
	if orgs {
		var os []struct {
			Login string `json:"login"`
		}
		if err := getJSON(ctx, c, "https://api.github.com/user/orgs", &os); err == nil {
			for _, o := range os {
				u.Groups = append(u.Groups, o.Login)
			}
		}
	}
	return u, nil
}

func facebookIdentity(ctx context.Context, c *http.Client, providerID string) (*User, error) {
	var fu struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := getJSON(ctx, c, "https://graph.facebook.com/me?fields=id,name,email", &fu); err != nil {
		return nil, err
	}
	// Facebook only returns confirmed emails.
	return &User{ID: providerID + ":" + fu.ID, Login: firstNonEmpty(fu.Email, fu.ID), Name: fu.Name, Email: fu.Email, EmailVerified: fu.Email != ""}, nil
}

// allowed applies the provider's allow rules. Email based rules only match
// verified addresses; see matchesUser for allowedUsers.
func (p *provider) allowed(u *User) bool {
	c := p.cfg
	if c.AllowAll {
		return true
	}
	if matchesUser(c.AllowedUsers, u, p.isOIDC()) {
		return true
	}
	email := ""
	if u.EmailVerified {
		email = strings.ToLower(u.Email)
	}
	for _, d := range c.AllowedDomains {
		if email != "" && strings.HasSuffix(email, "@"+strings.ToLower(strings.TrimPrefix(d, "@"))) {
			return true
		}
	}
	for _, g := range c.AllowedGroups {
		if slices.Contains(u.Groups, g) {
			return true
		}
	}
	return false
}
