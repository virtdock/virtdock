// Package api is the HTTP/JSON API consumed by the web UI.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/notifications"
	"github.com/virtdock/virtdock/internal/plugin"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/transport"
)

type Server struct {
	cfg     *config.Config
	nodes   *node.Manager
	bus     *events.Bus
	auth    *auth.Service
	plugins []plugin.Manifest
	rt      *plugin.Runtime
	notes   *notifications.Store
	version string
	sshKey  string // virtdock's own public key (nodesetup.go)
	// hostKeys is where the host keys of nodes that set themselves up go.
	hostKeys *transport.HostKeys
	// db keeps the plugins' data (plugindata.go); cl, forward and ready
	// are about the other instances (cluster.go).
	db      store.Store
	cl      *cluster.Cluster
	forward http.RoundTripper
	ready   func() error
	setup   setupTokens // one-time codes of setup commands
}

// New builds the full HTTP handler: API, auth and the static web UI.
func New(cfg *config.Config, nodes *node.Manager, bus *events.Bus, as *auth.Service, web fs.FS, version string, opts ...Option) http.Handler {
	s := &Server{cfg: cfg, nodes: nodes, bus: bus, auth: as, version: version}
	for _, o := range opts {
		o(s)
	}
	mux := http.NewServeMux()
	as.Routes(mux)

	mux.HandleFunc("GET /api/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/info", s.handleInfo)
	s.clusterRoutes(mux)
	s.pluginDataRoutes(mux)
	s.notificationRoutes(mux)
	s.nodeSetupRoutes(mux)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.nodes.Jobs())
	})
	mux.HandleFunc("POST /api/jobs/{job}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := s.nodes.CancelJob(r.PathValue("job"), jobUser(r).ID, isAdmin(r)); err != nil {
			if errors.Is(err, node.ErrNotYourJob) {
				forbid(w, err)
				return
			}
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/placement", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.nodes.PlacementStatus())
	})
	mux.HandleFunc("POST /api/placement", func(w http.ResponseWriter, r *http.Request) {
		s.savePlacement(w, r, "")
	})
	mux.HandleFunc("PUT /api/placement/{rule}", func(w http.ResponseWriter, r *http.Request) {
		s.savePlacement(w, r, r.PathValue("rule"))
	})
	mux.HandleFunc("DELETE /api/placement/{rule}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.nodes.DeletePlacementRule(r.PathValue("rule")); err != nil {
			writeError(w, placementErr(err))
			return
		}
		s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: deleted a placement rule", userName(r)))
		s.bus.PublishLocal("placement", nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/nodes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.nodes.List())
	})
	mux.HandleFunc("POST /api/nodes", s.handleAddNode)
	mux.HandleFunc("GET /api/nodes/{id}", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		writeJSON(w, http.StatusOK, n.Summary())
	}))
	mux.HandleFunc("GET /api/nodes/{id}/config", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		writeJSON(w, http.StatusOK, n.Config())
	}))
	mux.HandleFunc("PATCH /api/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		var nc config.NodeConfig
		if !decode(w, r, &nc) {
			return
		}
		sum, err := s.nodes.Update(r.PathValue("id"), nc)
		if errors.Is(err, node.ErrBusy) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sum)
	})
	mux.HandleFunc("DELETE /api/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.nodes.Remove(r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/nodes/{id}/reconnect", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		n.Refresh()
		w.WriteHeader(http.StatusAccepted)
	}))
	// ?since=<ms>: the recent samples in memory after since (the live
	// graphs poll this). ?from=<ms>[&to=<ms>][&points=<n>]: a longer range,
	// from the database's metric history when memory doesn't reach back.
	mux.HandleFunc("GET /api/nodes/{id}/metrics", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		if q, ok, err := metricsRange(r); err != nil {
			writeError(w, err)
		} else if ok {
			pts, err := n.HistoryRange(r.Context(), q.from, q.to, q.points)
			writeMetrics(w, pts, err)
		} else if since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64); since > 0 {
			writeJSON(w, http.StatusOK, n.History(since))
		} else {
			// The first load: what's in memory, and before it (just after
			// a restart) minute averages from the database.
			writeJSON(w, http.StatusOK, n.RecentHistory(r.Context()))
		}
	}))
	mux.HandleFunc("GET /api/nodes/{id}/domains", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		writeJSON(w, http.StatusOK, n.Domains())
	}))
	mux.HandleFunc("POST /api/nodes/{id}/domains/{name}/{action}", s.withNode(s.handleDomainAction))
	mux.HandleFunc("GET /api/nodes/{id}/migration-targets", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		writeJSON(w, http.StatusOK, s.nodes.MigrationTargets(n.ID()))
	}))
	mux.HandleFunc("GET /api/nodes/{id}/logs", s.withNode(s.handleNodeLogs))
	mux.HandleFunc("POST /api/nodes/{id}/power", s.withNode(s.handlePower))
	mux.HandleFunc("GET /api/nodes/{id}/terminal", s.withNode(s.handleTerminal))
	s.vmRoutes(mux)
	s.hostRoutes(mux)
	s.cloudInitRoutes(mux)

	s.plugins = plugin.Mount(mux, plugin.Host{Nodes: nodes, Bus: bus})
	s.pluginRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})
	mux.Handle("/", spaHandler(web))

	return logRequests(securityHeaders(as.Middleware(authorize(mux))))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	// A nil slice encodes as null, which the UI can't iterate. List endpoints
	// always mean "no items" there, so send [] instead.
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		_, _ = io.WriteString(w, "[]\n")
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	switch {
	case errors.Is(err, node.ErrNotFound):
		code = http.StatusNotFound
	case errors.Is(err, node.ErrDraining):
		code = http.StatusServiceUnavailable
		w.Header().Set("Retry-After", "5")
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

type rangeQuery struct {
	from, to time.Time
	points   int
}

// metricsRange reads ?from, ?to (unix ms, default now) and ?points
// (default 500, at most 5000). ok is false without from.
func metricsRange(r *http.Request) (rangeQuery, bool, error) {
	v := r.URL.Query()
	if v.Get("from") == "" {
		return rangeQuery{}, false, nil
	}
	ms := func(k string, def time.Time) (time.Time, error) {
		if v.Get(k) == "" {
			return def, nil
		}
		n, err := strconv.ParseInt(v.Get(k), 10, 64)
		if err != nil {
			return time.Time{}, fmt.Errorf("%s: want unix milliseconds", k)
		}
		return time.UnixMilli(n), nil
	}
	now := time.Now()
	from, err := ms("from", now)
	if err != nil {
		return rangeQuery{}, false, err
	}
	to, err := ms("to", now)
	if err != nil {
		return rangeQuery{}, false, err
	}
	if !from.Before(to) {
		return rangeQuery{}, false, errors.New("from must be before to")
	}
	points, _ := strconv.Atoi(v.Get("points"))
	if points <= 0 {
		points = 500
	}
	return rangeQuery{from: from, to: to, points: min(points, 5000)}, true, nil
}

func writeMetrics[T any](w http.ResponseWriter, pts []T, err error) {
	if err != nil {
		slog.Warn("reading the metric history", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "the metric history can't be read: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, pts)
}

func (s *Server) withNode(h func(http.ResponseWriter, *http.Request, *node.Node)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := s.nodes.Get(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		h(w, r, n)
	}
}

func jobUser(r *http.Request) node.JobUser {
	if u := auth.UserFrom(r.Context()); u != nil {
		return node.JobUser{ID: u.ID, Name: u.Login}
	}
	return node.JobUser{}
}

func userName(r *http.Request) string {
	if u := auth.UserFrom(r.Context()); u != nil {
		return u.Login
	}
	return ""
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":      s.version,
		"pollInterval": s.cfg.PollInterval.Milliseconds(),
		"historySize":  s.cfg.HistorySize,
		"actions":      hv.Actions,
	})
}

func (s *Server) handleAddNode(w http.ResponseWriter, r *http.Request) {
	var nc config.NodeConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&nc); err != nil {
		writeError(w, err)
		return
	}
	sum, err := s.nodes.Add(nc)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sum)
}

func (s *Server) savePlacement(w http.ResponseWriter, r *http.Request, id string) {
	var rule node.PlacementRule
	if !decode(w, r, &rule) {
		return
	}
	rule.ID = id
	saved, err := s.nodes.SavePlacementRule(rule)
	if err != nil {
		writeError(w, placementErr(err))
		return
	}
	s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: saved placement rule %q (%s)", userName(r), saved.Name, strings.Join(saved.VMs, ", ")))
	s.bus.PublishLocal("placement", nil)
	writeJSON(w, http.StatusOK, saved)
}

func placementErr(err error) error {
	if errors.Is(err, node.ErrNoRule) {
		return fmt.Errorf("%w: %w", node.ErrNotFound, err)
	}
	return err
}

func (s *Server) handleDomainAction(w http.ResponseWriter, r *http.Request, n *node.Node) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if action == "migrate" {
		var req node.MigrateRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeError(w, err)
			return
		}
		// A destination outside virtdock is any libvirt the source host can
		// reach.
		if req.DestURI != "" && !isAdmin(r) {
			forbid(w, errors.New("only admins may migrate to a host outside virtdock"))
			return
		}
		job, err := s.nodes.Migrate(n.ID(), name, req, jobUser(r))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
		return
	}
	if !slices.Contains(hv.Actions, action) {
		writeError(w, fmt.Errorf("unknown action %q", action))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := n.DomainAction(ctx, name, action); err != nil {
		s.bus.Log("error", n.ID(), "virtdock", fmt.Sprintf("%s %s failed: %v", action, name, err))
		s.nodes.RecordFailedAction(n.ID(), action+" "+name)
		writeError(w, err)
		return
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: %s %s", userName(r), action, name))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePower(w http.ResponseWriter, r *http.Request, n *node.Node) {
	var req struct{ Action string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := n.Power(ctx, req.Action); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func logQuery(r *http.Request, defLines, defPrio int) node.LogQuery {
	q := node.LogQuery{Lines: defLines, Priority: defPrio, Unit: r.URL.Query().Get("unit")}
	if v, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil {
		q.Lines = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("priority")); err == nil {
		q.Priority = v
	}
	return q
}

func (s *Server) handleNodeLogs(w http.ResponseWriter, r *http.Request, n *node.Node) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	entries, err := n.Logs(ctx, logQuery(r, 200, -1))
	if err != nil {
		writeError(w, err)
		return
	}
	if entries == nil {
		entries = []events.Entry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

// handleLogs merges virtdock's own activity log with recent warnings from
// every online node's journal, newest first. Used by the dashboard.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	all := s.bus.Recent(limit)
	// The host journal is admin-only (see adminRoutes); everyone else gets
	// virtdock's own activity log.
	if r.URL.Query().Get("journal") != "false" && isAdmin(r) {
		q := logQuery(r, 25, 4)
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, sum := range s.nodes.List() {
			if sum.Status != node.StatusOnline || !sum.Capabilities.Exec {
				continue
			}
			n, err := s.nodes.Get(sum.ID)
			if err != nil {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				es, err := n.Logs(ctx, q)
				if err != nil {
					slog.Debug("journal", "node", n.ID(), "err", err)
					return
				}
				mu.Lock()
				all = append(all, es...)
				mu.Unlock()
			}()
		}
		wg.Wait()
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })
	if len(all) > limit {
		all = all[:limit]
	}
	if all == nil {
		all = []events.Entry{}
	}
	writeJSON(w, http.StatusOK, all)
}

// handleEvents streams live updates as Server-Sent Events:
//
//	event: nodes      full node list (sent first)
//	event: node       one node summary after every poll
//	event: node.removed
//	event: log        activity log entry
//	event: job        job status change
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // nginx ingress
	ch, cancel := s.bus.Subscribe()
	defer cancel()

	send := func(topic string, data any, raw []byte) error {
		if raw == nil {
			var err error
			if raw, err = json.Marshal(data); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", topic, raw); err != nil {
			return err
		}
		fl.Flush()
		return nil
	}
	if send("nodes", s.nodes.List(), nil) != nil {
		return
	}
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		case m := <-ch:
			if send(m.Topic, m.Data, m.JSON) != nil {
				return
			}
		}
	}
}

// spaHandler serves the built SvelteKit app, falling back to index.html for
// client side routes.
// inlineScript matches the inline <script> blocks SvelteKit writes into
// index.html (the theme bootstrap and the app start-up).
var safeHost = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]+$`)

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// uiCSP is the Content-Security-Policy for the UI. Scripts may only come
// from virtdock itself plus the exact inline scripts in index.html, by hash,
// so injected markup cannot run code.
func uiCSP(web fs.FS) func(host string) string {
	hashes := ""
	if b, err := fs.ReadFile(web, "index.html"); err == nil {
		for _, m := range inlineScript.FindAllSubmatch(b, -1) {
			sum := sha256.Sum256(m[1])
			hashes += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		}
	}
	return func(host string) string {
		if !safeHost.MatchString(host) {
			host = "invalid.invalid"
		}
		return "default-src 'self'; script-src 'self'" + hashes +
			// Svelte sets inline styles; avatars come from the identity providers.
			"; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:" +
			// Explicit ws(s) for browsers whose 'self' does not cover WebSockets.
			"; connect-src 'self' ws://" + host + " wss://" + host +
			"; worker-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
	}
}

func spaHandler(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	csp := uiCSP(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp(r.Host))
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(web, p); err != nil {
			// Unknown path: let the client side router handle it.
			if _, err := fs.Stat(web, "index.html"); err != nil {
				http.Error(w, "web UI not built: run `make web` (or use the Vite dev server)", http.StatusNotFound)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, web, "index.html")
			return
		}
		if strings.HasSuffix(p, ".webmanifest") {
			// Not in Go's built-in MIME table.
			w.Header().Set("Content-Type", "application/manifest+json")
		}
		if strings.HasPrefix(p, "_app/immutable/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) { s.code = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/events" {
			slog.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.code, "dur", time.Since(start))
		}
	})
}
