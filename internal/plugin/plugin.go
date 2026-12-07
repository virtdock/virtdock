// Package plugin defines the backend extension point.
//
// A plugin is compiled into the binary and registers itself from an init()
// function (import it for side effects in cmd/virtdock). It gets its own API
// namespace at /api/plugins/<id>/ (behind authentication) and a manifest that
// the frontend reads from GET /api/plugins to add navigation entries,
// dashboard widgets and pages.
//
// Runtime-loaded frontend bundles (Manifest.Module) are reserved for a later
// iteration; today the frontend registers matching UI in web/src/lib/plugins.
package plugin

import (
	"net/http"
	"sort"
	"sync"

	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/node"
)

type NavItem struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	Icon  string `json:"icon,omitempty"`
}

type Manifest struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Description string    `json:"description,omitempty"`
	Nav         []NavItem `json:"nav,omitempty"`
	// Module is the URL of an ES module the frontend may load (future).
	Module string `json:"module,omitempty"`
}

// Host is what virtdock exposes to plugins.
type Host struct {
	Nodes *node.Manager
	Bus   *events.Bus
}

type Plugin interface {
	Manifest() Manifest
	// Routes registers handlers on mux; paths are relative to
	// /api/plugins/<id>, e.g. "GET /status".
	Routes(mux *http.ServeMux, host Host)
}

var (
	mu       sync.Mutex
	registry = map[string]Plugin{}
)

// Register adds a plugin; call it from init().
func Register(p Plugin) {
	mu.Lock()
	defer mu.Unlock()
	registry[p.Manifest().ID] = p
}

func All() []Plugin {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Plugin, 0, len(registry))
	for _, p := range registry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest().ID < out[j].Manifest().ID })
	return out
}

// Mount registers every plugin's routes under /api/plugins/<id>/.
func Mount(mux *http.ServeMux, host Host) []Manifest {
	var ms []Manifest
	for _, p := range All() {
		m := p.Manifest()
		sub := http.NewServeMux()
		p.Routes(sub, host)
		prefix := "/api/plugins/" + m.ID
		mux.Handle(prefix+"/", http.StripPrefix(prefix, sub))
		ms = append(ms, m)
	}
	return ms
}
