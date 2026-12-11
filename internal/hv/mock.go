package hv

import (
	"libvirt.org/go/libvirtxml"

	"context"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"strings"
	"sync"
	"time"
)

// The mock driver simulates libvirt hosts. Hosts with the same name share
// state, so migrations between mock nodes move VMs for real.

type mockDomain struct {
	Domain
	load float64 // simulated utilisation 0..1
}

type mockHost struct {
	mu      sync.Mutex
	name    string
	cpus    int
	mem     uint64
	cpuT    [4]uint64 // user kernel idle iowait
	used    float64   // memory fraction
	last    time.Time
	domains map[string]*mockDomain
	subs    map[chan Event]struct{}
}

var (
	mockMu    sync.Mutex
	mockHosts = map[string]*mockHost{}
)

func getMockHost(name string) *mockHost {
	mockMu.Lock()
	defer mockMu.Unlock()
	if h, ok := mockHosts[name]; ok {
		return h
	}
	f := fnv.New32a()
	f.Write([]byte(name))
	seed := f.Sum32()
	r := rand.New(rand.NewPCG(uint64(seed), 7)) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
	h := &mockHost{
		name: name, cpus: 8 << r.IntN(3), mem: uint64(32<<r.IntN(3)) << 30,
		used: 0.3 + r.Float64()*0.3, last: time.Now(),
		domains: map[string]*mockDomain{}, subs: map[chan Event]struct{}{},
	}
	names := []string{"web", "db", "cache", "ci-runner", "k3s", "dns", "vault", "grafana", "nas", "win11"}
	n := 3 + r.IntN(5)
	for i := 0; i < n; i++ {
		dn := fmt.Sprintf("%s-%02d", names[r.IntN(len(names))], r.IntN(100))
		state := "running"
		if r.IntN(4) == 0 {
			state = "shutoff"
		}
		d := &mockDomain{Domain: Domain{
			Name: dn, UUID: fmt.Sprintf("%08x-0000-4000-8000-%012x", seed, i),
			State: state, VCPUs: 1 << r.IntN(3), MaxMemoryBytes: uint64(1<<r.IntN(4)) << 30,
			Persistent: true, Autostart: r.IntN(2) == 0,
		}, load: r.Float64() * 0.8}
		d.MemoryBytes = d.MaxMemoryBytes
		h.domains[dn] = d
	}
	mockHosts[name] = h
	return h
}

// tick advances the simulation to now.
func (h *mockHost) tick() {
	now := time.Now()
	dt := now.Sub(h.last).Nanoseconds() * int64(h.cpus)
	h.last = now
	busy := 0.05
	for _, d := range h.domains {
		if d.State == "running" {
			d.load = clamp(d.load+(rand.Float64()-0.5)*0.15, 0.02, 0.98) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
			d.CPUTime += uint64(float64(dt/int64(h.cpus)) * d.load * float64(d.VCPUs))
			busy += d.load * float64(d.VCPUs) / float64(h.cpus)
		}
	}
	busy = clamp(busy, 0, 0.99)
	h.cpuT[0] += uint64(float64(dt) * busy * 0.7)
	h.cpuT[1] += uint64(float64(dt) * busy * 0.25)
	h.cpuT[3] += uint64(float64(dt) * busy * 0.05)
	h.cpuT[2] += uint64(float64(dt) * (1 - busy))
	h.used = clamp(h.used+(rand.Float64()-0.5)*0.02, 0.15, 0.95) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (h *mockHost) emit(dom, typ string) {
	for ch := range h.subs {
		select {
		case ch <- Event{Domain: dom, Type: typ}:
		default:
		}
	}
}

type mockDriver struct {
	h      *mockHost
	closed chan struct{}
	once   sync.Once
}

func newMock(name string) Driver {
	return &mockDriver{h: getMockHost(name), closed: make(chan struct{})}
}

func (m *mockDriver) Disconnected() <-chan struct{} { return m.closed }
func (m *mockDriver) Close() error {
	m.once.Do(func() { close(m.closed) })
	return nil
}

func (m *mockDriver) Info(context.Context) (HostInfo, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	return HostInfo{
		Hostname: h.name + ".mock", Model: "x86_64", Hypervisor: "QEMU",
		HypervisorVersion: "9.2.0", LibvirtVersion: "11.0.0",
		CPUs: h.cpus, MHz: 3400, Sockets: 1, Cores: h.cpus / 2, Threads: 2, MemoryBytes: h.mem,
	}, nil
}

func (m *mockDriver) Sample(context.Context) (HostSample, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tick()
	free := uint64(float64(h.mem) * (1 - h.used))
	return HostSample{
		CPUUser: h.cpuT[0], CPUKernel: h.cpuT[1], CPUIdle: h.cpuT[2], CPUIOWait: h.cpuT[3],
		MemTotal: h.mem, MemFree: free * 6 / 10, MemCached: free * 3 / 10, MemBuffers: free / 10,
	}, nil
}

func (m *mockDriver) Domains(context.Context) ([]Domain, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Domain, 0, len(h.domains))
	for _, d := range h.domains {
		out = append(out, d.Domain)
	}
	return out, nil
}

func (m *mockDriver) DomainAction(_ context.Context, name, action string) error {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.domains[name]
	if !ok {
		return fmt.Errorf("domain %q not found", name)
	}
	want := map[string]struct{ from, to, event string }{
		"start":    {"shutoff", "running", "started"},
		"shutdown": {"running", "shutoff", "shutdown"},
		"forceoff": {"", "shutoff", "stopped"},
		"suspend":  {"running", "paused", "suspended"},
		"resume":   {"paused", "running", "resumed"},
		"reboot":   {"running", "running", "started"},
	}[action]
	if want.to == "" {
		return fmt.Errorf("unknown action %q", action)
	}
	if want.from != "" && d.State != want.from {
		return fmt.Errorf("domain is %s, expected %s", d.State, want.from)
	}
	d.State = want.to
	if want.to == "shutoff" || action == "start" {
		// The next run uses the saved definition.
		mockMu.Lock()
		if x := mockDomState[d]; x != nil && x.running != "" {
			x.running = ""
			applyMockSizes(d, x.xml)
		}
		mockMu.Unlock()
	}
	h.emit(name, want.event)
	return nil
}

// applyMockSizes copies vCPUs and memory of a definition to the list entry.
func applyMockSizes(d *mockDomain, doc string) {
	dd := &libvirtxml.Domain{}
	if dd.Unmarshal(doc) != nil {
		return
	}
	if dd.VCPU != nil {
		d.VCPUs = int(dd.VCPU.Value)
		if dd.VCPU.Current > 0 {
			d.VCPUs = int(dd.VCPU.Current)
		}
	}
	if dd.Memory != nil {
		d.MaxMemoryBytes = uint64(dd.Memory.Value) << 10
		d.MemoryBytes = d.MaxMemoryBytes
	}
	if dd.CurrentMemory != nil {
		d.MemoryBytes = uint64(dd.CurrentMemory.Value) << 10
	}
}

func (m *mockDriver) Migrate(ctx context.Context, name string, opts MigrateOptions) error {
	dest, ok := strings.CutPrefix(opts.DestURI, "mock://")
	if !ok {
		return fmt.Errorf("mock nodes can only migrate to other mock nodes")
	}
	src, dst := m.h, getMockHost(dest)
	if src == dst {
		return fmt.Errorf("source and destination are the same host")
	}
	src.mu.Lock()
	d, ok := src.domains[name]
	if ok && d.State != "running" && opts.Live {
		src.mu.Unlock()
		return fmt.Errorf("live migration requires a running domain")
	}
	if ok && opts.ColdCopy {
		if d.State != "shutoff" && d.State != "crashed" {
			src.mu.Unlock()
			return fmt.Errorf("the VM is running; migrate it live instead")
		}
		if opts.CopyStorage == "" {
			src.mu.Unlock()
			return fmt.Errorf("moving a shut-off VM with its disks needs copy storage")
		}
		d.State = "paused" // like libvirt: started paused, arrives paused
	}
	src.mu.Unlock()
	if !ok {
		return fmt.Errorf("domain %q not found", name)
	}
	if err := mockMigrateCopy(ctx, d.MaxMemoryBytes, opts); err != nil {
		return err
	}
	src.mu.Lock()
	delete(src.domains, name)
	src.emit(name, "stopped")
	src.mu.Unlock()
	dst.mu.Lock()
	d.Autostart = false // libvirt doesn't migrate the autostart flag
	dst.domains[name] = d
	dst.emit(name, "started")
	dst.mu.Unlock()
	return nil
}

func (m *mockDriver) Events(ctx context.Context) (<-chan Event, error) {
	h := m.h
	in := make(chan Event, 16)
	h.mu.Lock()
	h.subs[in] = struct{}{}
	h.mu.Unlock()
	out := make(chan Event)
	go func() {
		defer close(out)
		defer func() {
			h.mu.Lock()
			delete(h.subs, in)
			h.mu.Unlock()
		}()
		for {
			select {
			case ev := <-in:
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			case <-m.closed:
				return
			}
		}
	}()
	return out, nil
}

// mockMigrateCopy pretends to copy a VM in about four seconds, reporting
// progress like libvirt does: disks first (when copied), then memory in two
// passes, the second only resending what the guest changed meanwhile.
func mockMigrateCopy(ctx context.Context, mem uint64, opts MigrateOptions) error {
	var disk uint64
	if opts.CopyStorage != "" {
		disk = 20 << 30
	}
	mem = max(mem, 1<<30)
	redo := mem / 8 // changed during the first pass
	const steps = 8
	for i := 1; i <= steps; i++ {
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
		if opts.Progress == nil {
			continue
		}
		f := float64(i) / steps
		p := MigrateProgress{DiskTotal: disk, Speed: 110 << 20, DirtyRate: 8 << 20, MemPass: 1}
		total := float64(disk + mem + redo)
		sent := uint64(total * f)
		p.DiskDone = min(sent, disk)
		p.MemDone = sent - p.DiskDone
		if p.MemDone > mem {
			p.MemPass = 2
		}
		p.MemRemaining = mem + redo - p.MemDone
		p.DataDone, p.DataRemaining = sent, uint64(total)-sent
		opts.Progress(p)
	}
	return nil
}
