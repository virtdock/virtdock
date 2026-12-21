package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/virt"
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
		"POST /api/cloud-init/validate":                     auth.RoleOperator,
		"POST /api/cloud-init/render":                       auth.RoleOperator,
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
	s.clusterRoutes(mux)
	s.pluginDataRoutes(mux)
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

func TestCheckCloneDomain(t *testing.T) {
	req := func(role auth.Role) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		return r.WithContext(auth.WithUser(r.Context(), &auth.User{Role: role}))
	}
	dom := func(devs string) *libvirtxml.Domain {
		d, err := virt.ParseDomain(`<domain type="kvm"><name>x</name><devices>` + devs + `</devices></domain>`)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	bridge := `<interface type="bridge"><source bridge="br0"/></interface>`
	network := `<interface type="network"><source network="default"/></interface>`
	fs := `<filesystem type="mount"><source dir="/srv"/><target dir="srv"/></filesystem>`
	hostdev := `<hostdev mode="subsystem" type="pci" managed="yes"><source><address domain="0" bus="1" slot="0" function="0"/></source></hostdev>`
	for _, c := range []struct {
		role    auth.Role
		devs    string
		wantErr bool
	}{
		{auth.RoleOperator, network, false},
		{auth.RoleOperator, bridge, true},
		{auth.RoleOperator, fs, true},
		{auth.RoleOperator, hostdev, true},
		{auth.RoleAdmin, bridge + fs + hostdev, false},
	} {
		if err := checkCloneDomain(req(c.role), dom(c.devs)); (err != nil) != c.wantErr {
			t.Errorf("%s %s: err %v, want error %v", c.role, c.devs, err, c.wantErr)
		}
	}
}
