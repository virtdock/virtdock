package api

import (
	"net/http"
	"testing"

	"github.com/virtdock/virtdock/internal/auth"
)

func TestRequiredRole(t *testing.T) {
	for pattern, want := range map[string]auth.Role{
		"GET /api/nodes":                                    auth.RoleViewer,
		"GET /api/nodes/{id}/domains":                       auth.RoleViewer,
		"POST /api/nodes/{id}/domains/{name}/{action}":      auth.RoleOperator,
		"GET /api/nodes/{id}/domains/{name}/vnc":            auth.RoleOperator,
		"GET /api/nodes/{id}/domains/{name}/xml":            auth.RoleOperator,
		"PUT /api/nodes/{id}/domains/{name}/xml":            auth.RoleAdmin,
		"GET /api/nodes/{id}/terminal":                      auth.RoleAdmin,
		"POST /api/nodes/{id}/power":                        auth.RoleAdmin,
		"POST /api/nodes":                                   auth.RoleAdmin,
		"POST /api/nodes/{id}/domains/{name}/hostdevs":      auth.RoleAdmin,
		"POST /api/nodes/{id}/pools/{pool}/volumes":         auth.RoleOperator,
		"POST /api/nodes/{id}/pools/{pool}/{action}":        auth.RoleAdmin,
		"DELETE /api/nodes/{id}/pools/{pool}/volumes/{vol}": auth.RoleOperator,
		"GET /api/notifications":                            auth.RoleViewer,
		"POST /api/notifications/{id}/dismiss":              auth.RoleOperator,
		"POST /api/notifications/dismiss-all":               auth.RoleOperator,
	} {
		if got := requiredRole(pattern); got != want {
			t.Errorf("%s: got %s want %s", pattern, got, want)
		}
	}
}

// Every admin route in the policy must exist, so a renamed route cannot
// silently fall back to the operator default.
func TestAdminRoutesExist(t *testing.T) {
	mux := http.NewServeMux()
	s := &Server{}
	s.vmRoutes(mux)
	s.hostRoutes(mux)
	s.pluginRoutes(mux)
	s.nodeSetupRoutes(mux)
	registered := map[string]bool{}
	probe := func(pattern string) {
		defer func() { _ = recover() }() // duplicate registration panics: it exists
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
		registered[pattern] = false
	}
	for p := range adminRoutes {
		switch p {
		case "POST /api/nodes", "DELETE /api/nodes/{id}", "PATCH /api/nodes/{id}", "GET /api/nodes/{id}/config", "POST /api/nodes/{id}/power", "GET /api/nodes/{id}/terminal", "GET /api/nodes/{id}/logs":
			continue // registered in New
		}
		probe(p)
		if ok, seen := registered[p]; seen && !ok {
			t.Errorf("admin route %q is not registered", p)
		}
	}
	for p := range operatorReads {
		probe(p)
		if ok, seen := registered[p]; seen && !ok {
			t.Errorf("operator route %q is not registered", p)
		}
	}
}
