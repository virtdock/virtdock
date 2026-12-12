package hv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/digitalocean/go-libvirt"

	"github.com/virtdock/virtdock/internal/transport"
)

type libvirtDriver struct {
	l *libvirt.Libvirt
	// go-libvirt is safe for concurrent use, but serialising calls keeps the
	// load on remote daemons predictable.
	mu sync.Mutex
}

type dialer struct {
	ctx context.Context
	t   transport.Transport
}

func (d dialer) Dial() (net.Conn, error) { return d.t.DialLibvirt(d.ctx) }

func connectLibvirt(ctx context.Context, t transport.Transport) (Driver, error) {
	l := libvirt.NewWithDialer(dialer{ctx: context.WithoutCancel(ctx), t: t})
	errc := make(chan error, 1)
	go func() { errc <- l.ConnectToURI(libvirt.QEMUSystem) }()
	select {
	case err := <-errc:
		if err != nil {
			return nil, fmt.Errorf("libvirt connect: %w", err)
		}
	case <-ctx.Done():
		go func() {
			if <-errc == nil {
				l.Disconnect()
			}
		}()
		return nil, ctx.Err()
	}
	return &libvirtDriver{l: l}, nil
}

func (d *libvirtDriver) Disconnected() <-chan struct{} { return d.l.Disconnected() }
func (d *libvirtDriver) Close() error                  { return d.l.Disconnect() }

func versionString(v uint64) string {
	return fmt.Sprintf("%d.%d.%d", v/1000000, (v/1000)%1000, v%1000)
}

func (d *libvirtDriver) Info(context.Context) (HostInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var hi HostInfo
	model, mem, cpus, mhz, _, sockets, cores, threads, err := d.l.NodeGetInfo()
	if err != nil {
		return hi, err
	}
	b := make([]byte, 0, len(model))
	for _, c := range model {
		if c == 0 {
			break
		}
		b = append(b, byte(c)) // #nosec G115 -- reinterprets a C char, wrapping is intended
	}
	hi.Model = string(bytes.TrimSpace(b))
	hi.MemoryBytes = mem * 1024
	hi.CPUs, hi.MHz = int(cpus), int(mhz)
	hi.Sockets, hi.Cores, hi.Threads = int(sockets), int(cores), int(threads)
	if hi.Hostname, err = d.l.ConnectGetHostname(); err != nil {
		return hi, err
	}
	if hi.Hypervisor, err = d.l.ConnectGetType(); err != nil {
		return hi, err
	}
	if v, err := d.l.ConnectGetVersion(); err == nil {
		hi.HypervisorVersion = versionString(v)
	}
	if v, err := d.l.ConnectGetLibVersion(); err == nil {
		hi.LibvirtVersion = versionString(v)
	}
	return hi, nil
}

func (d *libvirtDriver) Sample(context.Context) (HostSample, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var s HostSample
	// First call with nparams=0 to learn the number of parameters.
	_, n, err := d.l.NodeGetCPUStats(-1, 0, 0)
	if err != nil {
		return s, err
	}
	cpu, _, err := d.l.NodeGetCPUStats(-1, n, 0)
	if err != nil {
		return s, err
	}
	for _, p := range cpu {
		switch p.Field {
		case "user":
			s.CPUUser = p.Value
		case "kernel":
			s.CPUKernel = p.Value
		case "idle":
			s.CPUIdle = p.Value
		case "iowait":
			s.CPUIOWait = p.Value
		}
	}
	_, n, err = d.l.NodeGetMemoryStats(0, -1, 0)
	if err != nil {
		return s, err
	}
	mem, _, err := d.l.NodeGetMemoryStats(n, -1, 0)
	if err != nil {
		return s, err
	}
	for _, p := range mem {
		v := p.Value * 1024 // KiB
		switch p.Field {
		case "total":
			s.MemTotal = v
		case "free":
			s.MemFree = v
		case "buffers":
			s.MemBuffers = v
		case "cached":
			s.MemCached = v
		}
	}
	return s, nil
}

func uuidString(u libvirt.UUID) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

func (d *libvirtDriver) Domains(context.Context) ([]Domain, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	doms, _, err := d.l.ConnectListAllDomains(1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Domain, 0, len(doms))
	for _, dom := range doms {
		state, maxMem, mem, vcpus, cpuTime, err := d.l.DomainGetInfo(dom)
		if err != nil {
			continue // domain may have vanished between list and info
		}
		x := Domain{
			Name: dom.Name, UUID: uuidString(dom.UUID), ID: int(dom.ID),
			State: stateName(int(state)), VCPUs: int(vcpus),
			MemoryBytes: mem * 1024, MaxMemoryBytes: maxMem * 1024, CPUTime: cpuTime,
		}
		if p, err := d.l.DomainIsPersistent(dom); err == nil {
			x.Persistent = p == 1
		}
		if a, err := d.l.DomainGetAutostart(dom); err == nil {
			x.Autostart = a == 1
		}
		out = append(out, x)
	}
	return out, nil
}

func (d *libvirtDriver) DomainAction(_ context.Context, name, action string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		return d.l.DomainCreate(dom)
	case "shutdown":
		return d.l.DomainShutdown(dom)
	case "reboot":
		return d.l.DomainReboot(dom, libvirt.DomainRebootDefault)
	case "forceoff":
		return d.l.DomainDestroy(dom)
	case "suspend":
		return d.l.DomainSuspend(dom)
	case "resume":
		return d.l.DomainResume(dom)
	}
	return fmt.Errorf("unknown action %q", action)
}

// Migrate performs a peer-to-peer migration: the source libvirtd connects to
// opts.DestURI itself, so the source host must be able to reach (and
// authenticate to) the destination host.
func (d *libvirtDriver) Migrate(ctx context.Context, name string, opts MigrateOptions) error {
	d.mu.Lock()
	dom, err := d.l.DomainLookupByName(name)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.mu.Lock()
	state, _, err := d.l.DomainGetState(dom, 0)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	active := libvirt.DomainState(state) != libvirt.DomainShutoff && libvirt.DomainState(state) != libvirt.DomainCrashed
	flags := libvirt.MigratePeer2peer
	switch {
	case opts.ColdCopy:
		if active {
			return errors.New("the VM is running; migrate it live instead")
		}
		if opts.CopyStorage == "" {
			return errors.New("moving a shut-off VM with its disks needs copy storage")
		}
		// Start it paused so libvirt can mirror the disks; the guest doesn't run.
		d.mu.Lock()
		_, err = d.l.DomainCreateWithFlags(dom, uint32(libvirt.DomainStartPaused))
		d.mu.Unlock()
		if err != nil {
			return fmt.Errorf("start paused for the copy: %w", err)
		}
		flags |= libvirt.MigratePersistDest
	case !active:
		// An inactive domain is moved by copying its definition only, which
		// libvirt calls offline migration; it must be persistent on the target.
		if opts.CopyStorage != "" {
			return errors.New("storage can only be copied while the VM is running; start it or use shared storage")
		}
		flags |= libvirt.MigrateOffline | libvirt.MigratePersistDest
	case opts.Live:
		flags |= libvirt.MigrateLive
	}
	if opts.Persistent {
		flags |= libvirt.MigratePersistDest
	}
	switch opts.CopyStorage {
	case "all":
		flags |= libvirt.MigrateNonSharedDisk
	case "inc":
		flags |= libvirt.MigrateNonSharedInc
	}
	if opts.UndefineSource {
		flags |= libvirt.MigrateUndefineSource
	}
	params, err := d.migrateXML(ctx, dom, active || opts.ColdCopy, flags&libvirt.MigratePersistDest != 0, opts)
	if err != nil {
		if opts.ColdCopy {
			d.mu.Lock()
			_ = d.l.DomainDestroy(dom)
			d.mu.Unlock()
		}
		return err
	}
	// Not holding d.mu: migrations can take minutes.
	stop := d.watchMigration(ctx, dom, opts.Progress)
	_, err = d.l.DomainMigratePerform3Params(dom, libvirt.OptString{opts.DestURI}, params, nil, flags)
	stop()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w (%w)", ctx.Err(), err)
	}
	if err != nil && opts.ColdCopy {
		// Back to how it was: shut off on the source, disks untouched.
		d.mu.Lock()
		if derr := d.l.DomainDestroy(dom); derr != nil {
			err = fmt.Errorf("%w (and turning it off again on the source failed: %w; it's paused there)", err, derr)
		}
		d.mu.Unlock()
	}
	return err
}

// migrateXML returns migration parameters with the domain's XML adapted to
// the target: minus security labels it can't use (StripSecLabels) and
// firmware paths it doesn't have (AdaptFirmware). None when nothing needs
// changing.
func (d *libvirtDriver) migrateXML(ctx context.Context, dom libvirt.Domain, running, persist bool, opts MigrateOptions) ([]libvirt.TypedParam, error) {
	if opts.DestSecModels == nil && opts.DestFirmware == nil && len(opts.DiskMoves) == 0 && len(opts.CopyDisks) == 0 {
		return nil, nil
	}
	// The target's firmware, looked up once (outside d.mu: it asks the target).
	var firmware []string
	if opts.DestFirmware != nil {
		d.mu.Lock()
		x, err := d.l.DomainGetXMLDesc(dom, libvirt.DomainXMLInactive)
		d.mu.Unlock()
		if err != nil {
			return nil, err
		}
		if info, err := DomainOS(x); err == nil && info.AutoFirmware && info.Loader != "" {
			firmware = opts.DestFirmware(ctx, info.Arch, info.Machine)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var params []libvirt.TypedParam
	add := func(field string, flags libvirt.DomainXMLFlags) error {
		x, err := d.l.DomainGetXMLDesc(dom, flags|libvirt.DomainXMLSecure|libvirt.DomainXMLMigratable)
		if err != nil {
			return err
		}
		changed := false
		if opts.DestSecModels != nil {
			var c bool
			if x, c, err = StripSecLabels(x, opts.DestSecModels); err != nil {
				return fmt.Errorf("adapting the XML to the target's security driver: %w", err)
			}
			changed = changed || c
		}
		if firmware != nil {
			var c bool
			if x, c, err = AdaptFirmware(x, firmware); err != nil {
				return fmt.Errorf("adapting the XML to the target's firmware: %w", err)
			}
			changed = changed || c
		}
		if len(opts.DiskMoves) > 0 {
			var c bool
			if x, c, err = RewriteDisks(x, opts.DiskMoves); err != nil {
				return fmt.Errorf("pointing the disks at their new place: %w", err)
			}
			changed = changed || c
		}
		if changed {
			params = append(params, libvirt.TypedParam{Field: field, Value: *libvirt.NewTypedParamValueString(x)})
		}
		return nil
	}
	if running {
		if err := add(libvirt.MigrateParamDestXML, 0); err != nil {
			return nil, err
		}
	} else if err := add(libvirt.MigrateParamDestXML, libvirt.DomainXMLInactive); err != nil {
		return nil, err
	}
	if persist && running {
		if p, err := d.l.DomainIsPersistent(dom); err == nil && p == 1 {
			if err := add(libvirt.MigrateParamPersistXML, libvirt.DomainXMLInactive); err != nil {
				return nil, err
			}
		}
	}
	// One parameter per disk: libvirt reads migrate_disks as a list.
	for _, dev := range opts.CopyDisks {
		params = append(params, libvirt.TypedParam{Field: libvirt.MigrateParamMigrateDisks, Value: *libvirt.NewTypedParamValueString(dev)})
	}
	return params, nil
}

func (d *libvirtDriver) Events(ctx context.Context) (<-chan Event, error) {
	in, err := d.l.LifecycleEvents(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan Event)
	go func() {
		defer close(out)
		// Drain so go-libvirt's forwarding goroutine never blocks on exit.
		defer func() {
			go func() {
				for range in {
				}
			}()
		}()
		for ev := range in {
			name, ok := eventNames[int(ev.Event)]
			if !ok {
				name = fmt.Sprintf("event-%d", ev.Event)
			}
			detail := ""
			if libvirt.DomainEventType(ev.Event) == libvirt.DomainEventCrashed ||
				libvirt.DomainEventType(ev.Event) == libvirt.DomainEventStopped && libvirt.DomainEventStoppedDetailType(ev.Detail) == libvirt.DomainEventStoppedCrashed {
				detail = "crashed"
			}
			select {
			case out <- Event{Domain: ev.Dom.Name, Type: name, Detail: detail}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// watchMigration reports a running migration's progress about once a
// second, and aborts it when ctx ends (e.g. the job is cancelled). The
// returned function stops watching; call it once the migration returned.
func (d *libvirtDriver) watchMigration(ctx context.Context, dom libvirt.Domain, progress func(MigrateProgress)) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				// Ends the migration call with an error; the VM keeps
				// running on the source.
				_ = d.l.DomainAbortJob(dom)
				<-done
				return
			case <-tk.C:
				if progress == nil {
					continue
				}
				if _, params, err := d.l.DomainGetJobStats(dom, 0); err == nil {
					if p, ok := migrateProgress(params); ok {
						progress(p)
					}
				}
			}
		}
	})
	return func() {
		close(done)
		wg.Wait()
	}
}

// migrateProgress reads libvirt's job statistics; ok is false before the
// migration has started sending.
func migrateProgress(params []libvirt.TypedParam) (MigrateProgress, bool) {
	v := map[string]uint64{}
	for _, p := range params {
		switch n := p.Value.I.(type) {
		case uint64:
			v[p.Field] = n
		case int64:
			if n > 0 {
				v[p.Field] = uint64(n)
			}
		case uint32:
			v[p.Field] = uint64(n)
		case int32:
			if n > 0 {
				v[p.Field] = uint64(n)
			}
		}
	}
	p := MigrateProgress{
		DataDone: v["data_processed"], DataRemaining: v["data_remaining"],
		DiskDone: v["disk_processed"], DiskTotal: v["disk_total"],
		MemDone: v["memory_processed"], MemRemaining: v["memory_remaining"],
		MemPass:   v["memory_iteration"],
		Speed:     v["memory_bps"] + v["disk_bps"],
		DirtyRate: v["memory_dirty_rate"] * max(v["memory_page_size"], 4096),
	}
	return p, p.DataDone+p.DataRemaining > 0
}
