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

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/store"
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

// installed is a plugin as stored in the database (collection plugins).
type installed struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	Source      string    `json:"source"`
	Enabled     bool      `json:"enabled"`
	InstalledAt time.Time `json:"installedAt"`
	// Manifest is the package's, so instances that don't have the
	// package (all but the leader) can tell the UI about the plugin.
	Manifest *PackageManifest `json:"manifest,omitempty"`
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
//
// With several virtdock instances, only the leader runs the plugins'
// backends and has their packages; the API forwards everything about
// plugins to it (api.leaderOnly). The others know the installed plugins
// from the database and their state from the leader (topicStatus), so
// they can tell the browser which plugins there are.
type Runtime struct {
	maint   maintenanceCache
	cfg     *config.Config
	nodes   *node.Manager
	db      store.Store
	cl      *cluster.Cluster
	version string
	dir     string
	gh      *github
	apiURL  string
	ready   chan struct{} // closed by Start

	mu       sync.Mutex
	plugins  map[string]*instance
	tokens   map[string]string // API token -> plugin id
	latest   map[string]latestInfo
	busySrc  map[string]bool
	stopped  bool
	leading  bool // this instance runs the backends
	statuses map[string]pluginState
	remote   remoteCatalog
}

// Cluster topics of the plugin runtime.
const (
	topicChanged     = "plugins.changed"     // the installed plugins changed: reload them
	topicStatus      = "plugins.status"      // []pluginState, from the leader
	topicMaintenance = "plugins.maintenance" // map[node]bool, from the leader
)

// pluginState is the state of a plugin's backend on the leader.
type pluginState struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// remoteCatalog caches the list of official plugins read from CatalogURL.
type remoteCatalog struct {
	entries []config.PluginCatalogEntry // nil: never read
	checked time.Time
	err     string
}

// NewRuntime creates the runtime. The installed plugins are kept in st,
// and the backends run on the leader of nodes' cluster.
func NewRuntime(cfg *config.Config, nodes *node.Manager, st store.Store, version string) *Runtime {
	var cl *cluster.Cluster
	if nodes != nil {
		cl = nodes.Cluster()
	} else { // catalog tests: never started, so nothing is sent
		cl = cluster.New(cluster.NewMemory(), cluster.Member{}, 0)
	}
	r := &Runtime{
		cfg: cfg, nodes: nodes, db: st, cl: cl, version: version,
		dir: filepath.Join(cfg.DataDir, "plugins"),
		gh: &github{api: "https://api.github.com", token: cfg.Plugins.GitHubToken,
			client: &http.Client{Timeout: 10 * time.Minute}},
		ready:   make(chan struct{}),
		plugins: map[string]*instance{}, tokens: map[string]string{},
		latest: map[string]latestInfo{}, busySrc: map[string]bool{},
		statuses: map[string]pluginState{},
	}
	r.cl.Handle(topicChanged, func(cluster.Message) { go r.reload() })
	r.cl.Handle(cluster.TopicResync, func(cluster.Message) { go r.reload() })
	r.cl.Handle(topicStatus, func(m cluster.Message) {
		var states []pluginState
		if json.Unmarshal(m.Data, &states) != nil {
			return
		}
		r.mu.Lock()
		r.statuses = map[string]pluginState{}
		for _, st := range states {
			r.statuses[st.ID] = st
		}
		r.mu.Unlock()
		r.nodes.Bus().PublishLocal("plugins", nil)
	})
	r.cl.Handle(topicMaintenance, func(m cluster.Message) {
		var busy map[string]bool
		if json.Unmarshal(m.Data, &busy) == nil {
			r.maint.set(busy)
		}
	})
	r.cl.OnLeader(r.lead)
	return r
}

// Enabled reports whether runtime plugins are switched on in the config.
func (r *Runtime) Enabled() bool { return r != nil && !r.cfg.Plugins.Disabled }

// Start loads the installed and dev plugins. Their backends start when
// this instance leads (lead), at once for a single virtdock. apiURL is the
// loopback address plugins use to call virtdock's API.
func (r *Runtime) Start(apiURL string) error {
	r.apiURL = apiURL
	if err := os.MkdirAll(filepath.Join(r.dir, ".tmp"), 0o700); err != nil {
		return err
	}
	if err := r.importState(); err != nil {
		return err
	}
	if err := r.load(); err != nil {
		return err
	}
	close(r.ready)
	return nil
}

// load reads the installed plugins from the database, with the dev
// plugins from the config.
func (r *Runtime) load() error {
	list, err := r.readInstalled()
	if err != nil {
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
		r.plugins[m.ID] = &instance{installed: installed{ID: m.ID, Version: m.Version, Source: "dev:" + d, Enabled: true}, dev: true, dir: d, man: m, state: "stopped"}
		slog.Info("dev plugin loaded", "plugin", m.ID, "version", m.Version, "dir", d)
	}
	for _, it := range list {
		if cur, dup := r.plugins[it.ID]; dup && cur.dev {
			slog.Warn("installed plugin hidden by a dev plugin with the same id", "plugin", it.ID)
			continue
		}
		r.plugins[it.ID] = r.instanceFor(it)
	}
	return nil
}

// instanceFor makes the runtime's view of a stored plugin. Its package
// may not be here (yet); lead fetches it.
func (r *Runtime) instanceFor(it installed) *instance {
	in := &instance{installed: it, dir: r.packageDir(it.ID, it.Version), state: "stopped"}
	if it.Manifest != nil {
		in.man = *it.Manifest
	} else if m, err := readManifest(in.dir); err == nil {
		in.man = m
	}
	if in.man.ID == "" {
		in.man.ID, in.man.Name, in.man.Version = it.ID, it.ID, it.Version
	}
	return in
}

// reload takes the installed plugins from the database after another
// instance changed them. Running backends (on the leader) are kept.
func (r *Runtime) reload() {
	<-r.ready
	list, err := r.readInstalled()
	if err != nil {
		slog.Warn("reloading the plugins failed", "err", err)
		return
	}
	r.mu.Lock()
	seen := map[string]bool{}
	for _, it := range list {
		seen[it.ID] = true
		cur, ok := r.plugins[it.ID]
		switch {
		case ok && cur.dev:
		case ok && cur.proc != nil:
			cur.installed = it
		default:
			r.plugins[it.ID] = r.instanceFor(it)
		}
	}
	for id, in := range r.plugins {
		if !in.dev && !seen[id] && in.proc == nil {
			delete(r.plugins, id)
		}
	}
	r.mu.Unlock()
	r.nodes.Bus().PublishLocal("plugins", nil)
}

// lead runs the backends while this instance is the leader: it fetches
// packages it doesn't have, starts the enabled backends, checks for
// updates and asks the maintenance plugin which nodes it works on.
func (r *Runtime) lead(ctx context.Context) {
	select {
	case <-r.ready:
	case <-ctx.Done():
		return
	}
	r.mu.Lock()
	r.leading = true
	var missing []*instance
	for _, in := range r.plugins {
		if !in.dev {
			if _, err := os.Stat(in.dir); err != nil {
				missing = append(missing, in)
			}
		}
	}
	r.mu.Unlock()
	for _, in := range missing {
		if err := r.restore(ctx, in); err != nil {
			slog.Error("plugin package not available", "plugin", in.ID, "version", in.Version, "err", err)
			r.mu.Lock()
			in.state, in.detail = "failed", err.Error()
			r.mu.Unlock()
		}
	}
	r.mu.Lock()
	for _, in := range r.plugins {
		if in.state != "failed" {
			r.launch(in)
		}
	}
	r.mu.Unlock()
	r.shareStatus()

	updates := time.NewTimer(30 * time.Second)
	defer updates.Stop()
	maint := time.NewTicker(30 * time.Second)
	defer maint.Stop()
	for {
		select {
		case <-ctx.Done():
			r.mu.Lock()
			r.leading = false
			var ids []string
			for id := range r.plugins {
				ids = append(ids, id)
			}
			r.mu.Unlock()
			for _, id := range ids {
				r.halt(id)
			}
			return
		case <-updates.C:
			r.CheckUpdates(ctx)
			updates.Reset(12 * time.Hour)
		case <-maint.C:
			busy := r.askMaintenance()
			r.maint.set(busy)
			r.cl.Send(topicMaintenance, busy)
		}
	}
}

// restore fetches the package of a stored plugin, at its version: this
// instance became leader and hasn't had it before.
func (r *Runtime) restore(ctx context.Context, in *instance) error {
	rel, err := r.gh.release(ctx, in.Source, in.Version)
	if err != nil {
		return err
	}
	m, stage, err := r.unpack(ctx, rel, nil)
	if err != nil {
		return err
	}
	if m.ID != in.ID || m.Version != in.Version {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("the release is %s %s, not %s %s", m.ID, m.Version, in.ID, in.Version)
	}
	if err := os.MkdirAll(filepath.Dir(in.dir), 0o750); err != nil {
		return err
	}
	_ = os.RemoveAll(in.dir)
	if err := os.Rename(stage, in.dir); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	r.mu.Lock()
	in.man = m
	r.mu.Unlock()
	slog.Info("plugin package fetched", "plugin", in.ID, "version", in.Version)
	return nil
}

// importState moves the installed list of an older virtdock (state.json
// in the plugins directory) into the database, once.
func (r *Runtime) importState() error {
	raw, err := os.ReadFile(r.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []installed
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("plugins: %s: %w", r.statePath(), err)
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	err = r.db.Tx(ctx, store.Plugins, func(tx store.Docs) error {
		for _, it := range list {
			if _, err := tx.Get(ctx, store.Plugins, it.ID); err == nil {
				continue // the database wins
			}
			if m, err := readManifest(r.packageDir(it.ID, it.Version)); err == nil {
				it.Manifest = &m
			}
			if err := store.PutJSON(ctx, tx, store.Plugins, it.ID, it); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("plugins: moving %s into the database: %w", r.statePath(), err)
	}
	slog.Info("moved the installed plugins into the database", "plugins", len(list))
	return os.Rename(r.statePath(), r.statePath()+".imported")
}

func (r *Runtime) readInstalled() ([]installed, error) {
	ctx, cancel := store.Ctx()
	defer cancel()
	list, err := store.ListJSON[installed](ctx, r.db, store.Plugins, func(id string, err error) {
		slog.Warn("skipping a plugin that doesn't decode", "plugin", id, "err", err)
	})
	if err != nil {
		return nil, fmt.Errorf("reading the installed plugins: %w", err)
	}
	return list, nil
}

// changed tells the other instances that the installed plugins changed,
// and everyone the backends' states.
func (r *Runtime) changed() {
	r.cl.Send(topicChanged, nil)
	r.shareStatus()
}

// shareStatus sends the backends' states to the other instances (only
// the leader knows them).
func (r *Runtime) shareStatus() {
	r.mu.Lock()
	if !r.leading {
		r.mu.Unlock()
		return
	}
	states := make([]pluginState, 0, len(r.plugins))
	for _, in := range r.plugins {
		states = append(states, pluginState{ID: in.ID, State: in.state, Detail: in.detail})
	}
	r.mu.Unlock()
	sort.Slice(states, func(i, j int) bool { return states[i].ID < states[j].ID })
	r.cl.Send(topicStatus, states)
}

// isLeading reports whether the backends run here.
func (r *Runtime) isLeading() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leading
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

// saveLocked writes the installed (non-dev) plugins to the database.
// Call with r.mu held.
func (r *Runtime) saveLocked() error {
	want := map[string]installed{}
	for _, in := range r.plugins {
		if !in.dev {
			it := in.installed
			m := in.man
			it.Manifest = &m
			want[in.ID] = it
		}
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	return r.db.Tx(ctx, store.Plugins, func(tx store.Docs) error {
		docs, err := tx.List(ctx, store.Plugins)
		if err != nil {
			return err
		}
		for _, d := range docs {
			if _, ok := want[d.ID]; !ok {
				if err := tx.Delete(ctx, store.Plugins, d.ID); err != nil {
					return err
				}
			}
		}
		for id, it := range want {
			if err := store.PutJSON(ctx, tx, store.Plugins, id, it); err != nil {
				return err
			}
		}
		return nil
	})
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
	case !r.leading:
		in.state, in.detail = "stopped", ""
		return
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
		cur := r.plugins[id]
		mine := cur != nil && cur.proc == p
		if mine {
			cur.state, cur.detail = state, detail
		}
		r.mu.Unlock()
		if mine {
			go r.shareStatus()
		}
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
		state := in.state
		if st, ok := r.statuses[in.ID]; ok && !r.leading {
			state = st.State
		}
		m := Manifest{ID: in.ID, Name: in.man.Name, Version: in.man.Version, Description: in.man.Description,
			Runtime: true, State: state, UI: in.man.UI}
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

// fetch downloads and unpacks the latest release of source into a staging
// directory and returns its manifest. The caller moves or removes dir.
func (r *Runtime) fetch(ctx context.Context, source string, c *node.JobCtl) (PackageManifest, string, error) {
	rel, err := r.latestFor(ctx, source, 0)
	if err != nil {
		return PackageManifest{}, "", err
	}
	return r.unpack(ctx, *rel, c.Progress)
}

// unpack downloads a release's package, checks it and unpacks it into a
// staging directory; the caller moves or removes it.
func (r *Runtime) unpack(ctx context.Context, rel Release, progress func(done, total int64)) (PackageManifest, string, error) {
	file, err := r.gh.download(ctx, rel, filepath.Join(r.dir, ".tmp"), progress)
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

	job, err := r.nodes.RunJob("plugin-install", "Install plugin "+strings.TrimPrefix(src, "github.com/"), user, "", func(ctx context.Context, c *node.JobCtl) error {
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
		r.changed()
		c.SetResult(m.ID)
		slog.Info("plugin installed", "plugin", m.ID, "version", m.Version, "source", src, "by", user.Name)
		return err
	})
	if err != nil {
		r.mu.Lock()
		delete(r.busySrc, src)
		r.mu.Unlock()
	}
	return job, err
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
		j, err := r.nodes.RunJob("plugin-update", "Update plugin "+name, user, "", func(ctx context.Context, c *node.JobCtl) error {
			defer r.release(id)
			return r.update(ctx, id, src, c, user)
		})
		if err != nil {
			r.release(id)
			return jobs, err
		}
		jobs = append(jobs, j)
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
	r.changed()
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
		if derr := r.deleteData(id); derr != nil {
			err = errors.Join(err, derr)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
		slog.Info("plugin removed", "plugin", id, "by", user.Name)
	}
	r.changed()
	return errors.Join(errs...)
}

// deleteData removes what the plugin kept through the storage API.
func (r *Runtime) deleteData(id string) error {
	ctx, cancel := store.Ctx()
	defer cancel()
	coll := DataCollection(id)
	docs, err := r.db.List(ctx, coll)
	if err != nil {
		return err
	}
	return r.db.Tx(ctx, coll, func(tx store.Docs) error {
		for _, d := range docs {
			if err := tx.Delete(ctx, coll, d.ID); err != nil {
				return err
			}
		}
		return nil
	})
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
	err := r.saveLocked()
	r.mu.Unlock()
	r.changed()
	return err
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
	r.shareStatus()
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
