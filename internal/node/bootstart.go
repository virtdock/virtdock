package node

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/notifications"
	"libvirt.org/go/libvirtxml"
)

// Starting what didn't start at boot.
//
// On hosts with one libvirt daemon per driver (Fedora, RHEL), the QEMU
// daemon autostarts VMs at boot before the storage daemon has mounted the
// network pools (NFS) they live on, so those VMs fail and stay off. libvirt
// doesn't try again. When the journal shows such a failure, virtdock waits
// until the storage the VM needs is active (starting pools whose own
// autostart failed), then starts the VM once. Only failures from the last
// bootRetryWindow count, so it's only right after a boot, and a VM someone
// shut down later is never touched.
const (
	bootRetryWindow = 15 * time.Minute
	bootRetryEvery  = 15 * time.Second
	bootStartTries  = 3
)

// bootDriver is what starting at boot needs from a node's libvirt.
type bootDriver interface {
	Domains(ctx context.Context) ([]hv.Domain, error)
	DomainAction(ctx context.Context, name, action string) error
	DomainXML(ctx context.Context, name string, inactive bool) (string, error)
	Pools(ctx context.Context) ([]hv.PoolState, error)
	PoolAction(ctx context.Context, name, action string) error
}

// bootItem is a VM or pool that failed to autostart.
type bootItem struct {
	at     time.Time // when it failed
	noteID string
	tries  int
}

// bootRetry is one node's list of what to start; safe for concurrent use.
type bootRetry struct {
	mu      sync.Mutex
	vms     map[string]*bootItem
	pools   map[string]*bootItem
	running bool
}

// bootEnv is what a round reports to and asks about.
type bootEnv struct {
	node string
	// elsewhere names the node another copy of the VM (by UUID) runs on.
	elsewhere func(uuid string) string
	notes     *notifications.Store
	log       func(level, msg string)
}

// add queues a failed autostart; it reports whether a round loop must be
// started.
func (b *bootRetry) add(in notifications.Input, noteID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.vms == nil {
		b.vms, b.pools = map[string]*bootItem{}, map[string]*bootItem{}
	}
	m := b.vms
	if in.Kind == "pool-autostart" {
		m = b.pools
	}
	if old := m[in.Subject.Name]; old == nil || old.at.Before(in.At) {
		m[in.Subject.Name] = &bootItem{at: in.At, noteID: noteID}
	}
	if b.running {
		return false
	}
	b.running = true
	return true
}

// resume marks the loop running if something is left from before; it
// reports whether a loop must be started.
func (b *bootRetry) resume() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running || len(b.vms)+len(b.pools) == 0 {
		return false
	}
	b.running = true
	return true
}

// stop ends the loop when nothing is left; it reports whether it did.
func (b *bootRetry) stop(force bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if force || len(b.vms)+len(b.pools) == 0 {
		b.running = false
		return true
	}
	return false
}

func (b *bootRetry) snapshot() (vms, pools map[string]bootItem) {
	b.mu.Lock()
	defer b.mu.Unlock()
	vms, pools = map[string]bootItem{}, map[string]bootItem{}
	for k, v := range b.vms {
		vms[k] = *v
	}
	for k, v := range b.pools {
		pools[k] = *v
	}
	return vms, pools
}

func (b *bootRetry) drop(vm, pool string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.vms, vm)
	delete(b.pools, pool)
}

func (b *bootRetry) tried(vm string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if it := b.vms[vm]; it != nil {
		it.tries++
		return it.tries
	}
	return 0
}

// note adds a line to a notification. fixed dismisses it: the problem is
// solved, nobody needs to act any more.
func (e bootEnv) note(id, line string, fixed bool) {
	if e.notes == nil || id == "" {
		return
	}
	if n, ok := e.notes.Get(id); ok {
		e.notes.Update(id, strings.TrimSpace(n.Message+"\n"+line))
	}
	if fixed {
		_, _ = e.notes.Dismiss(id, "virtdock")
	}
}

type bootPool struct {
	name      string
	path      string
	active    bool
	autostart bool
}

// round does one pass; it returns when there's nothing left to do.
func (b *bootRetry) round(ctx context.Context, d bootDriver, env bootEnv, now time.Time) {
	vms, failedPools := b.snapshot()
	if len(vms)+len(failedPools) == 0 {
		return
	}
	states, err := d.Pools(ctx)
	if err != nil {
		return // try again next round
	}
	var pools []bootPool
	for _, p := range states {
		var x libvirtxml.StoragePool
		if x.Unmarshal(p.XML) != nil {
			continue
		}
		bp := bootPool{name: x.Name, active: p.Active, autostart: p.Autostart}
		if x.Target != nil && x.Target.Path != "" {
			bp.path = filepath.Clean(x.Target.Path)
		}
		pools = append(pools, bp)
	}

	// Pools first: the ones whose autostart failed, and the ones a waiting
	// VM needs.
	need := map[string]bool{}
	for name := range failedPools {
		need[name] = true
	}
	vmPools := map[string][]string{}
	for vm := range vms {
		xml, err := d.DomainXML(ctx, vm, true)
		if err != nil {
			continue
		}
		vmPools[vm] = poolsOf(xml, pools)
		for _, p := range vmPools[vm] {
			need[p] = true
		}
	}
	for i, p := range pools {
		if p.active || !p.autostart || !need[p.name] {
			continue
		}
		if err := d.PoolAction(ctx, p.name, "start"); err != nil {
			slog.Debug("starting pool after boot", "node", env.node, "pool", p.name, "err", err)
			continue
		}
		pools[i].active = true
		env.log("info", fmt.Sprintf("started storage pool %s, which didn't start at boot", p.name))
		if it, ok := failedPools[p.name]; ok {
			env.note(it.noteID, "Started by virtdock at "+now.Format("15:04")+".", true)
			b.drop("", p.name)
		}
	}
	for name, it := range failedPools {
		i := slices.IndexFunc(pools, func(p bootPool) bool { return p.name == name })
		switch {
		case i < 0 || !pools[i].autostart:
			b.drop("", name) // removed, or no longer meant to start
		case pools[i].active:
			b.drop("", name) // someone started it
		case now.Sub(it.at) >= bootRetryWindow:
			env.note(it.noteID, fmt.Sprintf("virtdock kept trying to start it for %d minutes, without success.", int(bootRetryWindow.Minutes())), false)
			b.drop("", name)
		}
	}
	if len(vms) == 0 {
		return
	}

	doms, err := d.Domains(ctx)
	if err != nil {
		return
	}
	for vm, it := range vms {
		i := slices.IndexFunc(doms, func(x hv.Domain) bool { return x.Name == vm })
		if i < 0 || !doms[i].Autostart || doms[i].State != "shutoff" {
			// Gone, no longer meant to start, or someone started it.
			b.drop(vm, "")
			continue
		}
		if other := env.elsewhere(doms[i].UUID); other != "" {
			env.note(it.noteID, "It's running on "+other+", so virtdock didn't start it here.", false)
			b.drop(vm, "")
			continue
		}
		var down []string
		for _, p := range vmPools[vm] {
			if j := slices.IndexFunc(pools, func(x bootPool) bool { return x.name == p }); j >= 0 && !pools[j].active {
				down = append(down, p)
			}
		}
		late := now.Sub(it.at) >= bootRetryWindow
		if len(down) > 0 {
			if late {
				env.note(it.noteID, fmt.Sprintf("virtdock waited %d minutes for storage pool %s to become active. Start the VM once its storage is back.",
					int(bootRetryWindow.Minutes()), strings.Join(down, ", ")), false)
				b.drop(vm, "")
			}
			continue
		}
		err := d.DomainAction(ctx, vm, "start")
		if err == nil {
			env.log("info", fmt.Sprintf("started VM %s, which didn't start at boot", vm))
			env.note(it.noteID, "Started by virtdock at "+now.Format("15:04")+", once its storage was ready.", true)
			b.drop(vm, "")
			continue
		}
		if b.tried(vm) >= bootStartTries || late {
			env.note(it.noteID, "virtdock tried to start it again, without success: "+err.Error(), false)
			b.drop(vm, "")
		}
	}
}

// poolsOf names the pools a VM's disks are in: by pool name, or by the
// folder of a file disk.
func poolsOf(domXML string, pools []bootPool) []string {
	var x libvirtxml.Domain
	if x.Unmarshal(domXML) != nil || x.Devices == nil {
		return nil
	}
	var out []string
	add := func(p string) {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, disk := range x.Devices.Disks {
		if disk.Source == nil || disk.Device == "cdrom" || disk.Device == "floppy" {
			continue
		}
		switch {
		case disk.Source.Volume != nil:
			add(disk.Source.Volume.Pool)
		case disk.Source.File != nil && disk.Source.File.File != "":
			add(poolHolding(pools, filepath.Dir(filepath.Clean(disk.Source.File.File))))
		}
	}
	// A shared directory in a pool (an NFS share) is there only once the
	// pool is mounted, too.
	for _, fs := range x.Devices.Filesystems {
		if fs.Source != nil && fs.Source.Mount != nil && fs.Source.Mount.Dir != "" {
			add(poolHolding(pools, filepath.Clean(fs.Source.Mount.Dir)))
		}
	}
	return out
}

// poolHolding is the deepest pool holding dir: a pool on an NFS mount
// inside another pool's folder is the one that matters.
func poolHolding(pools []bootPool, dir string) string {
	best := ""
	for _, p := range pools {
		if p.path != "" && (dir == p.path || strings.HasPrefix(dir, p.path+"/")) && len(p.path) > len(pathOf(pools, best)) {
			best = p.name
		}
	}
	return best
}

func pathOf(pools []bootPool, name string) string {
	for _, p := range pools {
		if p.name == name {
			return p.path
		}
	}
	return ""
}

// autostartRetryOn tells whether virtdock starts this node's VMs that
// failed to autostart.
func (n *Node) autostartRetryOn() bool {
	if n.hooks == nil || !n.hooks.retryAutostart() {
		return false
	}
	c := n.Config()
	return c.AutostartRetry == nil || *c.AutostartRetry
}

// retryAfterBoot queues a failed autostart seen in the journal.
func (n *Node) retryAfterBoot(ctx context.Context, in notifications.Input, noteID string, now time.Time) {
	if !n.autostartRetryOn() || now.Sub(in.At) >= bootRetryWindow {
		return
	}
	if n.boot.add(in, noteID) {
		go n.bootLoop(ctx)
	}
}

// bootLoop runs rounds until nothing is left or the connection ends.
func (n *Node) bootLoop(ctx context.Context) {
	tk := time.NewTicker(bootRetryEvery)
	defer tk.Stop()
	env := bootEnv{
		node:      n.cfg.ID,
		elsewhere: func(uuid string) string { return n.hooks.runningElsewhere(n.cfg.ID, uuid) },
		notes:     n.hooks.store(),
		log:       func(level, msg string) { n.bus.Log(level, n.cfg.ID, "virtdock", msg) },
	}
	for {
		d, err := n.driver()
		var ext hv.ExtDriver
		if err == nil {
			ext, err = hv.Ext(d)
		}
		if err == nil {
			rctx, cancel := context.WithTimeout(ctx, time.Minute)
			n.boot.round(rctx, struct {
				hv.Driver
				hv.ExtDriver
			}{d, ext}, env, time.Now())
			cancel()
			n.Refresh()
		}
		if n.boot.stop(false) {
			return
		}
		select {
		case <-ctx.Done():
			n.boot.stop(true)
			return
		case <-tk.C:
		}
	}
}
