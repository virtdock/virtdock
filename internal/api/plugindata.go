package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/plugin"
	"github.com/virtdock/virtdock/internal/store"
)

// The storage API: a key-value store for each runtime plugin, kept in
// virtdock's database, so a plugin's state doesn't depend on the disk of
// the instance that runs it (the leader, which can change). Only plugins
// use it, each with its own keys; values are JSON documents.
//
//	GET    /api/plugin-data?prefix=runs/   [{"key": "runs/1", "value": {...}}, ...]
//	GET    /api/plugin-data/{key}          the value, or 404
//	PUT    /api/plugin-data/{key}          store the request body
//	DELETE /api/plugin-data/{key}
//
// See docs/plugins.md.

// maxPluginValue is the largest value a plugin may store.
const maxPluginValue = 4 << 20

// pluginKeyRe is what keys look like: path-like names such as
// "config" or "runs/2026-12-20T10:00:00Z".
var pluginKeyRe = regexp.MustCompile(`^[A-Za-z0-9._:@-]+(/[A-Za-z0-9._:@-]+)*$`)

type pluginEntry struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

func (s *Server) pluginDataRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugin-data", s.withPluginData(func(w http.ResponseWriter, r *http.Request, coll, _ string) {
		docs, err := s.db.List(r.Context(), coll)
		if err != nil {
			writeError(w, err)
			return
		}
		prefix := r.URL.Query().Get("prefix")
		out := []pluginEntry{}
		for _, d := range docs {
			if strings.HasPrefix(d.ID, prefix) {
				out = append(out, pluginEntry{Key: d.ID, Value: d.Data})
			}
		}
		slices.SortFunc(out, func(a, b pluginEntry) int { return strings.Compare(a.Key, b.Key) })
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("GET /api/plugin-data/{key...}", s.withPluginData(func(w http.ResponseWriter, r *http.Request, coll, key string) {
		raw, err := s.db.Get(r.Context(), coll, key)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no value for " + key})
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(raw)
	}))
	mux.HandleFunc("PUT /api/plugin-data/{key...}", s.withPluginData(func(w http.ResponseWriter, r *http.Request, coll, key string) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPluginValue))
		if err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "values are at most 4 MiB"})
			return
		}
		if !json.Valid(raw) {
			writeError(w, errors.New("the value must be a JSON document"))
			return
		}
		if err := s.db.Put(r.Context(), coll, key, raw); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE /api/plugin-data/{key...}", s.withPluginData(func(w http.ResponseWriter, r *http.Request, coll, key string) {
		if err := s.db.Delete(r.Context(), coll, key); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// withPluginData lets only plugins in, each into its own collection, and
// checks the key.
func (s *Server) withPluginData(h func(w http.ResponseWriter, r *http.Request, coll, key string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := auth.UserFrom(r.Context())
		if u == nil || u.Provider != "plugin" {
			forbid(w, errors.New("only plugins have a data store"))
			return
		}
		if s.db == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no database"})
			return
		}
		key := r.PathValue("key")
		if r.Pattern != "GET /api/plugin-data" && (len(key) > 200 || !pluginKeyRe.MatchString(key) || strings.Contains(key, "..")) {
			writeError(w, errors.New("keys are up to 200 letters, digits and . _ : @ - in parts separated by /"))
			return
		}
		h(w, r, plugin.DataCollection(u.Login), key)
	}
}
