package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/virtdock/virtdock/internal/hostcfg"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/virt"
)

func (s *Server) hostRoutes(mux *http.ServeMux) {
	const p = "/api/nodes/{id}"
	short, long := 30*time.Second, 5*time.Minute
	mux.HandleFunc("GET "+p+"/networks", s.withExt(short, func(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
		nets, err := s.listNetworks(ctx, x)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, nets)
	}))
	mux.HandleFunc("POST "+p+"/networks", s.withExt(short, s.handleNetworkCreate))
	// Hardware inventory (system, BIOS, CPUs, memory modules, PCI). Either
	// source may fail on its own (e.g. no SMBIOS in a nested VM); return
	// what there is and say what's missing.
	mux.HandleFunc("GET "+p+"/hardware", s.withExt(short, func(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
		var notes []string
		si, err := x.Sysinfo(ctx)
		if err != nil {
			notes = append(notes, "system, CPU and memory details unavailable: "+err.Error())
		}
		devs, err := x.NodeDevices(ctx)
		if err != nil {
			notes = append(notes, "PCI devices unavailable: "+err.Error())
		}
		hw, err := virt.ParseHardware(si, devs)
		if err != nil {
			notes = append(notes, err.Error())
		}
		if hw.BIOS == (virt.HWBIOS{}) {
			if v, ver, d, err := n.BIOSFromDMI(ctx); err == nil {
				hw.BIOS = virt.HWBIOS{Vendor: v, Version: ver, Date: d}
			}
		}
		writeJSON(w, http.StatusOK, struct {
			virt.Hardware
			Notes []string `json:"notes"`
		}{hw, append([]string{}, notes...)})
	}))
	// Image import: check a name, upload a file (streamed; no timeout), or
	// download a URL in a background job.
	mux.HandleFunc("GET "+p+"/pools/{pool}/import-check", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), short)
		defer cancel()
		name, err := n.CheckImport(ctx, r.PathValue("pool"), r.URL.Query().Get("name"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"name": name})
	}))
	mux.HandleFunc("POST "+p+"/pools/{pool}/upload", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		pool, name := r.PathValue("pool"), r.URL.Query().Get("name")
		imp, err := n.ImportVolume(r.Context(), pool, name, r.Body, r.ContentLength, nil)
		if err != nil {
			s.failed(w, n, "upload "+name, err)
			return
		}
		s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s uploaded %s to %s", userName(r), imp.Name, pool))
		writeJSON(w, http.StatusCreated, imp)
	}))
	mux.HandleFunc("POST "+p+"/pools/{pool}/download", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		var body struct{ URL, Name string }
		if !decode(w, r, &body) {
			return
		}
		job, err := s.nodes.Download(n.ID(), r.PathValue("pool"), body.URL, body.Name, jobUser(r), isAdmin(r))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	}))
	mux.HandleFunc("GET "+p+"/networks/{net}/leases", s.withExt(short, func(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
		ls, err := x.NetworkLeases(ctx, r.PathValue("net"))
		if err != nil {
			writeError(w, notFound(err))
			return
		}
		if ls == nil {
			ls = []hv.Lease{}
		}
		writeJSON(w, http.StatusOK, ls)
	}))
	mux.HandleFunc("POST "+p+"/networks/{net}/{action}", s.withExt(short, s.handleNetworkAction))

	mux.HandleFunc("GET "+p+"/pools", s.withExt(short, func(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
		pools, err := s.listPools(ctx, x)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, pools)
	}))
	mux.HandleFunc("POST "+p+"/pools", s.withExt(long, s.handlePoolCreate))
	mux.HandleFunc("POST "+p+"/pools/{pool}/{action}", s.withExt(long, s.handlePoolAction))
	mux.HandleFunc("GET "+p+"/pools/{pool}/volumes", s.withExt(short, s.handleVolumes))
	mux.HandleFunc("POST "+p+"/pools/{pool}/volumes", s.withExt(long, s.handleVolumeCreate))
	mux.HandleFunc("DELETE "+p+"/pools/{pool}/volumes/{vol}", s.withExt(long, s.handleVolumeDelete))

	mux.HandleFunc("GET "+p+"/devices", s.withExt(short, s.handleDevices))
	mux.HandleFunc("GET "+p+"/interfaces", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ifs, err := hostInterfaces(ctx, n)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, ifs)
	}))
	mux.HandleFunc("GET "+p+"/firewall", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		fw, err := hostcfg.GetFirewall(ctx, n.Transport())
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, fw)
	}))
	mux.HandleFunc("POST "+p+"/firewall", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		var c hostcfg.FirewallChange
		if !decode(w, r, &c) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := hostcfg.ChangeFirewall(ctx, n.Transport(), c); err != nil {
			s.failed(w, n, "firewall change", err)
			return
		}
		s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: firewall %s %s %s in zone %s", userName(r), c.Op, c.Kind, c.Value, c.Zone))
		w.WriteHeader(http.StatusNoContent)
	}))
}

func hostInterfaces(ctx context.Context, n *node.Node) ([]hostcfg.HostInterface, error) {
	return hostcfg.Interfaces(ctx, n.Transport())
}

// ---- networks ----

func (s *Server) listNetworks(ctx context.Context, x hv.ExtDriver) ([]virt.Network, error) {
	raw, err := x.Networks(ctx)
	if err != nil {
		return nil, err
	}
	out := []virt.Network{}
	for _, ns := range raw {
		v, err := virt.ParseNetwork(ns.XML)
		if err != nil {
			continue
		}
		v.Active, v.Autostart, v.Persistent, v.XML = ns.Active, ns.Autostart, ns.Persistent, ns.XML
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Server) handleNetworkCreate(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	var spec virt.NetworkSpec
	if !decode(w, r, &spec) {
		return
	}
	nx, err := virt.NetworkXML(spec)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := x.DefineNetwork(ctx, nx); err != nil {
		s.failed(w, n, "create network "+spec.Name, err)
		return
	}
	var warn []string
	if err := x.NetworkAction(ctx, spec.Name, "start"); err != nil {
		warn = append(warn, "start: "+err.Error())
	}
	if spec.Autostart {
		if err := x.NetworkAction(ctx, spec.Name, "autostart"); err != nil {
			warn = append(warn, "autostart: "+err.Error())
		}
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: created network %s", userName(r), spec.Name))
	writeJSON(w, http.StatusCreated, map[string]any{"warnings": warn})
}

func (s *Server) handleNetworkAction(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	net, action := r.PathValue("net"), r.PathValue("action")
	if !slices.Contains([]string{"start", "stop", "delete", "autostart", "noautostart"}, action) {
		writeError(w, fmt.Errorf("unknown action %q", action))
		return
	}
	if err := x.NetworkAction(ctx, net, action); err != nil {
		s.failed(w, n, action+" network "+net, err)
		return
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: %s network %s", userName(r), action, net))
	w.WriteHeader(http.StatusNoContent)
}

// ---- storage ----

func (s *Server) listPools(ctx context.Context, x hv.ExtDriver) ([]virt.Pool, error) {
	raw, err := x.Pools(ctx)
	if err != nil {
		return nil, err
	}
	out := []virt.Pool{}
	for _, ps := range raw {
		v, err := virt.ParsePool(ps.XML)
		if err != nil {
			continue
		}
		v.Active, v.Autostart, v.Persistent = ps.Active, ps.Autostart, ps.Persistent
		v.Capacity, v.Allocation, v.Available, v.XML = ps.Capacity, ps.Allocation, ps.Available, ps.XML
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Server) handlePoolCreate(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	var spec virt.PoolSpec
	if !decode(w, r, &spec) {
		return
	}
	px, err := virt.PoolXML(spec)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := x.DefinePool(ctx, px, spec.Build); err != nil {
		s.failed(w, n, "create pool "+spec.Name, err)
		return
	}
	if !spec.Autostart {
		_ = x.PoolAction(ctx, spec.Name, "noautostart")
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: created storage pool %s", userName(r), spec.Name))
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handlePoolAction(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	pool, action := r.PathValue("pool"), r.PathValue("action")
	if !slices.Contains([]string{"start", "stop", "refresh", "delete", "autostart", "noautostart"}, action) {
		writeError(w, fmt.Errorf("unknown action %q", action))
		return
	}
	if err := x.PoolAction(ctx, pool, action); err != nil {
		s.failed(w, n, action+" pool "+pool, err)
		return
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: %s storage pool %s", userName(r), action, pool))
	w.WriteHeader(http.StatusNoContent)
}

// volumeUsers maps volume paths and pool/volume pairs to the VMs using them.
func (s *Server) volumeUsers(ctx context.Context, n *node.Node, x hv.ExtDriver, poolPath map[string]string) map[string][]string {
	users := map[string][]string{}
	for _, d := range n.Domains() {
		dom, err := s.loadDomain(ctx, x, d.Name, true)
		if err != nil {
			continue
		}
		for _, dk := range virt.Detail(dom).Disks {
			key := dk.Source
			if dk.Type == "volume" {
				key = poolPath[dk.Pool] + "/" + dk.Volume
			}
			if key != "" && !slices.Contains(users[key], d.Name) {
				users[key] = append(users[key], d.Name)
			}
		}
	}
	return users
}

func (s *Server) handleVolumes(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	pool := r.PathValue("pool")
	// libvirt lists what it saw at its last scan of the pool. A pool on a
	// share (NFS) changes under it when another node adds a file, so look
	// again first. A refresh can fail (an upload is running); list anyway.
	_ = x.PoolAction(ctx, pool, "refresh")
	raw, err := x.Volumes(ctx, pool)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	poolPath := map[string]string{}
	if pools, err := s.listPools(ctx, x); err == nil {
		for _, p := range pools {
			poolPath[p.Name] = p.Path
		}
	}
	users := s.volumeUsers(ctx, n, x, poolPath)
	out := []virt.Volume{}
	for _, v := range raw {
		vol := virt.Volume{Name: v.Name, Path: v.Path, Capacity: v.Capacity, Allocation: v.Allocation, Format: virt.ParseVolume(v.XML), UsedBy: users[v.Path]}
		vol.Type = map[int]string{0: "file", 1: "block", 2: "dir", 3: "network", 4: "netdir", 5: "ploop"}[v.Type]
		if vol.UsedBy == nil {
			vol.UsedBy = []string{}
		}
		out = append(out, vol)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleVolumeCreate(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	pool := r.PathValue("pool")
	var body struct {
		Name      string
		SizeBytes uint64
		Format    string
	}
	if !decode(w, r, &body) {
		return
	}
	vx, err := virt.VolumeXML(body.Name, body.SizeBytes, body.Format)
	if err != nil {
		writeError(w, err)
		return
	}
	path, err := x.CreateVolume(ctx, pool, vx)
	if err != nil {
		s.failed(w, n, "create volume "+body.Name, err)
		return
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: created volume %s in %s", userName(r), body.Name, pool))
	writeJSON(w, http.StatusCreated, map[string]string{"path": path})
}

func (s *Server) handleVolumeDelete(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	pool, vol := r.PathValue("pool"), r.PathValue("vol")
	if err := x.DeleteVolume(ctx, pool, vol); err != nil {
		s.failed(w, n, "delete volume "+vol, err)
		return
	}
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: deleted volume %s from %s", userName(r), vol, pool))
	w.WriteHeader(http.StatusNoContent)
}

// ---- host devices ----

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	devs, err := s.hostDevices(ctx, x)
	if err != nil {
		writeError(w, err)
		return
	}
	used := map[string]string{}
	for _, d := range n.Domains() {
		dom, err := s.loadDomain(ctx, x, d.Name, true)
		if err != nil {
			continue
		}
		for _, h := range virt.Detail(dom).Hostdevs {
			used[h.ID] = d.Name
		}
	}
	for i := range devs {
		devs[i].UsedBy = used[virt.HostdevID(devs[i])]
	}
	writeJSON(w, http.StatusOK, devs)
}
