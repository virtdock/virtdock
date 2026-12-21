// Package config loads the virtdock configuration file.
//
// Environment variables in the file are expanded (${VAR}), which makes it easy
// to inject secrets (OAuth client secrets etc.) from Kubernetes secrets.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration that unmarshals from strings like "5s".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	d.Duration = v
	return nil
}

func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }

type Config struct {
	// Listen address, e.g. "127.0.0.1:8080" or ":8080".
	Listen string `yaml:"listen"`
	// DataDir holds files: the sqlite database (by default), virtdock's SSH
	// key, TOFU known_hosts, TLS certificates, plugins.
	DataDir string `yaml:"dataDir"`
	// Database is where state (users, nodes added in the UI, tasks,
	// notifications…) and the metric history are kept.
	Database DatabaseConfig `yaml:"database"`
	// Cluster lets several virtdock instances share the work (replicas
	// behind a load balancer). See docs/cluster.md.
	Cluster ClusterConfig `yaml:"cluster"`
	// DrainTimeout is how long running tasks (migrations, imports…) get
	// to finish when virtdock is stopped, before they are cancelled
	// (default 10m). A second stop signal cancels them at once.
	DrainTimeout Duration `yaml:"drainTimeout"`
	// BaseURL is the externally visible URL, used for OAuth callbacks.
	// If empty it is derived from the request (and X-Forwarded-* with
	// TrustProxy).
	BaseURL string `yaml:"baseURL"`
	// TrustProxy honours X-Forwarded-For, X-Forwarded-Proto and
	// X-Forwarded-Host. Only enable it behind a reverse proxy that sets
	// them; otherwise clients can claim any address or scheme.
	TrustProxy bool `yaml:"trustProxy"`
	// TLS makes virtdock serve HTTPS itself.
	TLS TLSConfig `yaml:"tls"`
	// PollInterval is how often node metrics are sampled.
	PollInterval Duration `yaml:"pollInterval"`
	// HistorySize is the number of metric samples kept per node.
	HistorySize int `yaml:"historySize"`

	// AutostartRetry: start VMs that failed to autostart at boot once
	// their storage is ready (see NodeConfig.AutostartRetry). Default on.
	AutostartRetry *bool `yaml:"autostartRetry"`

	Auth    AuthConfig    `yaml:"auth"`
	SSH     SSHConfig     `yaml:"ssh"`
	Nodes   []NodeConfig  `yaml:"nodes"`
	Plugins PluginsConfig `yaml:"plugins"`
}

// DatabaseConfig chooses the database.
//
// Default: sqlite in <dataDir>/virtdock.db, which needs nothing set up and
// suits virtdock running on a node. Use postgres for more than one
// virtdock instance (replicas behind a load balancer). State files of an
// older virtdock in the data directory are imported on first start.
type DatabaseConfig struct {
	// Driver: sqlite or postgres (mariadb and mongodb are planned). Empty:
	// guessed from the URL, sqlite when that is empty too.
	Driver string `yaml:"driver"`
	// URL: for sqlite a file path (default <dataDir>/virtdock.db); for
	// postgres a URL like postgres://virtdock:${PGPASSWORD}@db:5432/virtdock
	// or a libpq key=value string. ${VAR} is read from the environment.
	URL string `yaml:"url"`
	// History is the long-term metric history behind the graphs.
	History HistoryConfig `yaml:"history"`
}

// ClusterConfig is how virtdock instances find and talk to each other.
//
// Every instance takes requests and reads and writes the same database;
// the cluster decides which instance polls each node (each node is polled
// by one), and which one leads: the leader runs the plugins and the
// housekeeping. A single virtdock needs nothing set here.
type ClusterConfig struct {
	// Driver: local (one instance alone), postgres (through the
	// database, with LISTEN/NOTIFY) or valkey (also Redis). Empty: valkey
	// when url is a valkey:// or redis:// URL, postgres when the database
	// is postgres, otherwise local.
	Driver string `yaml:"driver"`
	// URL of the valkey server, e.g. valkey://:${VALKEY_PASSWORD}@valkey:6379/0.
	// For postgres the database URL is used when this is empty.
	URL string `yaml:"url"`
	// AdvertiseURL is where the other instances reach this one, e.g.
	// http://10.0.3.7:8080 (the Helm chart sets the pod's address). Empty:
	// this host's name and the listen port.
	AdvertiseURL string `yaml:"advertiseURL"`
	// TLSSkipVerify accepts any certificate when one instance forwards a
	// request to another over HTTPS (self-signed certificates).
	TLSSkipVerify bool `yaml:"tlsSkipVerify"`
}

// HistoryConfig sets how long metric averages are kept. Recent samples
// (historySize of them) are always kept in memory at full resolution.
type HistoryConfig struct {
	// Disabled keeps no metric history in the database.
	Disabled bool `yaml:"disabled"`
	// Minutes keeps one-minute averages this long (default 30 days).
	Minutes Duration `yaml:"minutes"`
	// Hours keeps one-hour averages this long (default 400 days).
	Hours Duration `yaml:"hours"`
}

// PluginsConfig controls plugins that admins install at runtime. A plugin
// runs as a separate process with virtdock's own access to the nodes, so
// only install plugins you trust.
type PluginsConfig struct {
	// Disabled turns off installing and running runtime plugins.
	Disabled bool `yaml:"disabled"`
	// AllowedSources are the GitHub repositories plugins may be installed
	// from, as "github.com/owner/repo"; "github.com/owner/*" allows all of
	// an owner's repositories. Default: github.com/virtdock/*.
	AllowedSources []string `yaml:"allowedSources"`
	// Catalog lists plugins offered in the UI's "Add plugin" dialog, in
	// addition to the official plugins.
	Catalog []PluginCatalogEntry `yaml:"catalog"`
	// CatalogURL is where the list of official plugins is read from (JSON,
	// see docs/plugins.md), so new plugins show up without a new virtdock.
	// Empty means virtdock's own list on GitHub; "none" uses only the list
	// built into this version.
	CatalogURL string `yaml:"catalogURL"`
	// Dev runs plugins from local directories (an unpacked package with
	// plugin.json), for plugin development. They can't be updated or removed
	// in the UI.
	Dev []string `yaml:"dev"`
	// GitHubToken is used for GitHub API requests (optional; raises the rate
	// limit and allows private repositories). ${VAR} is read from the
	// environment.
	GitHubToken string `yaml:"githubToken"`
}

type PluginCatalogEntry struct {
	Source      string `yaml:"source" json:"source"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
}

type SSHConfig struct {
	// UseSSHConfig resolves host aliases through ~/.ssh/config (HostName, User,
	// Port, IdentityFile, ProxyJump).
	UseSSHConfig *bool `yaml:"useSSHConfig"`
	// UseAgent uses the ssh-agent at $SSH_AUTH_SOCK.
	UseAgent *bool `yaml:"useAgent"`
	// IdentityFiles are tried in addition to the defaults (~/.ssh/id_*).
	IdentityFiles []string `yaml:"identityFiles"`
	// KnownHostsFiles used to verify host keys. Defaults to ~/.ssh/known_hosts
	// plus <dataDir>/known_hosts.
	KnownHostsFiles []string `yaml:"knownHostsFiles"`
	// AcceptNewHostKeys trusts unknown hosts on first use and records them in
	// <dataDir>/known_hosts (changed keys are still rejected).
	AcceptNewHostKeys bool `yaml:"acceptNewHostKeys"`
	// InsecureIgnoreHostKey disables host key verification. Testing only.
	InsecureIgnoreHostKey bool `yaml:"insecureIgnoreHostKey"`
}

type NodeConfig struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// URI of the node. Supported forms:
	//   local | unix:///var/run/libvirt/libvirt-sock
	//   ssh://user@host:22 | ssh://alias | qemu+ssh://user@host/system
	//   tcp://host:16509 | qemu+tcp://host/system
	//   mock://name   (demo node with fake data)
	URI string `yaml:"uri" json:"uri"`
	// Socket overrides the remote libvirt socket path (ssh/unix).
	Socket string `yaml:"socket,omitempty" json:"socket,omitempty"`
	// IdentityFile is an extra private key for this node.
	IdentityFile string `yaml:"identityFile,omitempty" json:"identityFile,omitempty"`
	// MigrationURI is how *other libvirt daemons* reach this node when
	// migrating a VM to it (peer-to-peer). Defaults to qemu+ssh://<host>/system.
	MigrationURI string            `yaml:"migrationURI,omitempty" json:"migrationURI,omitempty"`
	Labels       map[string]string `yaml:"labels,omitempty" json:"labels,omitempty"`
	// AutostartRetry: when a VM fails to autostart at boot (its storage on
	// the network wasn't mounted yet), virtdock starts it once the storage
	// is ready. Default on; false turns it off for this node.
	AutostartRetry *bool `yaml:"autostartRetry,omitempty" json:"autostartRetry,omitempty"`
}

// TLSConfig enables HTTPS. Either CertFile and KeyFile, or SelfSigned.
type TLSConfig struct {
	CertFile string `yaml:"certFile"`
	KeyFile  string `yaml:"keyFile"`
	// SelfSigned generates a certificate in <dataDir>/tls/ on first start
	// (valid for the host's names and addresses plus Hosts). Browsers warn
	// about it until you trust it.
	SelfSigned bool     `yaml:"selfSigned"`
	Hosts      []string `yaml:"hosts"`
}

// Enabled reports whether virtdock serves HTTPS.
func (t TLSConfig) Enabled() bool { return t.SelfSigned || t.CertFile != "" }

// RoleRules decide the role of a user when they sign in. Users matching
// AdminUsers or AdminGroups become admins (and lose it again when the rule
// is removed); everyone else starts with DefaultRole, which an admin can
// change in the UI.
type RoleRules struct {
	// Logins or verified email addresses.
	AdminUsers  []string `yaml:"adminUsers"`
	AdminGroups []string `yaml:"adminGroups"`
	// pending (default), viewer or operator.
	DefaultRole string `yaml:"defaultRole"`
}

type AuthConfig struct {
	Local LocalAuthConfig `yaml:"local"`
	// SessionSecret signs session cookies. Generated and stored in dataDir if empty.
	SessionSecret string `yaml:"sessionSecret"`
	// SetupToken lets the first user claim the admin role while there is no
	// admin. Generated at startup and written to the log when empty.
	SetupToken string   `yaml:"setupToken"`
	SessionTTL Duration `yaml:"sessionTTL"`
	// Providers are OAuth2 / OIDC login providers.
	Providers []ProviderConfig `yaml:"providers"`
}

type LocalAuthConfig struct {
	// Mode: "auto" (pam if compiled in, otherwise none), "pam", "none", "disabled".
	// "none" logs everybody in as the OS user running virtdock, like a desktop
	// app. It is refused on non-loopback listeners unless AllowInsecure is set.
	Mode          string `yaml:"mode"`
	AllowInsecure bool   `yaml:"allowInsecure"`
	// PAMService is the /etc/pam.d service used for password checks.
	PAMService string `yaml:"pamService"`
	// AllowedUsers / AllowedGroups limit who may sign in with PAM at all.
	// Empty means every account with a password may ask for access; they
	// still wait as pending until an admin approves them.
	AllowedUsers  []string `yaml:"allowedUsers"`
	AllowedGroups []string `yaml:"allowedGroups"`
	RoleRules     `yaml:",inline"`
}

type ProviderConfig struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Type: oidc | github | google | facebook. "oidc" covers Keycloak, Dex,
	// Authentik, Azure AD, etc.
	Type         string   `yaml:"type"`
	Issuer       string   `yaml:"issuer"`
	ClientID     string   `yaml:"clientID"`
	ClientSecret string   `yaml:"clientSecret"`
	Scopes       []string `yaml:"scopes"`
	// Authorization. At least one allow rule must be set, otherwise nobody can
	// log in with this provider (safe default).
	AllowedUsers   []string `yaml:"allowedUsers"`   // login names or emails
	AllowedDomains []string `yaml:"allowedDomains"` // email domains
	AllowedGroups  []string `yaml:"allowedGroups"`  // OIDC groups claim
	AllowAll       bool     `yaml:"allowAll"`       // anyone who can authenticate
	GroupsClaim    string   `yaml:"groupsClaim"`    // default "groups"
	RoleRules      `yaml:",inline"`
}

func boolPtr(b bool) *bool { return &b }

// Default returns a configuration with defaults applied.
func Default() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Listen:       "127.0.0.1:8080",
		DataDir:      filepath.Join(home, ".local", "share", "virtdock"),
		PollInterval: Duration{5 * time.Second},
		HistorySize:  720,
		Auth: AuthConfig{
			Local:      LocalAuthConfig{Mode: "auto"},
			SessionTTL: Duration{12 * time.Hour},
		},
		SSH:     SSHConfig{UseSSHConfig: boolPtr(true), UseAgent: boolPtr(true)},
		Plugins: PluginsConfig{AllowedSources: []string{"github.com/virtdock/*"}},
	}
}

// Load reads a YAML config file on top of the defaults. An empty path or a
// missing file yields the defaults.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path != "" {
		raw, err := os.ReadFile(path) // #nosec G304 -- the config file named on the command line
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return nil, err
		default:
			expanded := os.ExpandEnv(string(raw))
			if err := yaml.Unmarshal([]byte(expanded), cfg); err != nil {
				return nil, fmt.Errorf("parse %s: %w", path, err)
			}
		}
	}
	return cfg, cfg.normalize()
}

func (c *Config) normalize() error {
	if c.PollInterval.Duration < time.Second {
		c.PollInterval.Duration = time.Second
	}
	if c.HistorySize <= 0 {
		c.HistorySize = 720
	}
	if c.Database.History.Minutes.Duration <= 0 {
		c.Database.History.Minutes.Duration = 30 * 24 * time.Hour
	}
	if c.Database.History.Hours.Duration <= 0 {
		c.Database.History.Hours.Duration = 400 * 24 * time.Hour
	}
	if c.DrainTimeout.Duration <= 0 {
		c.DrainTimeout.Duration = 10 * time.Minute
	}
	switch c.Cluster.Driver {
	case "", "local", "postgres", "valkey":
	case "redis":
		c.Cluster.Driver = "valkey"
	default:
		return fmt.Errorf("cluster.driver must be local, postgres or valkey, not %q", c.Cluster.Driver)
	}
	if c.Cluster.Driver == "valkey" && c.Cluster.URL == "" {
		return errors.New("cluster.driver valkey needs cluster.url")
	}
	if c.SSH.UseSSHConfig == nil {
		c.SSH.UseSSHConfig = boolPtr(true)
	}
	if c.SSH.UseAgent == nil {
		c.SSH.UseAgent = boolPtr(true)
	}
	c.DataDir = ExpandHome(c.DataDir)
	if len(c.Plugins.AllowedSources) == 0 {
		c.Plugins.AllowedSources = []string{"github.com/virtdock/*"}
	}
	for i, d := range c.Plugins.Dev {
		c.Plugins.Dev[i] = ExpandHome(d)
	}
	if c.Auth.Local.Mode == "" {
		c.Auth.Local.Mode = "auto"
	}
	if c.Auth.Local.PAMService == "" {
		c.Auth.Local.PAMService = "virtdock"
	}
	if err := c.Auth.Local.check("auth.local"); err != nil {
		return err
	}
	if c.Auth.SessionTTL.Duration <= 0 {
		c.Auth.SessionTTL.Duration = 12 * time.Hour
	}
	seen := map[string]bool{}
	for i := range c.Nodes {
		n := &c.Nodes[i]
		if n.URI == "" {
			return fmt.Errorf("node %d: uri is required", i)
		}
		if n.Name == "" {
			n.Name = n.URI
		}
		if n.ID == "" {
			n.ID = Slug(n.Name)
		}
		if seen[n.ID] {
			return fmt.Errorf("duplicate node id %q", n.ID)
		}
		seen[n.ID] = true
	}
	providerIDs := map[string]bool{}
	for i := range c.Auth.Providers {
		p := &c.Auth.Providers[i]
		if p.Type == "" {
			p.Type = "oidc"
		}
		if p.ID == "" {
			p.ID = Slug(p.Type)
		}
		// The ID prefixes user IDs ("<id>:<subject>"), so it must not
		// collide with another provider or with local accounts.
		if p.ID != Slug(p.ID) || p.ID == "local" || providerIDs[p.ID] {
			return fmt.Errorf("provider id %q: use a unique id of lowercase letters, digits and dashes, other than \"local\"", p.ID)
		}
		providerIDs[p.ID] = true
		if p.Name == "" {
			p.Name = p.ID
		}
		if err := p.check("provider " + p.ID); err != nil {
			return err
		}
	}
	return nil
}

// ExpandHome replaces a leading ~ with the user's home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

// Slug converts a name into a URL safe identifier.
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func (r *RoleRules) check(where string) error {
	switch r.DefaultRole {
	case "":
		r.DefaultRole = "pending"
	case "pending", "viewer", "operator":
	default:
		return fmt.Errorf("%s: defaultRole must be pending, viewer or operator, not %q", where, r.DefaultRole)
	}
	return nil
}
