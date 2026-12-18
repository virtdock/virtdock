package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/virt"
)

// extHandler is a node handler that also gets the extended driver.
type extHandler func(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver)

func (s *Server) withExt(timeout time.Duration, h extHandler) http.HandlerFunc {
	return s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		x, err := n.Ext()
		if err != nil {
			writeError(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		h(w, r, ctx, n, x)
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, fmt.Errorf("invalid request body: %w", err))
		return false
	}
	return true
}

// changed logs a configuration change and notifies clients.
func (s *Server) changed(r *http.Request, n *node.Node, domain, msg string) {
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s: %s", userName(r), msg))
	s.bus.Publish("domain", map[string]string{"node": n.ID(), "name": domain})
	n.ConfigChanged(domain)
}

func (s *Server) failed(w http.ResponseWriter, n *node.Node, what string, err error) {
	s.bus.Log("error", n.ID(), "virtdock", fmt.Sprintf("%s failed: %v", what, err))
	s.nodes.RecordFailedAction(n.ID(), what)
	writeError(w, err)
}

// diskPools reads "vda:raspnas,vdb:rpinas" (the migrate dialog's choice of
// target pool per disk).
func diskPools(q string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(q, ",") {
		if dev, pool, ok := strings.Cut(kv, ":"); ok && dev != "" && pool != "" {
			out[dev] = pool
		}
	}
	return out
}

func (s *Server) vmRoutes(mux *http.ServeMux) {
	const p = "/api/nodes/{id}/domains/{name}"
	short, long := 30*time.Second, 3*time.Minute
	mux.HandleFunc("GET "+p, s.withExt(short, s.handleDomainDetail))
	mux.HandleFunc("GET "+p+"/migrate-plan", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), short)
		defer cancel()
		plan, err := s.nodes.MigratePlan(ctx, n.ID(), r.PathValue("name"), r.URL.Query().Get("target"), diskPools(r.URL.Query().Get("pools")))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, plan)
	}))
	mux.HandleFunc("GET "+p+"/machines", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), short)
		defer cancel()
		mc, err := s.nodes.MachineChoices(ctx, n.ID(), r.PathValue("name"))
		if err != nil {
			writeError(w, notFound(err))
			return
		}
		writeJSON(w, http.StatusOK, mc)
	}))
	mux.HandleFunc("GET /api/nodes/{id}/cpu-models", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		ctx, cancel := context.WithTimeout(r.Context(), short)
		defer cancel()
		q := r.URL.Query()
		c, err := s.nodes.CPUChoices(ctx, n.ID(), q.Get("arch"), q.Get("machine"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	}))
	mux.HandleFunc("PATCH "+p, s.withExt(short, s.handleDomainSettings))
	mux.HandleFunc("DELETE "+p, s.withExt(long, s.handleDomainDelete))
	mux.HandleFunc("GET "+p+"/xml", s.withExt(short, s.handleDomainXML))
	mux.HandleFunc("PUT "+p+"/xml", s.withExt(short, s.handleDomainDefineXML))
	mux.HandleFunc("GET "+p+"/metrics", s.withNode(func(w http.ResponseWriter, r *http.Request, n *node.Node) {
		if q, ok, err := metricsRange(r); err != nil {
			writeError(w, err)
		} else if ok {
			pts, err := n.VMHistoryRange(r.Context(), r.PathValue("name"), q.from, q.to, q.points)
			writeMetrics(w, pts, err)
		} else if since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64); since > 0 {
			writeJSON(w, http.StatusOK, n.VMHistory(r.PathValue("name"), since))
		} else {
			writeJSON(w, http.StatusOK, n.VMRecentHistory(r.Context(), r.PathValue("name")))
		}
	}))
	mux.HandleFunc("POST "+p+"/disks", s.withExt(long, s.handleDiskAdd))
	mux.HandleFunc("DELETE "+p+"/disks/{target}", s.withExt(long, s.handleDiskRemove))
	mux.HandleFunc("PUT "+p+"/disks/{target}/media", s.withExt(short, s.handleMedia))
	mux.HandleFunc("POST "+p+"/interfaces", s.withExt(short, s.handleNICAdd))
	mux.HandleFunc("DELETE "+p+"/interfaces/{mac}", s.withExt(short, s.handleNICRemove))
	mux.HandleFunc("PUT "+p+"/interfaces/{mac}/link", s.withExt(short, s.handleNICLink))
	mux.HandleFunc("POST "+p+"/filesystems", s.withExt(short, s.handleFSAdd))
	mux.HandleFunc("DELETE "+p+"/filesystems/{tag}", s.withExt(short, s.handleFSRemove))
	mux.HandleFunc("POST "+p+"/hostdevs", s.withExt(short, s.handleHostdevAdd))
	mux.HandleFunc("DELETE "+p+"/hostdevs/{dev}", s.withExt(short, s.handleHostdevRemove))
	mux.HandleFunc("GET "+p+"/snapshots", s.withExt(short, s.handleSnapshots))
	mux.HandleFunc("POST "+p+"/snapshots", s.withExt(long, s.handleSnapshotCreate))
	mux.HandleFunc("POST "+p+"/snapshots/{snap}/revert", s.withExt(long, s.handleSnapshotRevert))
	mux.HandleFunc("DELETE "+p+"/snapshots/{snap}", s.withExt(long, s.handleSnapshotDelete))
	mux.HandleFunc("GET "+p+"/vnc", s.withNode(s.handleVNC))
	mux.HandleFunc("GET "+p+"/serial", s.withNode(s.handleSerial))

	mux.HandleFunc("GET /api/nodes/{id}/create-options", s.withExt(short, s.handleCreateOptions))
	// Creating can copy a cloud image into a new disk, which takes a while.
	mux.HandleFunc("POST /api/nodes/{id}/domains", s.withExt(20*time.Minute, s.handleCreate))
	mux.HandleFunc("POST "+p+"/clone", s.withExt(long, s.handleClone))
}

// ---- detail ----

type domainResponse struct {
	virt.DomainDetail
	// Next is the persistent definition when it differs from the running
	// VM (applied on the next full shutdown + start).
	Next *virt.DomainDetail `json:"next,omitempty"`
	// PendingChanges says in words what the next shutdown and start changes.
	PendingChanges []string `json:"pendingChanges,omitempty"`
	CPUPct         float64  `json:"cpuPercent"`
	Snapshots      int      `json:"snapshots"`
	Node           string   `json:"node"`
}

func running(state string) bool {
	return state == "running" || state == "paused" || state == "blocked" || state == "pmsuspended"
}

func (s *Server) loadDomain(ctx context.Context, x hv.ExtDriver, name string, inactive bool) (*libvirtxml.Domain, error) {
	raw, err := x.DomainXML(ctx, name, inactive)
	if err != nil {
		return nil, err
	}
	return virt.ParseDomain(raw)
}

func (s *Server) handleDomainDetail(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	live, err := s.loadDomain(ctx, x, name, false)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	resp := domainResponse{DomainDetail: virt.Detail(live), Node: n.ID()}
	resp.State, resp.Persistent = "shutoff", true
	if d, ok := n.Domain(name); ok {
		resp.State, resp.Persistent, resp.Autostart, resp.CPUPct = d.State, d.Persistent, d.Autostart, d.CPUPercent
	}
	if running(resp.State) && resp.Persistent {
		inact, err := s.loadDomain(ctx, x, name, true)
		if err == nil {
			resp.Title, resp.Description = inact.Title, inact.Description
		}
		if err == nil {
			resp.PendingChanges = virt.PendingChanges(live, inact)
		}
		if len(resp.PendingChanges) > 0 {
			resp.PendingRestart = true
			next := virt.Detail(inact)
			resp.Next = &next
		}
	}
	if running(resp.State) {
		if addrs, err := x.InterfaceAddresses(ctx, name); err == nil {
			for i := range resp.Interfaces {
				for _, a := range addrs {
					if strings.EqualFold(a.MAC, resp.Interfaces[i].MAC) {
						resp.Interfaces[i].IPs = append(resp.Interfaces[i].IPs, a.Addrs...)
					}
				}
			}
		}
	}
	for i := range resp.Disks {
		d := &resp.Disks[i]
		if d.Source == "" || d.Type == "network" {
			continue
		}
		if bi, err := x.BlockInfo(ctx, name, d.Target); err == nil {
			d.Capacity, d.Allocation = bi.Capacity, bi.Allocation
		}
	}
	if snaps, err := x.Snapshots(ctx, name); err == nil {
		resp.Snapshots = len(snaps)
	}
	writeJSON(w, http.StatusOK, resp)
}

func notFound(err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
		return fmt.Errorf("%w: %w", node.ErrNotFound, err)
	}
	return err
}

func (s *Server) handleDomainXML(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	raw, err := x.DomainXML(ctx, r.PathValue("name"), r.URL.Query().Get("inactive") != "")
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The XML can hold anything a user typed into a description, so a
	// browser that opens this URL directly gets a sandbox with no scripts.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write([]byte(raw)) // #nosec G705 -- XML for the API client, sandboxed by the CSP above
}

func (s *Server) handleDomainDefineXML(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var body struct{ XML string }
	if !decode(w, r, &body) {
		return
	}
	d, err := virt.ParseDomain(body.XML)
	if err != nil {
		writeError(w, err)
		return
	}
	if d.Name != name {
		writeError(w, fmt.Errorf("the XML must keep the name %q (renaming is not supported here)", name))
		return
	}
	if err := x.DefineDomain(ctx, body.XML); err != nil {
		s.failed(w, n, "define "+name, err)
		return
	}
	pending := s.pendingRestart(ctx, n, x, name)
	msg := "edited the XML of " + name
	if pending {
		msg += " (takes effect after restart)"
	}
	s.changed(r, n, name, msg)
	writeJSON(w, http.StatusOK, map[string]bool{"pendingRestart": pending})
}

func (s *Server) handleDomainSettings(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var set virt.Settings
	if !decode(w, r, &set) {
		return
	}
	if set.Autostart != nil {
		if err := x.SetAutostart(ctx, name, *set.Autostart); err != nil {
			s.failed(w, n, "autostart "+name, err)
			return
		}
		set.Autostart = nil
	}
	if set.Machine != nil {
		if err := s.nodes.CheckMachine(ctx, n.ID(), name, *set.Machine); err != nil {
			writeError(w, err)
			return
		}
	}
	if set.CPUModel != nil && *set.CPUModel != "" {
		raw, err := x.DomainXML(ctx, name, true)
		if err != nil {
			writeError(w, notFound(err))
			return
		}
		info, _ := hv.DomainOS(raw)
		if set.Machine != nil {
			info.Machine = *set.Machine
		}
		if err := s.nodes.CheckCPUModel(ctx, n.ID(), info.Arch, info.Machine, *set.CPUModel); err != nil {
			writeError(w, err)
			return
		}
	}
	if set != (virt.Settings{}) {
		d, err := s.loadDomain(ctx, x, name, true)
		if err != nil {
			writeError(w, notFound(err))
			return
		}
		if err := virt.ApplySettings(d, set); err != nil {
			writeError(w, err)
			return
		}
		out, err := d.Marshal()
		if err == nil {
			err = x.DefineDomain(ctx, out)
		}
		if err != nil {
			s.failed(w, n, "update "+name, err)
			return
		}
	}
	pending := s.pendingRestart(ctx, n, x, name)
	msg := "changed settings of " + name
	if pending {
		msg += " (takes effect after restart)"
	}
	s.changed(r, n, name, msg)
	writeJSON(w, http.StatusOK, map[string]bool{"pendingRestart": pending})
}

// pendingRestart reports whether a running VM's saved definition now
// differs from what runs, so a change waits for the next shutdown and start.
func (s *Server) pendingRestart(ctx context.Context, n *node.Node, x hv.ExtDriver, name string) bool {
	dom, ok := n.Domain(name)
	if !ok || !running(dom.State) {
		return false
	}
	live, err1 := s.loadDomain(ctx, x, name, false)
	inact, err2 := s.loadDomain(ctx, x, name, true)
	return err1 == nil && err2 == nil && virt.NeedsRestart(live, inact)
}

// domainVolumes lists the storage volumes a domain owns: those behind its
// disks, and its cloud-init seed CD. Other CD media (install ISOs) are
// shared between VMs and never count.
func domainVolumes(ctx context.Context, x hv.ExtDriver, d *libvirtxml.Domain) [][2]string {
	var out [][2]string
	for _, dk := range virt.Detail(d).Disks {
		switch dk.Type {
		case "volume":
			if owned(dk.Device, dk.Volume) {
				out = append(out, [2]string{dk.Pool, dk.Volume})
			}
		case "file", "block":
			if !owned(dk.Device, path.Base(dk.Source)) {
				continue
			}
			if p, v, err := x.VolumeByPath(ctx, dk.Source); err == nil {
				out = append(out, [2]string{p, v})
			}
		}
	}
	return out
}

// owned reports whether a disk device's volume belongs to its VM alone.
func owned(device, volume string) bool {
	return device == "disk" || device == "cdrom" && virt.IsSeed(volume)
}

func (s *Server) handleDomainDelete(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	if d, ok := n.Domain(name); ok && running(d.State) {
		writeError(w, fmt.Errorf("%s is %s; shut it down first", name, d.State))
		return
	}
	d, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	var vols [][2]string
	if r.URL.Query().Get("storage") == "true" {
		vols = domainVolumes(ctx, x, d)
	}
	if err := x.UndefineDomain(ctx, name); err != nil {
		s.failed(w, n, "delete "+name, err)
		return
	}
	var errs []string
	for _, v := range vols {
		if err := x.DeleteVolume(ctx, v[0], v[1]); err != nil {
			errs = append(errs, fmt.Sprintf("%s/%s: %v", v[0], v[1], err))
		}
	}
	msg := "deleted VM " + name
	if len(vols) > 0 {
		msg += fmt.Sprintf(" and %d volume(s)", len(vols)-len(errs))
	}
	s.changed(r, n, name, msg)
	if len(errs) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"warnings": errs})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- devices ----

// attach adds a device to the persistent definition and, when the VM is
// running, hot-plugs it. It reports whether a restart is needed.
func (s *Server) attach(ctx context.Context, n *node.Node, x hv.ExtDriver, name, devXML string) (pending bool, err error) {
	if d, ok := n.Domain(name); ok && running(d.State) {
		if err := x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "attach", XML: devXML, Live: true, Config: d.Persistent}); err == nil {
			return false, nil
		}
		// Not hot-pluggable (or the guest refused): apply on next boot.
		return true, x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "attach", XML: devXML, Config: true})
	}
	return false, x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "attach", XML: devXML, Config: true})
}

// detach removes a device found by find() from the live VM and the
// persistent definition (whichever has it).
func (s *Server) detach(ctx context.Context, n *node.Node, x hv.ExtDriver, name string, find func(*libvirtxml.Domain) string) (pending bool, err error) {
	inact, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		return false, err
	}
	cfgXML := find(inact)
	liveXML := ""
	if d, ok := n.Domain(name); ok && running(d.State) {
		if live, err := s.loadDomain(ctx, x, name, false); err == nil {
			liveXML = find(live)
		}
	}
	if cfgXML == "" && liveXML == "" {
		return false, fmt.Errorf("%w: device not found", node.ErrNotFound)
	}
	if liveXML != "" {
		if err := x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "detach", XML: liveXML, Live: true}); err != nil {
			if cfgXML == "" {
				return false, err
			}
			pending = true // removed from the config only; gone after restart
		}
	}
	if cfgXML != "" {
		if err := x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "detach", XML: cfgXML, Config: true}); err != nil {
			return pending, err
		}
	}
	return pending, nil
}

func (s *Server) deviceDone(w http.ResponseWriter, r *http.Request, n *node.Node, name, msg string, pending bool) {
	if pending {
		msg += " (takes effect after restart)"
	}
	s.changed(r, n, name, msg)
	writeJSON(w, http.StatusOK, map[string]bool{"pendingRestart": pending})
}

func (s *Server) handleDiskAdd(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var spec virt.DiskSpec
	if !decode(w, r, &spec) {
		return
	}
	if spec.Mode == "existing" || spec.Mode == "cdrom" {
		if err := checkHostPaths(ctx, r, x, spec.Path); err != nil {
			forbid(w, err)
			return
		}
	}
	// Checked again below, once the format of an existing image is known.
	if err := confineDisk(r, &spec); err != nil {
		forbid(w, err)
		return
	}
	inact, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	if spec.Bus == "" {
		spec.Bus = "virtio"
		if spec.Mode == "cdrom" {
			spec.Bus = "sata"
			if inact.OS != nil && inact.OS.Type != nil && inact.OS.Type.Arch == "aarch64" {
				spec.Bus = "scsi"
			}
		}
	}
	extra := []string{}
	if live, err := s.loadDomain(ctx, x, name, false); err == nil {
		for _, d := range virt.Detail(live).Disks {
			extra = append(extra, d.Target)
		}
	}
	spec.Target = virt.NextTarget(inact, spec.Bus, extra...)
	created := false
	if spec.Mode == "new" {
		if spec.Pool == "" {
			writeError(w, errors.New("choose a storage pool"))
			return
		}
		if spec.Name == "" {
			spec.Name = fmt.Sprintf("%s-%s.qcow2", name, spec.Target)
			if spec.Format == "raw" {
				spec.Name = strings.TrimSuffix(spec.Name, ".qcow2") + ".img"
			}
		}
		vx, err := virt.VolumeXML(spec.Name, spec.SizeBytes, spec.Format)
		if err != nil {
			writeError(w, err)
			return
		}
		p, err := x.CreateVolume(ctx, spec.Pool, vx)
		if err != nil {
			s.failed(w, n, "create volume", err)
			return
		}
		created = true
		spec.Mode, spec.Path = "existing", p // keep Pool/Name for rollback
		if spec.Format == "" {
			spec.Format = "qcow2"
		}
	}
	if spec.Mode == "existing" && spec.Path != "" && !created {
		// Prefer libvirt's view of the image over the client's or the file
		// name: a raw image opened as qcow2 (or vice versa) is unreadable.
		if f := volumeFormat(ctx, x, spec.Path); f != "" {
			spec.Format = f
		}
	}
	if err := confineDisk(r, &spec); err != nil {
		if created {
			_ = x.DeleteVolume(ctx, spec.Pool, spec.Name)
		}
		forbid(w, err)
		return
	}
	dev, err := virt.DiskDevice(spec)
	var devXML string
	if err == nil {
		devXML, err = dev.Marshal()
	}
	var pending bool
	if err == nil {
		pending, err = s.attach(ctx, n, x, name, devXML)
	}
	if err != nil {
		if created {
			_ = x.DeleteVolume(ctx, spec.Pool, spec.Name)
		}
		s.failed(w, n, "add disk to "+name, err)
		return
	}
	msg := fmt.Sprintf("added disk %s to %s", spec.Target, name)
	if spec.BootFirst {
		if err := s.bootFirst(ctx, n, x, name, spec.Target); err != nil {
			s.failed(w, n, "set boot order of "+name, err)
			return
		}
		msg += " as first boot device"
		pending = pending || s.isRunning(n, name)
	}
	s.deviceDone(w, r, n, name, msg, pending)
}

// volumeFormat returns the disk format libvirt reports for a volume path,
// or "" if the path is not a pool volume or the format is not a disk format.
func volumeFormat(ctx context.Context, x hv.ExtDriver, path string) string {
	pool, name, err := x.VolumeByPath(ctx, path)
	if err != nil {
		return ""
	}
	vols, err := x.Volumes(ctx, pool)
	if err != nil {
		return ""
	}
	for _, v := range vols {
		if v.Name != name {
			continue
		}
		switch f := virt.ParseVolume(v.XML); f {
		case "qcow2", "raw", "vmdk", "vdi", "vpc", "vhdx", "qed":
			return f
		case "iso":
			return "raw"
		}
	}
	return ""
}

func (s *Server) isRunning(n *node.Node, name string) bool {
	d, ok := n.Domain(name)
	return ok && running(d.State)
}

// bootFirst makes target the first boot device in the persistent
// definition; it applies from the next start.
func (s *Server) bootFirst(ctx context.Context, n *node.Node, x hv.ExtDriver, name, target string) error {
	inact, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		return err
	}
	if err := virt.BootFirst(inact, target); err != nil {
		return err
	}
	out, err := inact.Marshal()
	if err != nil {
		return err
	}
	return x.DefineDomain(ctx, out)
}

func (s *Server) handleDiskRemove(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, target := r.PathValue("name"), r.PathValue("target")
	var vol [2]string
	if r.URL.Query().Get("storage") == "true" {
		if inact, err := s.loadDomain(ctx, x, name, true); err == nil {
			if _, d := virt.FindDisk(inact, target); d != nil {
				one := &libvirtxml.Domain{Devices: &libvirtxml.DomainDeviceList{Disks: []libvirtxml.DomainDisk{*d}}}
				if v := domainVolumes(ctx, x, one); len(v) == 1 {
					vol = v[0]
				}
			}
		}
	}
	pending, err := s.detach(ctx, n, x, name, func(d *libvirtxml.Domain) string { s, _ := virt.FindDisk(d, target); return s })
	if err != nil {
		s.failed(w, n, "remove disk from "+name, err)
		return
	}
	msg := fmt.Sprintf("removed disk %s from %s", target, name)
	if vol[0] != "" {
		if pending {
			msg += "; volume kept because the VM still uses it until restart"
		} else if err := x.DeleteVolume(ctx, vol[0], vol[1]); err != nil {
			msg += fmt.Sprintf("; deleting volume failed: %v", err)
		} else {
			msg += " and deleted volume " + vol[1]
		}
	}
	s.deviceDone(w, r, n, name, msg, pending)
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, target := r.PathValue("name"), r.PathValue("target")
	var body struct {
		Path      string
		BootFirst bool
	}
	if !decode(w, r, &body) {
		return
	}
	if err := checkHostPaths(ctx, r, x, body.Path); err != nil {
		forbid(w, err)
		return
	}
	isRunning := false
	if d, ok := n.Domain(name); ok && running(d.State) {
		isRunning = true
	}
	dom, err := s.loadDomain(ctx, x, name, !isRunning)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	_, cur := virt.FindDisk(dom, target)
	if cur == nil {
		writeError(w, fmt.Errorf("%w: no drive %s", node.ErrNotFound, target))
		return
	}
	devXML, err := virt.MediaXML(*cur, body.Path)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "update", XML: devXML, Live: isRunning, Config: true}); err != nil {
		s.failed(w, n, "change media", err)
		return
	}
	what := "ejected media from " + target
	if body.Path != "" {
		what = "inserted " + body.Path + " into " + target
	}
	pending := false
	if body.BootFirst {
		if err := s.bootFirst(ctx, n, x, name, target); err != nil {
			s.failed(w, n, "set boot order of "+name, err)
			return
		}
		what += ", boot from it first"
		pending = isRunning
	}
	s.deviceDone(w, r, n, name, what+" of "+name, pending)
}

func (s *Server) handleNICAdd(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var spec virt.NICSpec
	if !decode(w, r, &spec) {
		return
	}
	if err := checkNIC(r, spec); err != nil {
		forbid(w, err)
		return
	}
	dev, err := virt.NICDevice(spec)
	if err != nil {
		writeError(w, err)
		return
	}
	devXML, _ := dev.Marshal()
	pending, err := s.attach(ctx, n, x, name, devXML)
	if err != nil {
		s.failed(w, n, "add interface to "+name, err)
		return
	}
	s.deviceDone(w, r, n, name, fmt.Sprintf("added a %s interface on %s to %s", spec.Type, spec.Source, name), pending)
}

func (s *Server) handleNICRemove(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, mac := r.PathValue("name"), r.PathValue("mac")
	pending, err := s.detach(ctx, n, x, name, func(d *libvirtxml.Domain) string { s, _ := virt.FindInterface(d, mac); return s })
	if err != nil {
		s.failed(w, n, "remove interface from "+name, err)
		return
	}
	s.deviceDone(w, r, n, name, fmt.Sprintf("removed interface %s from %s", mac, name), pending)
}

func (s *Server) handleNICLink(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, mac := r.PathValue("name"), r.PathValue("mac")
	var body struct{ Up bool }
	if !decode(w, r, &body) {
		return
	}
	isRunning := false
	if d, ok := n.Domain(name); ok && running(d.State) {
		isRunning = true
	}
	dom, err := s.loadDomain(ctx, x, name, !isRunning)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	_, cur := virt.FindInterface(dom, mac)
	if cur == nil {
		writeError(w, fmt.Errorf("%w: no interface %s", node.ErrNotFound, mac))
		return
	}
	devXML, _ := virt.SetLinkState(*cur, body.Up)
	if err := x.ModifyDevice(ctx, name, hv.DeviceOp{Op: "update", XML: devXML, Live: isRunning, Config: true}); err != nil {
		s.failed(w, n, "set link state", err)
		return
	}
	st := map[bool]string{true: "up", false: "down"}[body.Up]
	s.deviceDone(w, r, n, name, fmt.Sprintf("set link of %s on %s %s", mac, name, st), false)
}

// Shared directories are changed in the persistent definition only:
// neither virtiofs nor 9p supports hot-plug in QEMU/libvirt.
func (s *Server) handleFSAdd(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var spec virt.FilesystemSpec
	if !decode(w, r, &spec) {
		return
	}
	fs, err := virt.FilesystemDevice(spec)
	if err != nil {
		writeError(w, err)
		return
	}
	d, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	if _, ok := virt.FindFilesystem(d, spec.Target); ok {
		writeError(w, fmt.Errorf("mount tag %q is already used", spec.Target))
		return
	}
	if fs.Driver != nil && fs.Driver.Type == "virtiofs" {
		virt.EnsureSharedMemory(d)
	}
	if d.Devices == nil {
		d.Devices = &libvirtxml.DomainDeviceList{}
	}
	d.Devices.Filesystems = append(d.Devices.Filesystems, fs)
	out, err := d.Marshal()
	if err == nil {
		err = x.DefineDomain(ctx, out)
	}
	if err != nil {
		s.failed(w, n, "add shared directory to "+name, err)
		return
	}
	dd, _ := n.Domain(name)
	s.deviceDone(w, r, n, name, fmt.Sprintf("shared %s with %s as %q", spec.Source, name, spec.Target), running(dd.State))
}

func (s *Server) handleFSRemove(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, tag := r.PathValue("name"), r.PathValue("tag")
	d, err := s.loadDomain(ctx, x, name, true)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	i, ok := virt.FindFilesystem(d, tag)
	if !ok {
		writeError(w, fmt.Errorf("%w: no shared directory %q", node.ErrNotFound, tag))
		return
	}
	d.Devices.Filesystems = append(d.Devices.Filesystems[:i], d.Devices.Filesystems[i+1:]...)
	out, err := d.Marshal()
	if err == nil {
		err = x.DefineDomain(ctx, out)
	}
	if err != nil {
		s.failed(w, n, "remove shared directory", err)
		return
	}
	dd, _ := n.Domain(name)
	s.deviceDone(w, r, n, name, fmt.Sprintf("removed shared directory %q from %s", tag, name), running(dd.State))
}

func (s *Server) hostDevices(ctx context.Context, x hv.ExtDriver) ([]virt.HostDevice, error) {
	raw, err := x.NodeDevices(ctx)
	if err != nil {
		return nil, err
	}
	out := []virt.HostDevice{}
	for _, r := range raw {
		if h, ok := virt.ParseNodeDevice(r); ok {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Address < out[j].Address
	})
	return out, nil
}

func (s *Server) handleHostdevAdd(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var body struct{ ID string }
	if !decode(w, r, &body) {
		return
	}
	devs, err := s.hostDevices(ctx, x)
	if err != nil {
		writeError(w, err)
		return
	}
	for _, h := range devs {
		if h.ID != body.ID {
			continue
		}
		devXML, err := virt.HostdevXML(h)
		if err != nil {
			writeError(w, err)
			return
		}
		pending, err := s.attach(ctx, n, x, name, devXML)
		if err != nil {
			s.failed(w, n, "attach host device", err)
			return
		}
		s.deviceDone(w, r, n, name, fmt.Sprintf("attached %s %s (%s) to %s", h.Vendor, h.Product, h.Address, name), pending)
		return
	}
	writeError(w, fmt.Errorf("%w: host device %q", node.ErrNotFound, body.ID))
}

func (s *Server) handleHostdevRemove(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, id := r.PathValue("name"), r.PathValue("dev")
	pending, err := s.detach(ctx, n, x, name, func(d *libvirtxml.Domain) string { return virt.FindHostdev(d, id) })
	if err != nil {
		s.failed(w, n, "detach host device", err)
		return
	}
	s.deviceDone(w, r, n, name, fmt.Sprintf("detached host device %s from %s", id, name), pending)
}

// ---- snapshots ----

func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	raw, err := x.Snapshots(ctx, r.PathValue("name"))
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	out := []virt.Snapshot{}
	for _, sn := range raw {
		if v, err := virt.ParseSnapshot(sn.XML, sn.Current); err == nil {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSnapshotCreate(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name := r.PathValue("name")
	var spec virt.SnapshotSpec
	if !decode(w, r, &spec) {
		return
	}
	internal := func() error {
		if spec.DiskOnly {
			return errors.New("disk-only")
		}
		sx, err := virt.SnapshotXML(spec, false, "", nil)
		if err != nil {
			return err
		}
		return x.CreateSnapshot(ctx, name, sx)
	}
	err := internal()
	if err != nil && (spec.DiskOnly || strings.Contains(err.Error(), "pflash") || strings.Contains(err.Error(), "nvram") || strings.Contains(err.Error(), "internal snapshot")) {
		// External snapshot: overlay files next to each disk, memory saved
		// beside the first disk when the VM is running.
		dom, lerr := s.loadDomain(ctx, x, name, false)
		if lerr != nil {
			writeError(w, lerr)
			return
		}
		if spec.Name == "" {
			spec.Name = time.Now().UTC().Format("snap-20060102-150405")
		}
		disks := map[string]string{}
		memFile := ""
		for _, d := range virt.Detail(dom).Disks {
			mode := "external"
			if d.Device != "disk" || d.ReadOnly || d.Source == "" {
				mode = "no"
			} else if memFile == "" && d.Type == "file" {
				memFile = path.Join(path.Dir(d.Source), name+"."+spec.Name+".mem")
			}
			disks[d.Target] = mode
		}
		if dd, ok := n.Domain(name); !ok || !running(dd.State) {
			memFile = ""
		}
		var sx string
		if sx, err = virt.SnapshotXML(spec, true, memFile, disks); err == nil {
			err = x.CreateSnapshot(ctx, name, sx)
		}
	}
	if err != nil {
		s.failed(w, n, "snapshot "+name, err)
		return
	}
	s.changed(r, n, name, "created a snapshot of "+name)
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleSnapshotRevert(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, snap := r.PathValue("name"), r.PathValue("snap")
	if err := x.RevertSnapshot(ctx, name, snap); err != nil {
		s.failed(w, n, "revert "+name, err)
		return
	}
	s.changed(r, n, name, fmt.Sprintf("reverted %s to snapshot %s", name, snap))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSnapshotDelete(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	name, snap := r.PathValue("name"), r.PathValue("snap")
	if err := x.DeleteSnapshot(ctx, name, snap); err != nil {
		s.failed(w, n, "delete snapshot", err)
		return
	}
	s.changed(r, n, name, fmt.Sprintf("deleted snapshot %s of %s", snap, name))
	w.WriteHeader(http.StatusNoContent)
}

// ---- create ----

func hostCaps(ctx context.Context, x hv.ExtDriver) (virt.HostCaps, error) {
	raw, err := x.Capabilities(ctx)
	if err != nil {
		return virt.HostCaps{}, err
	}
	hc, err := virt.ParseCaps(raw)
	if err != nil {
		return hc, err
	}
	if dc, err := x.DomainCapabilities(ctx, hc.Arch, hc.DefaultMachine, hc.DomainType); err == nil {
		hc.ApplyDomainCaps(dc)
	}
	return hc, nil
}

func (s *Server) handleCreateOptions(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	hc, err := hostCaps(ctx, x)
	if err != nil {
		writeError(w, err)
		return
	}
	nets, _ := s.listNetworks(ctx, x)
	pools, _ := s.listPools(ctx, x)
	bridges := []string{}
	ifaces := []string{}
	if hi, err := hostInterfaces(ctx, n); err == nil {
		for _, i := range hi {
			switch i.Kind {
			case "bridge":
				bridges = append(bridges, i.Name)
			case "ethernet", "bond", "vlan":
				ifaces = append(ifaces, i.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"caps": hc, "networks": nets, "pools": pools, "bridges": bridges, "interfaces": ifaces,
		"existing": func() []string {
			var out []string
			for _, d := range n.Domains() {
				out = append(out, d.Name)
			}
			return out
		}(),
	})
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	var req virt.CreateRequest
	if !decode(w, r, &req) {
		return
	}
	hostPaths := []string{req.ISO}
	for _, d := range req.Disks {
		switch d.Mode {
		case "existing", "cdrom":
			hostPaths = append(hostPaths, d.Path)
		case "copy":
			if d.Source == "" {
				writeError(w, errors.New("choose the image to copy"))
				return
			}
			hostPaths = append(hostPaths, d.Source)
		}
	}
	if err := checkHostPaths(ctx, r, x, hostPaths...); err != nil {
		forbid(w, err)
		return
	}
	for _, d := range req.Disks {
		if d.Mode == "copy" {
			if err := checkCopySource(ctx, r, x, d.Source); err != nil {
				forbid(w, err)
				return
			}
		}
	}
	if len(req.Filesystem) > 0 && !isAdmin(r) {
		forbid(w, errors.New("only admins may share host directories with a VM"))
		return
	}
	for _, nic := range req.NICs {
		if err := checkNIC(r, nic); err != nil {
			forbid(w, err)
			return
		}
	}
	if req.CPUModel != "" {
		if err := s.nodes.CheckCPUModel(ctx, n.ID(), "", req.Machine, req.CPUModel); err != nil {
			writeError(w, err)
			return
		}
	}
	for i := range req.Disks {
		d := &req.Disks[i]
		if d.Mode == "existing" && d.Path != "" {
			if f := volumeFormat(ctx, x, d.Path); f != "" {
				d.Format = f
			}
		}
		if err := confineDisk(r, d); err != nil {
			forbid(w, err)
			return
		}
	}
	hc, err := hostCaps(ctx, x)
	if err != nil {
		writeError(w, err)
		return
	}
	plan, err := virt.BuildDomain(req, hc)
	if err != nil {
		writeError(w, err)
		return
	}
	if r.URL.Query().Get("dryRun") == "true" {
		writeJSON(w, http.StatusOK, plan)
		return
	}
	if _, exists := n.Domain(req.Name); exists {
		writeError(w, fmt.Errorf("a VM named %q already exists", req.Name))
		return
	}
	var created []virt.NewVolume
	paths := map[string]string{}
	rollback := func() {
		for _, v := range created {
			_ = x.DeleteVolume(context.WithoutCancel(ctx), v.Pool, v.Name)
		}
	}
	for _, v := range plan.Volumes {
		var p string
		var err error
		if v.From != "" {
			p, err = x.CopyVolume(ctx, v.Pool, v.XML, v.From)
		} else {
			p, err = x.CreateVolume(ctx, v.Pool, v.XML)
		}
		if err != nil {
			rollback()
			s.failed(w, n, "create volume "+v.Name, err)
			return
		}
		created = append(created, v)
		paths[v.Pool+"/"+v.Name] = p
		if len(v.Data) > 0 {
			if err := x.UploadVolume(ctx, v.Pool, v.Name, bytes.NewReader(v.Data), uint64(len(v.Data))); err != nil {
				rollback()
				s.failed(w, n, "write "+v.Name, err)
				return
			}
		}
	}
	domXML, err := virt.ResolveVolumes(plan.XML, paths)
	if err == nil {
		err = x.DefineDomain(ctx, domXML)
	}
	if err != nil {
		rollback()
		s.failed(w, n, "create VM "+req.Name, err)
		return
	}
	var warnings []string
	if req.Autostart {
		if err := x.SetAutostart(ctx, req.Name, true); err != nil {
			warnings = append(warnings, "autostart: "+err.Error())
		}
	}
	s.changed(r, n, req.Name, "created VM "+req.Name)
	if req.Start {
		n.Refresh()
		if err := n.DomainAction(ctx, req.Name, "start"); err != nil {
			warnings = append(warnings, "start: "+err.Error())
			s.bus.Log("error", n.ID(), "virtdock", fmt.Sprintf("starting %s failed: %v", req.Name, err))
			s.nodes.RecordFailedAction(n.ID(), "start "+req.Name)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"name": req.Name, "warnings": warnings})
}

// handleClone defines a new VM like an existing one, with new empty disks
// of the same size and format (see virt.CloneDomain). Disks left out of the
// request get the source's pool and a suggested name; with dryRun the plan
// comes back and nothing is created.
func (s *Server) handleClone(w http.ResponseWriter, r *http.Request, ctx context.Context, n *node.Node, x hv.ExtDriver) {
	srcName := r.PathValue("name")
	var req virt.CloneRequest
	if !decode(w, r, &req) {
		return
	}
	dryRun := r.URL.Query().Get("dryRun") == "true"
	if req.Name == "" && dryRun {
		req.Name = srcName + "-clone"
	}
	raw, err := x.DomainXML(ctx, srcName, true)
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	src, err := virt.ParseDomain(raw)
	if err != nil {
		writeError(w, err)
		return
	}
	srcDisks, err := virt.SourceDisks(src)
	if err != nil {
		writeError(w, err)
		return
	}
	given := map[string]virt.CloneDisk{}
	for _, d := range req.Disks {
		given[d.Target] = d
	}
	poolVols := map[string][]hv.VolumeState{}
	volumes := func(pool string) ([]hv.VolumeState, error) {
		if v, ok := poolVols[pool]; ok {
			return v, nil
		}
		v, err := x.Volumes(ctx, pool)
		poolVols[pool] = v
		return v, err
	}
	disks := make([]virt.CloneDisk, 0, len(srcDisks))
	for _, sd := range srcDisks {
		pool, vol := sd.Pool, sd.Volume
		if pool == "" {
			if pool, vol, err = x.VolumeByPath(ctx, sd.Path); err != nil {
				writeError(w, fmt.Errorf("disk %s (%s) is not in a storage pool, so its size is unknown: add its directory as a pool to clone this VM", sd.Target, sd.Path))
				return
			}
		}
		vols, err := volumes(pool)
		if err != nil {
			writeError(w, err)
			return
		}
		cd := virt.CloneDisk{Target: sd.Target, Pool: pool, Format: sd.Format, Source: sd.Path}
		if cd.Source == "" {
			cd.Source = pool + "/" + vol
		}
		for _, v := range vols {
			if v.Name == vol {
				cd.SizeBytes = v.Capacity
			}
		}
		if cd.SizeBytes == 0 {
			writeError(w, fmt.Errorf("disk %s: size of volume %s/%s is unknown", sd.Target, pool, vol))
			return
		}
		cd.Name = virt.SuggestVolumeName(vol, srcName, req.Name, sd.Target, sd.Format)
		if g, ok := given[sd.Target]; ok {
			if g.Pool != "" {
				cd.Pool = g.Pool
			}
			if g.Name != "" {
				cd.Name = g.Name
			}
		}
		if !isAdmin(r) && cd.Format != "raw" && cd.Format != "qcow2" {
			forbid(w, fmt.Errorf("disk %s: only admins may use disk formats other than raw and qcow2", sd.Target))
			return
		}
		disks = append(disks, cd)
	}
	req.Disks = disks
	plan, err := virt.CloneDomain(src, req)
	if err != nil {
		writeError(w, err)
		return
	}
	// src is now the clone's definition.
	if err := checkCloneDomain(r, src); err != nil {
		forbid(w, err)
		return
	}
	var media []string
	if src.Devices != nil {
		for _, d := range src.Devices.Disks {
			if d.Device != "disk" && d.Device != "" && d.Source != nil && d.Source.File != nil {
				media = append(media, d.Source.File.File)
			}
		}
	}
	if err := checkHostPaths(ctx, r, x, media...); err != nil {
		forbid(w, err)
		return
	}
	if _, exists := n.Domain(req.Name); exists {
		writeError(w, fmt.Errorf("a VM named %q already exists", req.Name))
		return
	}
	seen := map[string]bool{}
	for _, v := range plan.Volumes {
		key := v.Pool + "/" + v.Name
		vols, err := volumes(v.Pool)
		if err != nil {
			writeError(w, err)
			return
		}
		taken := seen[key]
		for _, e := range vols {
			taken = taken || e.Name == v.Name
		}
		if taken {
			writeError(w, fmt.Errorf("pool %s already has a volume named %s", v.Pool, v.Name))
			return
		}
		seen[key] = true
	}
	if dryRun {
		writeJSON(w, http.StatusOK, plan)
		return
	}
	var created []virt.NewVolume
	paths := map[string]string{}
	rollback := func() {
		for _, v := range created {
			_ = x.DeleteVolume(context.WithoutCancel(ctx), v.Pool, v.Name)
		}
	}
	for _, v := range plan.Volumes {
		p, err := x.CreateVolume(ctx, v.Pool, v.XML)
		if err != nil {
			rollback()
			s.failed(w, n, "create volume "+v.Name, err)
			return
		}
		created = append(created, v)
		paths[v.Pool+"/"+v.Name] = p
	}
	domXML, err := virt.ResolveVolumes(plan.XML, paths)
	if err == nil {
		err = x.DefineDomain(ctx, domXML)
	}
	if err != nil {
		rollback()
		s.failed(w, n, "clone VM "+srcName, err)
		return
	}
	s.changed(r, n, req.Name, "cloned VM "+srcName+" to "+req.Name)
	var warnings []string
	if req.Start {
		n.Refresh()
		if err := n.DomainAction(ctx, req.Name, "start"); err != nil {
			warnings = append(warnings, "start: "+err.Error())
			s.bus.Log("error", n.ID(), "virtdock", fmt.Sprintf("starting %s failed: %v", req.Name, err))
			s.nodes.RecordFailedAction(n.ID(), "start "+req.Name)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"name": req.Name, "warnings": warnings})
}
