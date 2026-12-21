package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/plugin"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/transport"
)

// Option configures the API server.
type Option func(*Server)

// WithHostKeys shares the host keys of nodes that set themselves up
// (nodesetup.go) with every instance.
func WithHostKeys(hk *transport.HostKeys) Option { return func(s *Server) { s.hostKeys = hk } }

// WithDatabase gives runtime plugins their data store (plugindata.go).
func WithDatabase(st store.Store) Option { return func(s *Server) { s.db = st } }

// WithPlugins enables runtime plugins: managing them, proxying to their
// backends, and serving their UI files.
func WithPlugins(rt *plugin.Runtime) Option { return func(s *Server) { s.rt = rt } }

// PluginUser returns the API user for a plugin's token, for
// auth.Service.SetBearerUsers. Plugins act as admins: they run with
// virtdock's access to the nodes anyway.
func PluginUser(rt *plugin.Runtime) func(token string) *auth.User {
	return func(token string) *auth.User {
		id, name, ok := rt.PluginForToken(token)
		if !ok {
			return nil
		}
		return &auth.User{ID: "plugin:" + id, Login: id, Name: name, Provider: "plugin", Role: auth.RoleAdmin}
	}
}

func isPlugin(r *http.Request) bool {
	u := auth.UserFrom(r.Context())
	return u != nil && u.Provider == "plugin"
}

type idsRequest struct {
	IDs     []string `json:"ids"`
	Enabled bool     `json:"enabled"`
}

func (s *Server) pluginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins", func(w http.ResponseWriter, r *http.Request) {
		out := append([]plugin.Manifest{}, s.plugins...)
		if s.rt.Enabled() {
			out = append(out, s.rt.Manifests()...)
		}
		writeJSON(w, http.StatusOK, out)
	})
	withRT := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !s.rt.Enabled() {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "runtime plugins are disabled (plugins.disabled in the config)"})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/plugins/installed", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.rt.List())
	})))
	mux.HandleFunc("GET /api/plugins/catalog", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.rt.Catalog(r.Context()))
	})))
	mux.HandleFunc("POST /api/plugins/check", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		s.rt.CheckUpdates(ctx)
		writeJSON(w, http.StatusOK, s.rt.List())
	})))
	mux.HandleFunc("POST /api/plugins/install", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Source string `json:"source"`
		}
		if !decode(w, r, &req) {
			return
		}
		job, err := s.rt.Install(req.Source, jobUser(r))
		if err != nil {
			writeError(w, err)
			return
		}
		s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: installing plugin %s", userName(r), req.Source))
		writeJSON(w, http.StatusAccepted, job)
	})))
	mux.HandleFunc("POST /api/plugins/update", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		var req idsRequest
		if !decode(w, r, &req) {
			return
		}
		jobs, err := s.rt.Update(req.IDs, jobUser(r))
		if err != nil {
			writeError(w, err)
			return
		}
		s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: updating plugins %s", userName(r), strings.Join(req.IDs, ", ")))
		writeJSON(w, http.StatusAccepted, jobs)
	})))
	mux.HandleFunc("POST /api/plugins/remove", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		var req idsRequest
		if !decode(w, r, &req) {
			return
		}
		if err := s.rt.Remove(req.IDs, jobUser(r)); err != nil {
			writeError(w, err)
			return
		}
		s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: removed plugins %s", userName(r), strings.Join(req.IDs, ", ")))
		s.bus.Publish("plugins", nil)
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.HandleFunc("POST /api/plugins/enable", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		var req idsRequest
		if !decode(w, r, &req) {
			return
		}
		if err := s.rt.SetEnabled(req.IDs, req.Enabled); err != nil {
			writeError(w, err)
			return
		}
		verb := "disabled"
		if req.Enabled {
			verb = "enabled"
		}
		s.bus.Log("info", "", "virtdock", fmt.Sprintf("%s: %s plugins %s", userName(r), verb, strings.Join(req.IDs, ", ")))
		s.bus.Publish("plugins", nil)
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.HandleFunc("POST /api/plugins/installed/{id}/restart", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		if err := s.rt.Restart(r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})))
	mux.HandleFunc("GET /api/plugins/installed/{id}/logs", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		lines, err := s.rt.Logs(r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, lines)
	})))
	mux.HandleFunc("GET /api/plugin-assets/{id}/{version}/{file...}", s.leaderOnly(withRT(func(w http.ResponseWriter, r *http.Request) {
		s.rt.ServeAsset(w, r, r.PathValue("id"), r.PathValue("version"), r.PathValue("file"))
	})))
	// Everything else under a runtime plugin's prefix goes to its backend.
	mux.HandleFunc("/api/plugins/{id}/", s.leaderOnly(func(w http.ResponseWriter, r *http.Request) {
		u := auth.UserFrom(r.Context())
		var pu plugin.ProxyUser
		if u != nil {
			pu = plugin.ProxyUser{ID: u.ID, Login: u.Login, Name: u.Name, Role: string(u.Role)}
		}
		if !s.rt.Enabled() || !s.rt.ServeProxy(w, r, r.PathValue("id"), pu) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no plugin " + r.PathValue("id")})
		}
	}))

	// Commands on a node, for plugins only: they already run with virtdock's
	// SSH access, but users don't get a command endpoint (admins have the
	// terminal).
	mux.HandleFunc("POST /api/nodes/{id}/exec", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		if !isPlugin(r) {
			forbid(w, errors.New("only plugins may run commands through the API"))
			return
		}
		var req struct {
			Command string `json:"command"`
			Timeout int    `json:"timeoutSeconds"`
		}
		if !decode(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Command) == "" {
			writeError(w, errors.New("command is required"))
			return
		}
		timeout := time.Duration(req.Timeout) * time.Second
		if timeout <= 0 {
			timeout = time.Minute
		}
		timeout = min(timeout, 2*time.Hour)
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		out, err := n.Exec(ctx, req.Command)
		res := map[string]string{"output": string(out)}
		if err != nil {
			res["error"] = err.Error()
		}
		writeJSON(w, http.StatusOK, res)
	}))
}
