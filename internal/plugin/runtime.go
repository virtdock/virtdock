package plugin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/node"
)

// Headers between virtdock and a plugin's backend.
const (
	// SecretHeader carries the per-process secret on every request virtdock
	// sends to a plugin, so the plugin can refuse anything else that reaches
	// its port.
	SecretHeader = "X-Virtdock-Plugin-Secret" // #nosec G101 -- a header name, not a credential
	// UserHeader is the signed-in user on proxied requests: base64url JSON
	// of ProxyUser.
	UserHeader = "X-Virtdock-User"
	// TokenPrefix starts the API tokens plugins use to call virtdock.
	TokenPrefix = "vdp_"
)

// ProxyUser is who a proxied request is from.
type ProxyUser struct {
	ID    string `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

// DefaultCatalogURL is the list of official plugins, read at runtime so new
// plugins are offered without a new virtdock release.
const DefaultCatalogURL = "https://raw.githubusercontent.com/virtdock/virtdock/main/plugins/catalog.json"

// Official plugins as this version knows them: used when the list on
// GitHub can't be read.
var officialCatalog = []config.PluginCatalogEntry{
	{Source: "github.com/virtdock/maintenance", Name: "Updates & maintenance",
		Description: "See pending updates on every node, and update and reboot nodes one by one while their VMs move to other nodes."},
	{Source: "github.com/virtdock/alerts", Name: "Alerts",
		Description: "Get told when a node goes down, memory or disks fill up, a storage pool is lost, a VM crashes or a task fails: by ntfy, email, Slack, Discord, Telegram or webhook."},
}

// Status is a runtime plugin as the admin UI shows it.
type Status struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Description string    `json:"description,omitempty"`
	Homepage    string    `json:"homepage,omitempty"`
	Source      string    `json:"source"`
	Dev         bool      `json:"dev,omitempty"`
	Enabled     bool      `json:"enabled"`
	InstalledAt time.Time `json:"installedAt,omitzero"`
	// State: running, starting, crashed, stopped, disabled, ready (UI only)
	// or failed.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Busy is set while it is being installed, updated or removed.
	Busy            string   `json:"busy,omitempty"`
	Latest          *Release `json:"latest,omitempty"`
	UpdateAvailable bool     `json:"updateAvailable,omitempty"`
	LatestError     string   `json:"latestError,omitempty"`
	HasBackend      bool     `json:"hasBackend"`
	HasUI           bool     `json:"hasUI"`
}

// CatalogItem is a plugin offered for installation.
type CatalogItem struct {
	config.PluginCatalogEntry
	Official    bool     `json:"official"`
	Allowed     bool     `json:"allowed"`
	InstalledID string   `json:"installedId,omitempty"`
	Latest      *Release `json:"latest,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type installed struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	Source      string    `json:"source"`
	Enabled     bool      `json:"enabled"`
	InstalledAt time.Time `json:"installedAt"`
}

type instance struct {
	installed
	dev    bool
	dir    string // the unpacked package
	man    PackageManifest
	proc   *process
	token  string
	state  string
	detail string
	busy   string
}

type latestInfo struct {
	rel     *Release
	err     string
	checked time.Time
}

// Runtime installs, runs and updates plugins that admins add at runtime.
type Runtime struct {
	maint   maintenanceCache
	cfg     *config.Config
	nodes   *node.Manager
	version string
	dir     string
	gh      *github
	apiURL  string

	mu      sync.Mutex
	plugins map[string]*instance
	tokens  map[string]string // API token -> plugin id
	latest  map[string]latestInfo
	busySrc map[string]bool
	stopped bool
	remote  remoteCatalog
}

// remoteCatalog caches the list of official plugins read from CatalogURL.
type remoteCatalog struct {
	entries []config.PluginCatalogEntry // nil: never read
	checked time.Time
	err     string
}

func NewRuntime(cfg *config.Config, nodes *node.Manager, version string) *Runtime {
	return &Runtime{
		cfg: cfg, nodes: nodes, version: version,
		dir: filepath.Join(cfg.DataDir, "plugins"),
		gh: &github{api: "https://api.github.com", token: cfg.Plugins.GitHubToken,
			client: &http.Client{Timeout: 10 * time.Minute}},
		plugins: map[string]*instance{}, tokens: map[string]string{},
		latest: map[string]latestInfo{}, busySrc: map[string]bool{},
	}
}

// Enabled reports whether runtime plugins are switched on in the config.
func (r *Runtime) Enabled() bool { return r != nil && !r.cfg.Plugins.Disabled }

// Start loads the installed and dev plugins and starts them. apiURL is the
// loopback address plugins use to call virtdock's API.
func (r *Runtime) Start(apiURL string) error {
	r.apiURL = apiURL
	if err := os.MkdirAll(filepath.Join(r.dir, ".tmp"), 0o700); err != nil {
		return err
	}
	var list []installed
	if raw, err := os.ReadFile(r.statePath()); err == nil {
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("plugins: %s: %w", r.statePath(), err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.cfg.Plugins.Dev {
		m, err := readManifest(d)
		if err != nil {
			slog.Error("dev plugin not loaded", "dir", d, "err", err)
			continue
		}
		in := &instance{installed: installed{ID: m.ID, Version: m.Version, Source: "dev:" + d, Enabled: true}, dev: true, dir: d, man: m}
		r.plugins[m.ID] = in
		r.launch(in)
		slog.Info("dev plugin loaded", "plugin", m.ID, "version", m.Version, "dir", d)
	}
	for _, it := range list {
		if _, dup := r.plugins[it.ID]; dup {
			slog.Warn("installed plugin hidden by a dev plugin with the same id", "plugin", it.ID)
			continue
		}
		dir := r.packageDir(it.ID, it.Version)
		in := &instance{installed: it, dir: dir}
		m, err := readManifest(dir)
		if err != nil {
			in.state, in.detail = "failed", err.Error()
			r.plugins[it.ID] = in
			continue
		}
		in.man = m
		r.plugins[it.ID] = in
		r.launch(in)
	}
	go r.updateLoop()
	return nil
}

// Stop stops every plugin process.
func (r *Runtime) Stop() {
	r.mu.Lock()
	r.stopped = true
	var procs []*process
	for _, in := range r.plugins {
		if in.proc != nil {
			procs = append(procs, in.proc)
		}
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func() { defer wg.Done(); p.stop() }()
	}
	wg.Wait()
}

func (r *Runtime) statePath() string                { return filepath.Join(r.dir, "state.json") }
func (r *Runtime) packageDir(id, ver string) string { return filepath.Join(r.dir, id, ver) }
func (r *Runtime) dataDir(id string) string         { return filepath.Join(r.dir, id, "data") }

// saveLocked writes the installed (non-dev) plugins. Call with r.mu held.
func (r *Runtime) saveLocked() error {
	var list []installed
	for _, in := range r.plugins {
		if !in.dev {
			list = append(list, in.installed)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.statePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.statePath())
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// launch starts in's backend if it has one and is enabled. Call with r.mu
// held.
func (r *Runtime) launch(in *instance) {
	switch {
	case !in.Enabled:
		in.state, in.detail = "disabled", ""
		return
	case in.man.Backend == nil:
		in.state, in.detail = "ready", ""
		return
	}
	cmd := in.man.commandPath(in.dir)
	if _, err := os.Stat(cmd); err != nil {
		in.state, in.detail = "failed", fmt.Sprintf("backend %s not found in the package", in.man.Backend.Command)
		return
	}
	addr, err := freeAddr()
	if err != nil {
		in.state, in.detail = "failed", err.Error()
		return
	}
	if err := os.MkdirAll(r.dataDir(in.ID), 0o700); err != nil {
		in.state, in.detail = "failed", err.Error()
		return
	}
	if in.token != "" {
		delete(r.tokens, in.token)
	}
	in.token = TokenPrefix + randHex(24)
	r.tokens[in.token] = in.ID
	secret := randHex(24)
	env := append(baseEnv(),
		"VIRTDOCK_PLUGIN_ID="+in.ID,
		"VIRTDOCK_PLUGIN_VERSION="+in.man.Version,
		"VIRTDOCK_PLUGIN_ADDR="+addr,
		"VIRTDOCK_PLUGIN_SECRET="+secret,
		"VIRTDOCK_PLUGIN_DATA="+r.dataDir(in.ID),
		"VIRTDOCK_API_URL="+r.apiURL,
		"VIRTDOCK_API_TOKEN="+in.token,
		"VIRTDOCK_VERSION="+r.version,
	)
	id := in.ID
	p := &process{id: id, cmdPath: cmd, args: in.man.Backend.Args, dir: in.dir, env: env, addr: addr, secret: secret}
	p.onState = func(state, detail string) {
		r.mu.Lock()
		if cur := r.plugins[id]; cur != nil && cur.proc == p {
			cur.state, cur.detail = state, detail
		}
		r.mu.Unlock()
	}
	in.proc = p
	in.state, in.detail = "starting", ""
	p.start()
}

// halt stops in's process, without holding r.mu while waiting for it.
func (r *Runtime) halt(id string) {
	r.mu.Lock()
	in := r.plugins[id]
	var p *process
	if in != nil {
		p, in.proc = in.proc, nil
		if in.token != "" {
			delete(r.tokens, in.token)
			in.token = ""
		}
	}
	r.mu.Unlock()
	if p != nil {
		p.stop()
	}
}

// PluginForToken returns the plugin an API token belongs to.
func (r *Runtime) PluginForToken(token string) (id, name string, ok bool) {
	if r == nil {
		return "", "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok = r.tokens[token]
	if !ok {
		return "", "", false
	}
	return id, r.plugins[id].man.Name, true
}

// List returns every runtime plugin, sorted by name.
func (r *Runtime) List() []Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Status, 0, len(r.plugins))
	for _, in := range r.plugins {
		s := Status{
			ID: in.ID, Name: in.man.Name, Version: in.Version, Description: in.man.Description,
			Homepage: in.man.Homepage, Source: in.Source, Dev: in.dev, Enabled: in.Enabled,
			InstalledAt: in.InstalledAt, State: in.state, Detail: in.detail, Busy: in.busy,
			HasBackend: in.man.Backend != nil, HasUI: in.man.UI != nil,
		}
		if s.Name == "" {
			s.Name = in.ID
		}
		if li, ok := r.latest[in.Source]; ok && !in.dev {
			s.Latest, s.LatestError = li.rel, li.err
			s.UpdateAvailable = li.rel != nil && compareVersions(li.rel.Version, in.Version) > 0
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Manifests are the enabled runtime plugins with UI, for the frontend.
func (r *Runtime) Manifests() []Manifest {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Manifest
	for _, in := range r.plugins {
		if !in.Enabled || in.man.ID == "" || in.busy == "removing" {
			continue
		}
		m := Manifest{ID: in.ID, Name: in.man.Name, Version: in.man.Version, Description: in.man.Description,
			Runtime: true, State: in.state, UI: in.man.UI}
		if in.man.UI != nil {
			m.Assets = fmt.Sprintf("/api/plugin-assets/%s/%s/", in.ID, in.man.Version)
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Logs returns the last lines a plugin's backend printed.
func (r *Runtime) Logs(id string) ([]string, error) {
	r.mu.Lock()
	in := r.plugins[id]
	r.mu.Unlock()
	if in == nil {
		return nil, fmt.Errorf("no plugin %q", id)
	}
	if in.proc == nil {
		return []string{}, nil
	}
	return in.proc.lines(), nil
}

// Catalog lists plugins that can be installed, with their latest version.
func (r *Runtime) Catalog(ctx context.Context) []CatalogItem {
	var items []CatalogItem
	seen := map[string]bool{}
	add := func(e config.PluginCatalogEntry, official bool) {
		src, err := NormalizeSource(e.Source)
		if err != nil || seen[src] {
			return
		}
		seen[src] = true
		e.Source = src
		items = append(items, CatalogItem{PluginCatalogEntry: e, Official: official, Allowed: allowedSource(src, r.cfg.Plugins.AllowedSources)})
	}
	for _, e := range r.official(ctx) {
		add(e, strings.HasPrefix(strings.ToLower(e.Source), "github.com/virtdock/"))
	}
	for _, e := range r.cfg.Plugins.Catalog {
		add(e, false)
	}
	var wg sync.WaitGroup
	for i := range items {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, err := r.latestFor(ctx, items[i].Source, 10*time.Minute)
			items[i].Latest = rel
			if err != nil {
				items[i].Error = err.Error()
			}
		}()
	}
	wg.Wait()
	r.mu.Lock()
	for i := range items {
		for _, in := range r.plugins {
			if strings.EqualFold(in.Source, items[i].Source) {
				items[i].InstalledID = in.ID
			}
		}
	}
	r.mu.Unlock()
	return items
}

// latestFor returns the latest release of source, from the cache when it is
// younger than maxAge.
func (r *Runtime) latestFor(ctx context.Context, source string, maxAge time.Duration) (*Release, error) {
	r.mu.Lock()
	li, ok := r.latest[source]
	r.mu.Unlock()
	if ok && time.Since(li.checked) < maxAge {
		if li.err != "" {
			return li.rel, errors.New(li.err)
		}
		return li.rel, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	rel, err := r.gh.latest(ctx, source)
	li = latestInfo{checked: time.Now()}
	if err != nil {
		li.err = err.Error()
	} else {
		li.rel = &rel
	}
	r.mu.Lock()
	r.latest[source] = li
	r.mu.Unlock()
	return li.rel, err
}

// CheckUpdates looks up the latest release of every installed plugin.
func (r *Runtime) CheckUpdates(ctx context.Context) {
	r.mu.Lock()
	var sources []string
	for _, in := range r.plugins {
		if !in.dev {
			sources = append(sources, in.Source)
		}
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range sources {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = r.latestFor(ctx, s, 0) }()
	}
	wg.Wait()
}

func (r *Runtime) updateLoop() {
	time.Sleep(30 * time.Second)
	for {
		r.mu.Lock()
		stopped := r.stopped
		r.mu.Unlock()
		if stopped {
			return
		}
		r.CheckUpdates(context.Background())
		time.Sleep(12 * time.Hour)
	}
}

// fetch downloads and unpacks the latest release of source into a staging
// directory and returns its manifest. The caller moves or removes dir.
func (r *Runtime) fetch(ctx context.Context, source string, c *node.JobCtl) (PackageManifest, string, error) {
	rel, err := r.latestFor(ctx, source, 0)
	if err != nil {
		return PackageManifest{}, "", err
	}
	file, err := r.gh.download(ctx, *rel, filepath.Join(r.dir, ".tmp"), c.Progress)
	if err != nil {
		return PackageManifest{}, "", err
	}
	defer func() { _ = os.Remove(file) }()
	stage := filepath.Join(r.dir, ".tmp", "stage-"+randHex(6))
	f, err := os.Open(file) // #nosec G304 -- our own temporary file
	if err != nil {
		return PackageManifest{}, "", err
	}
	err = extract(f, stage)
	_ = f.Close()
	if err != nil {
		_ = os.RemoveAll(stage)
		return PackageManifest{}, "", fmt.Errorf("unpack: %w", err)
	}
	m, err := readManifest(stage)
	if err == nil && m.MinVirtdock != "" && versionRe.MatchString(r.version) && compareVersions(r.version, m.MinVirtdock) < 0 {
		err = fmt.Errorf("%s %s needs virtdock %s or newer (this is %s)", m.Name, m.Version, m.MinVirtdock, r.version)
	}
	if err != nil {
		_ = os.RemoveAll(stage)
		return PackageManifest{}, "", err
	}
	return m, stage, nil
}

// Install adds the plugin published at source, as a background job.
func (r *Runtime) Install(source string, user node.JobUser) (node.Job, error) {
	src, err := NormalizeSource(source)
	if err != nil {
		return node.Job{}, err
	}
	if !allowedSource(src, r.cfg.Plugins.AllowedSources) {
		return node.Job{}, fmt.Errorf("%s isn't an allowed plugin source; an admin can add it to plugins.allowedSources in the config", src)
	}
	r.mu.Lock()
	for _, in := range r.plugins {
		if strings.EqualFold(in.Source, src) {
			r.mu.Unlock()
			return node.Job{}, fmt.Errorf("%s is already installed as %q", src, in.ID)
		}
	}
	if r.busySrc[src] {
		r.mu.Unlock()
		return node.Job{}, errBusy
	}
	r.busySrc[src] = true
	r.mu.Unlock()

	return r.nodes.RunJob("plugin-install", "Install plugin "+strings.TrimPrefix(src, "github.com/"), user, "", func(ctx context.Context, c *node.JobCtl) error {
		defer func() { r.mu.Lock(); delete(r.busySrc, src); r.mu.Unlock() }()
		m, stage, err := r.fetch(ctx, src, c)
		if err != nil {
			return err
		}
		r.mu.Lock()
		if _, dup := r.plugins[m.ID]; dup {
			r.mu.Unlock()
			_ = os.RemoveAll(stage)
			return fmt.Errorf("a plugin with id %q is already installed", m.ID)
		}
		r.mu.Unlock()
		dst := r.packageDir(m.ID, m.Version)
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		_ = os.RemoveAll(dst)
		if err := os.Rename(stage, dst); err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
		r.mu.Lock()
		in := &instance{installed: installed{ID: m.ID, Version: m.Version, Source: src, Enabled: true, InstalledAt: time.Now()}, dir: dst, man: m}
		r.plugins[m.ID] = in
		err = r.saveLocked()
		r.launch(in)
		r.mu.Unlock()
		c.SetResult(m.ID)
		slog.Info("plugin installed", "plugin", m.ID, "version", m.Version, "source", src, "by", user.Name)
		return err
	}), nil
}

// claim marks ids busy with op, or fails if one is unknown, a dev plugin
// or already busy.
func (r *Runtime) claim(ids []string, op string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		in := r.plugins[id]
		switch {
		case in == nil:
			return fmt.Errorf("no plugin %q", id)
		case in.dev:
			return fmt.Errorf("%s is a dev plugin from the config; it can't be %s here", id, map[string]string{"updating": "updated", "removing": "removed"}[op])
		case in.busy != "":
			return fmt.Errorf("%s: %w", id, errBusy)
		}
	}
	for _, id := range ids {
		r.plugins[id].busy = op
	}
	return nil
}

func (r *Runtime) release(id string) {
	r.mu.Lock()
	if in := r.plugins[id]; in != nil {
		in.busy = ""
	}
	r.mu.Unlock()
}

// Update updates each plugin to its latest release, one job per plugin.
func (r *Runtime) Update(ids []string, user node.JobUser) ([]node.Job, error) {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return nil, errors.New("no plugins selected")
	}
	if err := r.claim(ids, "updating"); err != nil {
		return nil, err
	}
	var jobs []node.Job
	for _, id := range ids {
		r.mu.Lock()
		src, name := r.plugins[id].Source, r.plugins[id].man.Name
		r.mu.Unlock()
		jobs = append(jobs, r.nodes.RunJob("plugin-update", "Update plugin "+name, user, "", func(ctx context.Context, c *node.JobCtl) error {
			defer r.release(id)
			return r.update(ctx, id, src, c, user)
		}))
	}
	return jobs, nil
}

func (r *Runtime) update(ctx context.Context, id, src string, c *node.JobCtl, user node.JobUser) error {
	rel, err := r.latestFor(ctx, src, 0)
	if err != nil {
		return err
	}
	r.mu.Lock()
	cur := r.plugins[id].Version
	r.mu.Unlock()
	if compareVersions(rel.Version, cur) <= 0 {
		c.SetResult("already up to date (" + cur + ")")
		return nil
	}
	m, stage, err := r.fetch(ctx, src, c)
	if err != nil {
		return err
	}
	if m.ID != id {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("the new release is plugin %q, not %q", m.ID, id)
	}
	dst := r.packageDir(id, m.Version)
	_ = os.RemoveAll(dst)
	if err := os.Rename(stage, dst); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	r.halt(id)
	r.mu.Lock()
	in := r.plugins[id]
	oldDir := in.dir
	in.Version, in.dir, in.man = m.Version, dst, m
	err = r.saveLocked()
	r.launch(in)
	r.mu.Unlock()
	if oldDir != dst {
		_ = os.RemoveAll(oldDir)
	}
	c.SetResult(cur + " → " + m.Version)
	slog.Info("plugin updated", "plugin", id, "from", cur, "to", m.Version, "by", user.Name)
	return err
}

// Remove stops the plugins and deletes them with their data.
func (r *Runtime) Remove(ids []string, user node.JobUser) error {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return errors.New("no plugins selected")
	}
	if err := r.claim(ids, "removing"); err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		r.halt(id)
		r.mu.Lock()
		delete(r.plugins, id)
		err := r.saveLocked()
		r.mu.Unlock()
		if rerr := os.RemoveAll(filepath.Join(r.dir, id)); rerr != nil {
			err = errors.Join(err, rerr)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
		slog.Info("plugin removed", "plugin", id, "by", user.Name)
	}
	return errors.Join(errs...)
}

// SetEnabled starts or stops plugins and remembers the choice.
func (r *Runtime) SetEnabled(ids []string, on bool) error {
	r.mu.Lock()
	for _, id := range ids {
		in := r.plugins[id]
		if in == nil {
			r.mu.Unlock()
			return fmt.Errorf("no plugin %q", id)
		}
		if in.busy != "" {
			r.mu.Unlock()
			return fmt.Errorf("%s: %w", id, errBusy)
		}
	}
	r.mu.Unlock()
	for _, id := range ids {
		if !on {
			r.halt(id)
		}
		r.mu.Lock()
		in := r.plugins[id]
		in.Enabled = on
		if on && in.proc == nil {
			r.launch(in)
		} else if !on {
			in.state, in.detail = "disabled", ""
		}
		r.mu.Unlock()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveLocked()
}

// Restart restarts a plugin's backend.
func (r *Runtime) Restart(id string) error {
	r.mu.Lock()
	in := r.plugins[id]
	r.mu.Unlock()
	if in == nil {
		return fmt.Errorf("no plugin %q", id)
	}
	r.halt(id)
	r.mu.Lock()
	r.launch(in)
	r.mu.Unlock()
	return nil
}

// ServeProxy forwards a request for /api/plugins/<id>/<rest> to the
// plugin's backend, with the user in UserHeader. Cookies and credentials
// don't go along.
func (r *Runtime) ServeProxy(w http.ResponseWriter, req *http.Request, id string, user ProxyUser) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	in := r.plugins[id]
	var p *process
	state := ""
	if in != nil {
		p, state = in.proc, in.state
	}
	r.mu.Unlock()
	if in == nil {
		return false
	}
	if p == nil || (state != "running" && state != "starting") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("plugin %s isn't running (%s)", id, state)})
		return true
	}
	ub, _ := json.Marshal(user)
	target := &url.URL{Scheme: "http", Host: p.addr}
	prefix := "/api/plugins/" + id
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			if pr.Out.URL.Path == "" {
				pr.Out.URL.Path = "/"
			}
			pr.Out.URL.RawPath = ""
			pr.Out.Host = p.addr
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-virtdock-") {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Set(SecretHeader, p.secret)
			pr.Out.Header.Set(UserHeader, base64.RawURLEncoding.EncodeToString(ub))
		},
		FlushInterval: -1, // stream server-sent events
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "plugin " + id + ": " + err.Error()})
		},
	}
	rp.ServeHTTP(w, req)
	return true
}

// ServeAsset serves a file of a plugin's UI. Only files in the directory of
// the UI module are served, never the backend.
func (r *Runtime) ServeAsset(w http.ResponseWriter, req *http.Request, id, version, file string) {
	r.mu.Lock()
	in := r.plugins[id]
	var dir string
	var ui *UIManifest
	if in != nil && in.man.Version == version {
		dir, ui = in.dir, in.man.UI
	}
	r.mu.Unlock()
	if ui == nil || !relPath(file) {
		http.NotFound(w, req)
		return
	}
	root := path.Dir(ui.Module)
	if root != "." && !strings.HasPrefix(file, root+"/") {
		http.NotFound(w, req)
		return
	}
	if root == "." && file == ui.Module {
		// A module at the package root: serve only it and its styles.
	} else if root == "." && !slices.Contains(ui.Styles, file) {
		http.NotFound(w, req)
		return
	}
	full := filepath.Join(dir, filepath.FromSlash(file))
	if st, err := os.Stat(full); err != nil || st.IsDir() {
		http.NotFound(w, req)
		return
	}
	// The version is in the URL, so the file never changes; dev plugins are
	// rebuilt in place, though.
	if in.dev {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFile(w, req, full)
}
