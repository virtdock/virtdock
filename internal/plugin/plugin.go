// Package plugin is how virtdock is extended.
//
// There are two kinds of plugins:
//
//   - Runtime plugins (runtime.go) are installed, updated and removed by
//     admins in the UI. Each is a package from a GitHub release: a backend
//     that virtdock runs as a separate process, and a UI module that the
//     browser loads. See docs/plugins.md.
//   - Compiled-in plugins implement Plugin and register from an init()
//     function (import them for side effects in cmd/virtdock). Their UI is
//     registered in web/src/lib/plugins.
//
// Both get an API namespace at /api/plugins/<id>/ behind authentication,
// and are listed by GET /api/plugins.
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
	// Runtime is set for plugins installed at runtime.
	Runtime bool `json:"runtime,omitempty"`
	// State of a runtime plugin's backend (see Status.State).
	State string `json:"state,omitempty"`
	// UI is what a runtime plugin adds to the web UI, and Assets the URL
	// prefix its files are served under.
	UI     *UIManifest `json:"ui,omitempty"`
	Assets string      `json:"assets,omitempty"`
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

// DataCollection is the database collection a runtime plugin's own data
// (the storage API, /api/plugin-data) is kept in.
func DataCollection(id string) string { return "plugin_data/" + id }
