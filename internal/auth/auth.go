// Package auth implements sign-in for virtdock and who may do what.
//
// Users sign in with an OAuth2/OIDC provider or, in a PAM build, with an
// account on the virtdock host. Everyone who signs in is recorded in
// the database (collection users) with a role (pending, viewer, operator, admin). New
// users wait as pending until an admin approves them, unless the config makes
// them admins or gives them another default role. While there is no admin at
// all, a setup token from the server log lets the first user claim the role.
//
// Session cookies are HMAC-signed and carry only the user ID and a session
// epoch, so role changes apply on the next request and an admin can sign a
// user out everywhere.
//
// The trusted single-user mode (auth.local.mode: none) skips all of this:
// whoever reaches the server is the OS user running it, as admin. It is only
// allowed on loopback unless allowInsecure is set.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	db "github.com/virtdock/virtdock/internal/store"
)

const (
	sessionCookie = "virtdock_session"
	stateCookie   = "virtdock_oauth"
	// CSRFHeader must be present on state-changing API requests. Browsers
	// cannot add custom headers to cross-site form posts.
	CSRFHeader = "X-Requested-With"
)

// User is a signed-in user.
type User struct {
	ID       string   `json:"id"`
	Login    string   `json:"login"`
	Name     string   `json:"name"`
	Email    string   `json:"email,omitempty"`
	Avatar   string   `json:"avatar,omitempty"`
	Provider string   `json:"provider"`
	Groups   []string `json:"groups,omitempty"`
	Role     Role     `json:"role"`
	// ConfigAdmin is set when the role comes from adminUsers / adminGroups
	// in the config; the UI cannot change it.
	ConfigAdmin bool      `json:"configAdmin,omitempty"`
	Created     time.Time `json:"created,omitzero"`
	LastLogin   time.Time `json:"lastLogin,omitzero"`
	// EmailVerified is only used while signing in, not stored.
	EmailVerified bool `json:"-"`
}

type session struct {
	UID   string `json:"u"`
	Epoch int    `json:"e"`
	Exp   int64  `json:"x"`
}

type ctxKey struct{}

// UserFrom returns the signed-in user from a request context.
// WithUser returns ctx carrying u, as the auth middleware does (for tests
// and in-process callers).
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

func UserFrom(ctx context.Context) *User {
	u, _ := ctx.Value(ctxKey{}).(*User)
	return u
}

// RoleFrom returns the role of the signed-in user, pending if there is none.
func RoleFrom(ctx context.Context) Role {
	if u := UserFrom(ctx); u != nil {
		return u.Role
	}
	return RolePending
}

type Service struct {
	cfg        *config.Config
	bearerUser func(token string) *User
	secret     []byte
	localMode  string // none, pam, disabled
	local      adminRules
	providers  map[string]*provider
	order      []string
	osUser     *User
	users      *store

	// setupToken lets the first user become admin while there is none.
	tokenMu    sync.Mutex
	setupToken string
	// Failed password and setup-token attempts, per client and per name.
	limits        *limiter         // per client address
	accountLimits *limiter         // per account name
	peers         *cluster.Cluster // the other instances (cluster.go)
	hostOK        func(host string) bool
}

// New sets up authentication. st keeps the users and, unless the config
// sets one, the key that signs session cookies (so every virtdock sharing
// the database accepts the same cookies).
func New(cfg *config.Config, st db.Store) (*Service, error) {
	s := &Service{
		cfg:       cfg,
		providers: map[string]*provider{},
		limits:    newLimiter(5, 15*time.Minute),
		// Per account, more generous than per client: anyone can fail on
		// purpose to lock an account out, so this only stops guessing
		// spread over many addresses.
		accountLimits: newLimiter(30, 15*time.Minute),
		local: adminRules{
			users: cfg.Auth.Local.AdminUsers, groups: cfg.Auth.Local.AdminGroups,
			def: Role(cfg.Auth.Local.DefaultRole),
		},
	}
	var err error
	if s.secret, err = loadSecret(cfg, st); err != nil {
		return nil, err
	}
	switch m := cfg.Auth.Local.Mode; m {
	case "auto":
		if pamAvailable {
			s.localMode = "pam"
		} else {
			s.localMode = "none"
		}
	case "pam":
		if !pamAvailable {
			return nil, errors.New("auth.local.mode=pam but virtdock was built without PAM support (build with -tags pam)")
		}
		s.localMode = m
	case "none", "disabled":
		s.localMode = m
	default:
		return nil, fmt.Errorf("unknown auth.local.mode %q", m)
	}
	if s.localMode == "pam" {
		warnShadowUnreadable()
	}
	name, login := "Local user", "unknown"
	if u, err := user.Current(); err == nil {
		login, name = u.Username, u.Username
		if u.Name != "" {
			name = u.Name
		}
	}
	s.osUser = &User{ID: "local:" + login, Login: login, Name: name, Provider: "local", Role: RoleAdmin}

	for _, pc := range cfg.Auth.Providers {
		p, err := newProvider(pc)
		if err != nil {
			return nil, fmt.Errorf("auth provider %s: %w", pc.ID, err)
		}
		if !pc.AllowAll && len(pc.AllowedUsers)+len(pc.AllowedDomains)+len(pc.AllowedGroups) == 0 {
			slog.Warn("auth provider has no allow rules; nobody can sign in with it", "provider", pc.ID)
		}
		s.providers[pc.ID] = p
		s.order = append(s.order, pc.ID)
	}
	if s.localMode == "none" {
		s.hostOK = knownHost(cfg)
		return s, nil
	}
	s.users = openStore(st)
	if err := s.users.reconcile(s.rulesFor); err != nil {
		return nil, err
	}
	if !s.users.hasAdmin() {
		s.setupToken = cfg.Auth.SetupToken
		if s.setupToken == "" {
			if s.setupToken, err = loadSetupToken(st); err != nil {
				return nil, err
			}
		}
		s.logSetupToken()
	}
	return s, nil
}

// knownHost returns a check for the Host header. Without a login, anyone
// who reaches virtdock is admin; a web page whose DNS name is rebound to
// 127.0.0.1 would reach it from the user's browser as same-origin. Such
// a request carries the attacker's host name, so only IP addresses,
// localhost and the names virtdock knows itself by are accepted.
func knownHost(cfg *config.Config) func(string) bool {
	names := map[string]bool{"localhost": true}
	add := func(h string) {
		if h != "" {
			names[strings.ToLower(strings.TrimSuffix(h, "."))] = true
		}
	}
	if h, err := os.Hostname(); err == nil {
		add(h)
		if short, _, ok := strings.Cut(h, "."); ok {
			add(short)
		} else {
			add(h + ".local")
		}
	}
	if u, err := url.Parse(cfg.BaseURL); err == nil {
		add(u.Hostname())
	}
	for _, h := range cfg.TLS.Hosts {
		add(h)
	}
	return func(hostport string) bool {
		host := hostport
		if h, _, err := net.SplitHostPort(hostport); err == nil {
			host = h
		}
		host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
		return net.ParseIP(host) != nil || names[host] || strings.HasSuffix(host, ".localhost")
	}
}

// rulesFor returns the admin rules of a provider, or of local accounts.
func (s *Service) rulesFor(provider string) (adminRules, bool) {
	if provider == "local" {
		return s.local, true
	}
	p, ok := s.providers[provider]
	if !ok {
		return adminRules{}, false
	}
	return p.rules(), true
}

func (s *Service) logSetupToken() {
	if s.cfg.Auth.SetupToken != "" {
		slog.Warn("virtdock has no admin yet: sign in and enter the setup token from auth.setupToken to become admin")
		return
	}
	slog.Warn("virtdock has no admin yet: sign in and enter this setup token to become admin", "setupToken", s.setupToken)
}

func (s *Service) token() string {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.setupToken
}

// LocalMode returns the effective local auth mode.
func (s *Service) LocalMode() string { return s.localMode }

// loadSecret returns the session signing key: the config's, else the one
// in the database, which is created on first start. Several instances
// starting at once agree on one (the transaction).
// loadSetupToken returns the generated setup token, made by whichever
// instance came first: the one each instance logs must be the one they
// all accept.
func loadSetupToken(st db.Store) (string, error) {
	ctx, cancel := db.Ctx()
	defer cancel()
	type secret struct {
		Key string `json:"key"`
	}
	var tok string
	err := st.Tx(ctx, db.Secrets, func(tx db.Docs) error {
		sec, err := db.GetJSON[secret](ctx, tx, db.Secrets, db.SecretSetupToken)
		if err == nil && len(sec.Key) >= 16 {
			tok = sec.Key
			return nil
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
		b := make([]byte, 18)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		tok = base64.RawURLEncoding.EncodeToString(b)
		return db.PutJSON(ctx, tx, db.Secrets, db.SecretSetupToken, secret{Key: tok})
	})
	if err != nil {
		return "", fmt.Errorf("setup token: %w", err)
	}
	return tok, nil
}

func loadSecret(cfg *config.Config, st db.Store) ([]byte, error) {
	if cfg.Auth.SessionSecret != "" {
		return []byte(cfg.Auth.SessionSecret), nil
	}
	ctx, cancel := db.Ctx()
	defer cancel()
	type secret struct {
		Key string `json:"key"`
	}
	var key []byte
	err := st.Tx(ctx, db.Secrets, func(tx db.Docs) error {
		sec, err := db.GetJSON[secret](ctx, tx, db.Secrets, db.SecretSession)
		if err == nil {
			if key, err = hex.DecodeString(strings.TrimSpace(sec.Key)); err == nil && len(key) >= 32 {
				return nil
			}
			slog.Warn("the stored session key is invalid; making a new one (everyone must sign in again)")
		} else if !errors.Is(err, db.ErrNotFound) {
			return err
		}
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return err
		}
		return db.PutJSON(ctx, tx, db.Secrets, db.SecretSession, secret{Key: hex.EncodeToString(key)})
	})
	if err != nil {
		return nil, fmt.Errorf("session key: %w", err)
	}
	return key, nil
}

// warnShadowUnreadable explains up front why PAM sign-in with local
// accounts is going to fail: pam_unix reads /etc/shadow itself, which needs
// root or (on Debian and Ubuntu) the shadow group. LDAP/SSSD accounts work
// without it, so this is a warning, not an error.
func warnShadowUnreadable() {
	if os.Geteuid() == 0 {
		return
	}
	f, err := os.Open("/etc/shadow")
	if err == nil {
		_ = f.Close()
		return
	}
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	slog.Warn("PAM sign-in: this user cannot read /etc/shadow, so passwords of local accounts cannot be checked. "+
		"Add the user to the shadow group where there is one (Debian, Ubuntu), run virtdock as root "+
		"(root.conf.example next to the systemd unit), or sign in with OAuth/OIDC instead", "uid", os.Geteuid())
}

// --- signed cookie helpers ---

func (s *Service) sign(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (s *Service) verify(token string, v any) error {
	payload, sig, ok := strings.Cut(token, ".")
	if !ok {
		return errors.New("malformed token")
	}
	want, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	if !hmac.Equal(mac.Sum(nil), want) {
		return errors.New("bad signature")
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Secure reports whether the request reached virtdock over HTTPS: directly,
// or (with trustProxy) through a proxy that says so.
func (s *Service) Secure(r *http.Request) bool {
	return r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

// ClientIP is the address of the client: the TCP peer, or with trustProxy
// the last address the proxy appended to X-Forwarded-For.
func (s *Service) ClientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// setCookie sets an HttpOnly, SameSite=Lax cookie; a ttl of zero or less
// deletes it.
func (s *Service) setCookie(w http.ResponseWriter, r *http.Request, name, value string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if maxAge <= 0 {
		maxAge = -1
	}
	// Secure follows the request: virtdock also runs over plain HTTP on
	// loopback, where a Secure cookie would never be sent back.
	http.SetCookie(w, &http.Cookie{ // #nosec G124 -- Secure is set whenever the request came over HTTPS
		Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.Secure(r),
		SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
}

func (s *Service) clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	s.setCookie(w, r, name, "", 0)
}

// signIn records the user, works out their role and starts a session.
func (s *Service) signIn(w http.ResponseWriter, r *http.Request, u User, rules adminRules) (User, error) {
	if s.users == nil {
		return User{}, errors.New("sign-in is off in single-user mode (auth.local.mode: none)")
	}
	stored, epoch, err := s.users.signIn(u, matchesAdmin(rules, &u), rules.def)
	if err != nil {
		return User{}, err
	}
	ttl := s.cfg.Auth.SessionTTL.Duration
	tok, err := s.sign(session{UID: stored.ID, Epoch: epoch, Exp: time.Now().Add(ttl).Unix()})
	if err != nil {
		return User{}, err
	}
	s.setCookie(w, r, sessionCookie, tok, ttl)
	slog.Info("sign-in", "user", stored.ID, "role", stored.Role, "ip", s.ClientIP(r))
	if stored.Role == RolePending && s.token() != "" && !s.users.hasAdmin() {
		s.logSetupToken()
	}
	return stored, nil
}

// SetBearerUsers lets callers authenticate with "Authorization: Bearer
// <token>": fn returns the user a token belongs to, or nil. Plugins use this
// to call the API with their own token.
func (s *Service) SetBearerUsers(fn func(token string) *User) { s.bearerUser = fn }

func (s *Service) userFromRequest(r *http.Request) *User {
	if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		// A token that doesn't match is refused outright, rather than
		// falling back to a cookie or the no-sign-in user.
		if s.bearerUser == nil {
			return nil
		}
		return s.bearerUser(strings.TrimSpace(tok))
	}
	if s.localMode == "none" {
		return s.osUser
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	var sess session
	if s.verify(c.Value, &sess) != nil || time.Now().Unix() > sess.Exp || sess.UID == "" {
		return nil
	}
	u, epoch, ok := s.users.get(sess.UID)
	if !ok || epoch != sess.Epoch {
		return nil
	}
	return &u
}

// public API paths that do not require a session.
func isPublic(path string) bool {
	return path == "/api/healthz" || path == "/api/readyz" || path == "/api/auth/config" ||
		path == "/api/auth/login" || path == "/api/auth/logout" ||
		strings.HasPrefix(path, "/api/auth/oauth/") ||
		// A machine being set up as a node (its own one-time code is checked
		// by the api package).
		path == "/api/node-setup/script" || path == "/api/node-setup/key" ||
		path == "/api/node-setup/enroll" || strings.HasPrefix(path, "/api/node-setup/bin/")
}

// Paths a pending user may use: their own account, signing out, claiming
// admin with the setup token.
func pendingAllowed(path string) bool {
	return isPublic(path) || path == "/api/auth/me" || path == "/api/auth/claim"
}

// Middleware enforces sign-in, the pending state and CSRF protection on
// /api/. What each role may do is decided per route by the api package.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// Health checks answer whatever name a load balancer uses (they
		// tell nothing about the nodes, so rebinding gains nothing).
		probe := r.URL.Path == "/api/healthz" || r.URL.Path == "/api/readyz"
		if s.hostOK != nil && !probe && !s.hostOK(r.Host) {
			writeErr(w, http.StatusMisdirectedRequest, "unknown host name "+r.Host+"; add it to baseURL or tls.hosts in the config")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get(CSRFHeader) == "" {
				writeErr(w, http.StatusForbidden, "missing "+CSRFHeader+" header")
				return
			}
		}
		u := s.userFromRequest(r)
		if u == nil && !isPublic(r.URL.Path) {
			writeErr(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if u != nil && u.Role == RolePending && !pendingAllowed(r.URL.Path) {
			writeErr(w, http.StatusForbidden, "your account is waiting for an admin to approve it")
			return
		}
		if u != nil {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// requireAdmin answers 403 unless the signed-in user is an admin.
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !RoleFrom(r.Context()).AtLeast(RoleAdmin) {
		writeErr(w, http.StatusForbidden, "only admins may do this")
		return false
	}
	return true
}

// Routes registers the auth and user management endpoints.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/config", s.handleConfig)
	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, UserFrom(r.Context()))
	})
	mux.HandleFunc("POST /api/auth/login", s.handleLocalLogin)
	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		// Signing out ends every session of the user, so a copied cookie
		// stops working too.
		if u := s.userFromRequest(r); u != nil && s.users != nil {
			if err := s.users.revoke(u.ID); err != nil && !errors.Is(err, errNoUser) {
				slog.Warn("sign-out", "user", u.ID, "err", err)
			}
		}
		s.clearCookie(w, r, sessionCookie)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/auth/claim", s.handleClaim)
	mux.HandleFunc("GET /api/auth/oauth/{id}/login", s.handleOAuthLogin)
	mux.HandleFunc("GET /api/auth/oauth/{id}/callback", s.handleOAuthCallback)

	mux.HandleFunc("GET /api/auth/providers", s.handleProviders)
	mux.HandleFunc("GET /api/users", s.handleUsers)
	mux.HandleFunc("PATCH /api/users/{uid}", s.handleUserRole)
	mux.HandleFunc("POST /api/users/{uid}/signout", s.handleUserSignout)
	mux.HandleFunc("DELETE /api/users/{uid}", s.handleUserDelete)
}

type providerInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	ps := []providerInfo{}
	for _, id := range s.order {
		p := s.providers[id]
		ps = append(ps, providerInfo{ID: id, Name: p.cfg.Name, Type: p.cfg.Type})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"local":     s.localMode,
		"providers": ps,
		// No admin yet: a signed-in user can claim it with the setup token.
		"setup": s.users != nil && !s.users.hasAdmin(),
	})
}

// handleLocalLogin checks a host account's password through PAM.
func (s *Service) handleLocalLogin(w http.ResponseWriter, r *http.Request) {
	if s.localMode != "pam" {
		writeErr(w, http.StatusBadRequest, "local password login is not enabled")
		return
	}
	var req struct{ Username, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Username == "" {
		writeErr(w, http.StatusBadRequest, "username and password required")
		return
	}
	ip := s.ClientIP(r)
	// A proxy on this host that virtdock does not trust makes every client
	// look like 127.0.0.1: the HTTPS check and the per-client limits below
	// would not see the real client.
	if !s.cfg.TrustProxy && (r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "") {
		writeErr(w, http.StatusForbidden, "virtdock is behind a proxy: set trustProxy: true in the config (and let only the proxy reach virtdock)")
		return
	}
	// A password must not cross the network in clear text.
	if pip := net.ParseIP(ip); !s.Secure(r) && (pip == nil || !pip.IsLoopback()) {
		writeErr(w, http.StatusForbidden, "password sign-in needs HTTPS: set tls in the config, or use a TLS proxy with trustProxy")
		return
	}
	ipKey, userKey := "ip:"+ip, "user:"+strings.ToLower(req.Username)
	blocked, wait := s.limits.blocked(ipKey)
	if b, w2 := s.accountLimits.blocked(userKey); b {
		blocked, wait = true, max(wait, w2)
	}
	if blocked {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "too many failed sign-ins; try again later")
		return
	}
	fail := func(reason string, err error) {
		s.failed(failedAttempt{Client: []string{ipKey}, Account: []string{userKey}})
		slog.Warn("local sign-in failed", "user", req.Username, "ip", ip, "reason", reason, "err", err)
		writeErr(w, http.StatusUnauthorized, "invalid username or password")
	}
	// The password is checked first, for every account, so the answer and
	// its timing do not tell which accounts are allowed.
	if err := pamAuthenticate(s.cfg.Auth.Local.PAMService, req.Username, req.Password); err != nil {
		fail("pam", err)
		return
	}
	u := User{ID: "local:" + req.Username, Login: req.Username, Name: req.Username, Provider: "local"}
	if pu, err := user.Lookup(req.Username); err == nil {
		if pu.Name != "" {
			u.Name = pu.Name
		}
		u.Groups = osGroups(pu)
	}
	if !s.localAllowed(&u) {
		fail("not in auth.local.allowedUsers / allowedGroups", nil)
		return
	}
	stored, err := s.signIn(w, r, u, s.local)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

func osGroups(pu *user.User) []string {
	ids, err := pu.GroupIds()
	if err != nil {
		return nil
	}
	var names []string
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil {
			names = append(names, g.Name)
		}
	}
	return names
}

func (s *Service) localAllowed(u *User) bool {
	lc := s.cfg.Auth.Local
	if len(lc.AllowedUsers) == 0 && len(lc.AllowedGroups) == 0 {
		return true
	}
	if slices.Contains(lc.AllowedUsers, u.Login) {
		return true
	}
	for _, g := range lc.AllowedGroups {
		if slices.Contains(u.Groups, g) {
			return true
		}
	}
	return matchesAdmin(s.local, u)
}

// handleClaim makes the signed-in user admin if they present the setup
// token while virtdock has no admin.
func (s *Service) handleClaim(w http.ResponseWriter, r *http.Request) {
	u := UserFrom(r.Context())
	if u == nil || s.users == nil {
		writeErr(w, http.StatusBadRequest, "not available")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "token required")
		return
	}
	keys := []string{"ip:" + s.ClientIP(r), "claim:" + u.ID}
	if blocked, wait := s.limits.blocked(keys...); blocked {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		writeErr(w, http.StatusTooManyRequests, "too many wrong tokens; try again later")
		return
	}
	tok := s.token()
	if tok == "" || s.users.hasAdmin() {
		writeErr(w, http.StatusConflict, "virtdock already has an admin; ask them to approve you")
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(tok)) != 1 {
		s.failed(failedAttempt{Client: keys})
		slog.Warn("wrong setup token", "user", u.ID, "ip", s.ClientIP(r))
		writeErr(w, http.StatusForbidden, "wrong setup token")
		return
	}
	stored, err := s.users.claimAdmin(u.ID)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.tokenMu.Lock()
	s.setupToken = ""
	s.tokenMu.Unlock()
	if s.users != nil && s.users.db != nil {
		// Used up: the next time there is no admin gets a new one.
		ctx, cancel := db.Ctx()
		_ = s.users.db.Delete(ctx, db.Secrets, db.SecretSetupToken)
		cancel()
	}
	slog.Warn("admin role claimed with the setup token", "user", u.ID, "ip", s.ClientIP(r))
	writeJSON(w, http.StatusOK, stored)
}

// --- user management (admins) ---

func (s *Service) handleUsers(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if s.users == nil {
		writeJSON(w, http.StatusOK, []User{*s.osUser})
		return
	}
	writeJSON(w, http.StatusOK, s.users.list())
}

func (s *Service) userChangeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoUser):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrLastAdmin), errors.Is(err, ErrManagedRole):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Service) handleUserRole(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) || !s.haveStore(w) {
		return
	}
	var req struct {
		Role Role `json:"role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "role required")
		return
	}
	u, err := s.users.setRole(r.PathValue("uid"), req.Role)
	if err != nil {
		s.userChangeErr(w, err)
		return
	}
	slog.Info("role changed", "user", u.ID, "role", u.Role, "by", UserFrom(r.Context()).ID)
	writeJSON(w, http.StatusOK, u)
}

func (s *Service) handleUserSignout(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) || !s.haveStore(w) {
		return
	}
	if err := s.users.revoke(r.PathValue("uid")); err != nil {
		s.userChangeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) || !s.haveStore(w) {
		return
	}
	uid := r.PathValue("uid")
	if uid == UserFrom(r.Context()).ID {
		writeErr(w, http.StatusConflict, "you cannot remove yourself")
		return
	}
	if err := s.users.remove(uid); err != nil {
		s.userChangeErr(w, err)
		return
	}
	slog.Info("user removed", "user", uid, "by", UserFrom(r.Context()).ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) haveStore(w http.ResponseWriter) bool {
	if s.users == nil {
		writeErr(w, http.StatusBadRequest, "there are no user accounts in single-user mode (auth.local.mode: none)")
		return false
	}
	return true
}

// providerDetail is what admins see about a provider: enough to register
// virtdock with it and to understand who gets in.
type providerDetail struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Issuer         string   `json:"issuer,omitempty"`
	CallbackURL    string   `json:"callbackURL"`
	AllowAll       bool     `json:"allowAll,omitempty"`
	AllowedUsers   []string `json:"allowedUsers,omitempty"`
	AllowedDomains []string `json:"allowedDomains,omitempty"`
	AllowedGroups  []string `json:"allowedGroups,omitempty"`
	AdminUsers     []string `json:"adminUsers,omitempty"`
	AdminGroups    []string `json:"adminGroups,omitempty"`
	DefaultRole    string   `json:"defaultRole"`
}

func (s *Service) handleProviders(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	base := s.baseURL(r)
	out := []providerDetail{}
	for _, id := range s.order {
		c := s.providers[id].cfg
		out = append(out, providerDetail{
			ID: id, Name: c.Name, Type: c.Type, Issuer: c.Issuer,
			CallbackURL: base + "/api/auth/oauth/" + id + "/callback",
			AllowAll:    c.AllowAll, AllowedUsers: c.AllowedUsers, AllowedDomains: c.AllowedDomains,
			AllowedGroups: c.AllowedGroups, AdminUsers: c.AdminUsers, AdminGroups: c.AdminGroups,
			DefaultRole: c.DefaultRole,
		})
	}
	lc := s.cfg.Auth.Local
	writeJSON(w, http.StatusOK, map[string]any{
		"baseURL":         base,
		"baseURLFromConf": s.cfg.BaseURL != "",
		"providers":       out,
		"local": map[string]any{
			"mode": s.localMode, "allowedUsers": lc.AllowedUsers, "allowedGroups": lc.AllowedGroups,
			"adminUsers": lc.AdminUsers, "adminGroups": lc.AdminGroups, "defaultRole": lc.DefaultRole,
		},
	})
}
