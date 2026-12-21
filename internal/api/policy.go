package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/virt"
	"libvirt.org/go/libvirtxml"
)

// Who may call what. Reads need viewer, changes need operator, and the routes
// below need admin: everything that reaches beyond the VMs to the host
// itself, because each of them is as good as root on that host.
//
// Handlers check one more thing: operators may only use disk images and ISOs
// that are volumes in a storage pool (checkHostPaths), not arbitrary host
// files or devices.
var adminRoutes = map[string]bool{
	// The instances, their addresses and who owns which node.
	"GET /api/cluster": true,
	// Nodes: adding one makes virtdock connect wherever it is told.
	"POST /api/nodes":            true,
	"DELETE /api/nodes/{id}":     true,
	"PATCH /api/nodes/{id}":      true,
	"GET /api/nodes/{id}/config": true,
	// A setup command adds a node too; virtdock's public key isn't secret,
	// but only admins have a use for it.
	"POST /api/node-setup/tokens": true,
	"GET /api/ssh-key":            true,
	// The host itself.
	"POST /api/nodes/{id}/power":   true,
	"GET /api/nodes/{id}/terminal": true,
	// The host journal: every unit's messages, including other services'
	// secrets and virtdock's own setup token.
	"GET /api/nodes/{id}/logs":      true,
	"POST /api/nodes/{id}/firewall": true,
	// Host networking and storage definitions.
	"POST /api/nodes/{id}/networks":                true,
	"POST /api/nodes/{id}/networks/{net}/{action}": true,
	"POST /api/nodes/{id}/pools":                   true,
	"POST /api/nodes/{id}/pools/{pool}/{action}":   true,
	// Raw domain XML can point a VM at any host file or device.
	"PUT /api/nodes/{id}/domains/{name}/xml": true,
	// Host directories and devices handed to a VM.
	"POST /api/nodes/{id}/domains/{name}/filesystems":         true,
	"DELETE /api/nodes/{id}/domains/{name}/filesystems/{tag}": true,
	"POST /api/nodes/{id}/domains/{name}/hostdevs":            true,
	"DELETE /api/nodes/{id}/domains/{name}/hostdevs/{dev}":    true,
	// Plugins run code with virtdock's access to every node.
	"GET /api/plugins/installed":               true,
	"GET /api/plugins/catalog":                 true,
	"POST /api/plugins/check":                  true,
	"POST /api/plugins/install":                true,
	"POST /api/plugins/update":                 true,
	"POST /api/plugins/remove":                 true,
	"POST /api/plugins/enable":                 true,
	"POST /api/plugins/installed/{id}/restart": true,
	"GET /api/plugins/installed/{id}/logs":     true,
	// Plugins only (checked in the handler).
	"POST /api/nodes/{id}/exec": true,
}

// Reads that are more than looking: interactive consoles, and the domain
// XML, which can hold console passwords.
var operatorReads = map[string]bool{
	"GET /api/nodes/{id}/domains/{name}/vnc":    true,
	"GET /api/nodes/{id}/domains/{name}/serial": true,
	"GET /api/nodes/{id}/domains/{name}/xml":    true,
	// Only useful to someone who can migrate; lists both hosts' disk paths.
	"GET /api/nodes/{id}/domains/{name}/migrate-plan": true,
}

// requiredRole is the least role that may call a route.
func requiredRole(pattern string) auth.Role {
	switch {
	case adminRoutes[pattern]:
		return auth.RoleAdmin
	case operatorReads[pattern]:
		return auth.RoleOperator
	}
	method, _, _ := strings.Cut(pattern, " ")
	switch method {
	case http.MethodGet, http.MethodHead:
		return auth.RoleViewer
	}
	return auth.RoleOperator
}

// authorize enforces requiredRole. The auth middleware in front of it has
// already turned away anonymous and pending users; /api/auth/ and
// /api/users check their own permissions.
func authorize(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/auth/") ||
			strings.HasPrefix(path, "/api/users") || path == "/api/healthz" || path == "/api/readyz" || pattern == "/api/" || isNodeSetupPublic(path) {
			mux.ServeHTTP(w, r)
			return
		}
		// A pattern without a method (a plugin's proxied routes) is judged
		// by the request's method.
		if !strings.Contains(pattern, " ") {
			pattern = r.Method + " " + pattern
		}
		need := requiredRole(pattern)
		if !auth.RoleFrom(r.Context()).AtLeast(need) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": fmt.Sprintf("this needs the %s role", need)})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var errHostPath = errors.New("only admins may use files outside the storage pools; upload or download the image into a pool first")

// checkHostPaths lets admins use any host path, and everyone else only
// volumes that libvirt knows in a storage pool. Empty paths are skipped.
func checkHostPaths(ctx context.Context, r *http.Request, x hv.ExtDriver, paths ...string) error {
	if auth.RoleFrom(r.Context()).AtLeast(auth.RoleAdmin) {
		return nil
	}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, _, err := x.VolumeByPath(ctx, p); err != nil {
			return fmt.Errorf("%s: %w", p, errHostPath)
		}
	}
	return nil
}

// checkCopySource refuses, for non-admins, copying an image whose
// header names a backing file: the copy would include that file's
// contents, which can be any host file. Images imported through virtdock
// never have one (see node.qcow2SelfContained).
func checkCopySource(ctx context.Context, r *http.Request, x hv.ExtDriver, path string) error {
	if isAdmin(r) {
		return nil
	}
	pool, name, err := x.VolumeByPath(ctx, path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, errHostPath)
	}
	vols, err := x.Volumes(ctx, pool)
	if err != nil {
		return err
	}
	for _, v := range vols {
		if v.Name != name {
			continue
		}
		var vx libvirtxml.StorageVolume
		if err := vx.Unmarshal(v.XML); err != nil {
			return err
		}
		if vx.BackingStore != nil && vx.BackingStore.Path != "" {
			return fmt.Errorf("%s has a backing file; only admins may copy it", name)
		}
		if vx.Target != nil && vx.Target.Format != nil {
			switch vx.Target.Format.Type {
			case "", "raw", "qcow2":
			default:
				return fmt.Errorf("%s is %s; only admins may copy images other than raw and qcow2", name, vx.Target.Format.Type)
			}
		}
		return nil
	}
	return fmt.Errorf("%s: %w", path, errHostPath)
}

// confineDisk limits what a disk added by a non-admin can reach: only raw
// and qcow2 images, and no backing chain from the image header (a qcow2
// whose header names /dev/sda as its backing file would otherwise show the
// host's disk to the VM).
func confineDisk(r *http.Request, d *virt.DiskSpec) error {
	if isAdmin(r) || d.Mode == "cdrom" {
		return nil
	}
	switch d.Format {
	case "", "raw", "qcow2":
	default:
		return fmt.Errorf("disk format %s: %w", d.Format, errors.New("only admins may use disk formats other than raw and qcow2"))
	}
	d.SelfContained = true
	return nil
}

// checkNIC lets non-admins connect VMs to libvirt networks only. A bridge
// or a host interface (macvtap) puts the VM on whatever network the host
// is on, the management network included; an admin who wants operators to
// use a bridge defines a libvirt network for it (forward mode="bridge").
func checkNIC(r *http.Request, n virt.NICSpec) error {
	if isAdmin(r) || n.Type == "" || n.Type == "network" {
		return nil
	}
	return fmt.Errorf("%s interface: only admins may connect a VM to a host bridge or interface directly; use a libvirt network", n.Type)
}

// checkCloneDomain stops a non-admin from getting, by cloning, what they
// could not add to a VM themselves: a NIC on a host bridge or interface, a
// shared host directory, or a passthrough device.
func checkCloneDomain(r *http.Request, d *libvirtxml.Domain) error {
	if isAdmin(r) || d.Devices == nil {
		return nil
	}
	for _, nic := range d.Devices.Interfaces {
		if nic.Source != nil && nic.Source.Network == nil {
			return errors.New("only admins may clone a VM with a NIC on a host bridge or interface")
		}
	}
	if len(d.Devices.Filesystems) > 0 {
		return errors.New("only admins may clone a VM that shares host directories")
	}
	if len(d.Devices.Hostdevs) > 0 {
		return errors.New("only admins may clone a VM with passthrough devices")
	}
	return nil
}

func forbid(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
}

// isAdmin reports whether the signed-in user is an admin.
func isAdmin(r *http.Request) bool { return auth.RoleFrom(r.Context()).AtLeast(auth.RoleAdmin) }
