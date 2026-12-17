package hv

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/digitalocean/go-libvirt"
	"libvirt.org/go/libvirtxml"
)

// Extended (configuration management) API for the libvirt driver.

func (d *libvirtDriver) lock() func() {
	d.mu.Lock()
	return d.mu.Unlock
}

func (d *libvirtDriver) Capabilities(context.Context) (string, error) {
	defer d.lock()()
	return d.l.ConnectGetCapabilities()
}

func opt(s string) libvirt.OptString {
	if s == "" {
		return nil
	}
	return libvirt.OptString{s}
}

func (d *libvirtDriver) DomainCapabilities(_ context.Context, arch, machine, virtType string) (string, error) {
	defer d.lock()()
	return d.l.ConnectGetDomainCapabilities(nil, opt(arch), opt(machine), opt(virtType), 0)
}

func (d *libvirtDriver) Sysinfo(context.Context) (string, error) {
	defer d.lock()()
	return d.l.ConnectGetSysinfo(0)
}

func (d *libvirtDriver) NodeDevices(context.Context) ([]string, error) {
	defer d.lock()()
	devs, _, err := d.l.ConnectListAllNodeDevices(1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(devs))
	for _, nd := range devs {
		if !strings.HasPrefix(nd.Name, "pci_") && !strings.HasPrefix(nd.Name, "usb_") {
			continue
		}
		if x, err := d.l.NodeDeviceGetXMLDesc(nd.Name, 0); err == nil {
			out = append(out, x)
		}
	}
	return out, nil
}

func (d *libvirtDriver) HostInterfaces(context.Context) ([]string, error) {
	defer d.lock()()
	devs, _, err := d.l.ConnectListAllNodeDevices(1, 0)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, nd := range devs {
		if !strings.HasPrefix(nd.Name, "net_") {
			continue
		}
		x, err := d.l.NodeDeviceGetXMLDesc(nd.Name, 0)
		if err != nil {
			continue
		}
		if name := netDeviceInterface(x); name != "" {
			out = append(out, name)
		}
	}
	// The device list leaves out virtual interfaces that existed before the
	// node-device daemon started, such as a bridge set up at boot (br0 on
	// Fedora); libvirt's interface list has them.
	if ifs, _, err := d.l.ConnectListAllInterfaces(1, 0); err == nil {
		for _, i := range ifs {
			if !slices.Contains(out, i.Name) {
				out = append(out, i.Name)
			}
		}
	}
	return out, nil
}

// netDeviceInterface returns the interface name of a net node device
// (<capability type='net'><interface>br0</interface>).
func netDeviceInterface(devXML string) string {
	var dev struct {
		Caps []struct {
			Type      string `xml:"type,attr"`
			Interface string `xml:"interface"`
		} `xml:"capability"`
	}
	if xml.Unmarshal([]byte(devXML), &dev) != nil {
		return ""
	}
	for _, c := range dev.Caps {
		if c.Type == "net" {
			return strings.TrimSpace(c.Interface)
		}
	}
	return ""
}

func (d *libvirtDriver) DomainXML(_ context.Context, name string, inactive bool) (string, error) {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return "", err
	}
	var flags libvirt.DomainXMLFlags
	if inactive {
		flags = libvirt.DomainXMLInactive
	}
	return d.l.DomainGetXMLDesc(dom, flags)
}

func (d *libvirtDriver) DefineDomain(_ context.Context, xml string) error {
	defer d.lock()()
	_, err := d.l.DomainDefineXMLFlags(xml, 0)
	return err
}

func (d *libvirtDriver) UndefineDomain(_ context.Context, name string) error {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return err
	}
	flags := libvirt.DomainUndefineManagedSave | libvirt.DomainUndefineSnapshotsMetadata |
		libvirt.DomainUndefineNvram | libvirt.DomainUndefineCheckpointsMetadata | libvirt.DomainUndefineTpm
	if err := d.l.DomainUndefineFlags(dom, flags); err != nil {
		// Older libvirt rejects unknown flags (e.g. TPM): retry without it.
		return d.l.DomainUndefineFlags(dom, flags&^libvirt.DomainUndefineTpm)
	}
	return nil
}

func (d *libvirtDriver) SetAutostart(_ context.Context, name string, on bool) error {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return err
	}
	v := int32(0)
	if on {
		v = 1
	}
	return d.l.DomainSetAutostart(dom, v)
}

func paramU64(v libvirt.TypedParamValue) uint64 {
	switch x := v.I.(type) {
	case int32:
		return uint64(max(x, 0))
	case uint32:
		return uint64(x)
	case int64:
		return uint64(max(x, 0))
	case uint64:
		return x
	case float64:
		return uint64(x)
	}
	return 0
}

func (d *libvirtDriver) AllDomainStats(context.Context) ([]DomainStats, error) {
	defer d.lock()()
	types := libvirt.DomainStatsState | libvirt.DomainStatsCPUTotal | libvirt.DomainStatsBalloon |
		libvirt.DomainStatsInterface | libvirt.DomainStatsBlock
	recs, err := d.l.ConnectGetAllDomainStats(nil, uint32(types), 0)
	if err != nil {
		return nil, err
	}
	out := make([]DomainStats, 0, len(recs))
	for _, r := range recs {
		s := DomainStats{Name: r.Dom.Name, UUID: uuidString(r.Dom.UUID)}
		for _, p := range r.Params {
			v := paramU64(p.Value)
			f := p.Field
			switch {
			case f == "cpu.time":
				s.CPUTime = v
			case f == "balloon.current":
				s.MemCurrent = v * 1024
			case f == "balloon.rss":
				s.MemRSS = v * 1024
			case f == "balloon.usable":
				s.MemUsable = v * 1024
			case f == "balloon.available":
				s.MemAvail = v * 1024
			case strings.HasPrefix(f, "block.") && strings.HasSuffix(f, ".rd.bytes"):
				s.BlockRd += v
			case strings.HasPrefix(f, "block.") && strings.HasSuffix(f, ".wr.bytes"):
				s.BlockWr += v
			case strings.HasPrefix(f, "net.") && strings.HasSuffix(f, ".rx.bytes"):
				s.NetRx += v
			case strings.HasPrefix(f, "net.") && strings.HasSuffix(f, ".tx.bytes"):
				s.NetTx += v
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *libvirtDriver) BlockInfo(_ context.Context, name, target string) (BlockInfo, error) {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return BlockInfo{}, err
	}
	a, c, p, err := d.l.DomainGetBlockInfo(dom, target, 0)
	return BlockInfo{Capacity: c, Allocation: a, Physical: p}, err
}

func (d *libvirtDriver) InterfaceAddresses(_ context.Context, name string) ([]IfAddr, error) {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return nil, err
	}
	// The guest agent knows every address; DHCP leases cover NAT networks
	// without an agent; ARP is a last resort for bridged guests.
	var ifs []libvirt.DomainInterface
	for _, src := range []libvirt.DomainInterfaceAddressesSource{
		libvirt.DomainInterfaceAddressesSrcAgent, libvirt.DomainInterfaceAddressesSrcLease, libvirt.DomainInterfaceAddressesSrcArp,
	} {
		ifs, err = d.l.DomainInterfaceAddresses(dom, uint32(src), 0) // #nosec G115 -- small non-negative libvirt enum
		if err == nil && len(ifs) > 0 {
			break
		}
	}
	out := make([]IfAddr, 0, len(ifs))
	for _, i := range ifs {
		a := IfAddr{Name: i.Name}
		if len(i.Hwaddr) > 0 {
			a.MAC = i.Hwaddr[0]
		}
		for _, ip := range i.Addrs {
			a.Addrs = append(a.Addrs, fmt.Sprintf("%s/%d", ip.Addr, ip.Prefix))
		}
		out = append(out, a)
	}
	return out, nil
}

func (d *libvirtDriver) ModifyDevice(_ context.Context, name string, op DeviceOp) error {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return err
	}
	var flags libvirt.DomainDeviceModifyFlags
	if op.Live {
		flags |= libvirt.DomainDeviceModifyLive
	}
	if op.Config {
		flags |= libvirt.DomainDeviceModifyConfig
	}
	switch op.Op {
	case "attach":
		return d.l.DomainAttachDeviceFlags(dom, op.XML, uint32(flags))
	case "detach":
		return d.l.DomainDetachDeviceFlags(dom, op.XML, uint32(flags))
	case "update":
		return d.l.DomainUpdateDeviceFlags(dom, op.XML, flags)
	}
	return fmt.Errorf("unknown device op %q", op.Op)
}

func (d *libvirtDriver) Snapshots(_ context.Context, name string) ([]SnapshotState, error) {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return nil, err
	}
	snaps, _, err := d.l.DomainListAllSnapshots(dom, 1, 0)
	if err != nil {
		return nil, err
	}
	current := ""
	if has, err := d.l.DomainHasCurrentSnapshot(dom, 0); err == nil && has == 1 {
		if c, err := d.l.DomainSnapshotCurrent(dom, 0); err == nil {
			current = c.Name
		}
	}
	out := make([]SnapshotState, 0, len(snaps))
	for _, s := range snaps {
		x, err := d.l.DomainSnapshotGetXMLDesc(s, 0)
		if err != nil {
			continue
		}
		out = append(out, SnapshotState{XML: x, Current: s.Name == current})
	}
	return out, nil
}

func (d *libvirtDriver) CreateSnapshot(_ context.Context, name, xml string) error {
	defer d.lock()()
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return err
	}
	_, err = d.l.DomainSnapshotCreateXML(dom, xml, 0)
	return err
}

func (d *libvirtDriver) snapshot(name, snap string) (libvirt.DomainSnapshot, error) {
	dom, err := d.l.DomainLookupByName(name)
	if err != nil {
		return libvirt.DomainSnapshot{}, err
	}
	return d.l.DomainSnapshotLookupByName(dom, snap, 0)
}

func (d *libvirtDriver) RevertSnapshot(_ context.Context, name, snap string) error {
	defer d.lock()()
	s, err := d.snapshot(name, snap)
	if err != nil {
		return err
	}
	return d.l.DomainRevertToSnapshot(s, 0)
}

func (d *libvirtDriver) DeleteSnapshot(_ context.Context, name, snap string) error {
	defer d.lock()()
	s, err := d.snapshot(name, snap)
	if err != nil {
		return err
	}
	return d.l.DomainSnapshotDelete(s, 0)
}

func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func (d *libvirtDriver) Networks(context.Context) ([]NetworkState, error) {
	defer d.lock()()
	nets, _, err := d.l.ConnectListAllNetworks(1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]NetworkState, 0, len(nets))
	for _, n := range nets {
		x, err := d.l.NetworkGetXMLDesc(n, 0)
		if err != nil {
			continue
		}
		s := NetworkState{XML: x}
		if v, err := d.l.NetworkIsActive(n); err == nil {
			s.Active = v == 1
		}
		if v, err := d.l.NetworkGetAutostart(n); err == nil {
			s.Autostart = v == 1
		}
		if v, err := d.l.NetworkIsPersistent(n); err == nil {
			s.Persistent = v == 1
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *libvirtDriver) DefineNetwork(_ context.Context, xml string) error {
	defer d.lock()()
	_, err := d.l.NetworkDefineXML(xml)
	return err
}

func (d *libvirtDriver) NetworkAction(_ context.Context, name, action string) error {
	defer d.lock()()
	n, err := d.l.NetworkLookupByName(name)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		return d.l.NetworkCreate(n)
	case "stop":
		return d.l.NetworkDestroy(n)
	case "delete":
		if a, _ := d.l.NetworkIsActive(n); a == 1 {
			if err := d.l.NetworkDestroy(n); err != nil {
				return err
			}
		}
		return d.l.NetworkUndefine(n)
	case "autostart", "noautostart":
		return d.l.NetworkSetAutostart(n, b2i(action == "autostart"))
	}
	return fmt.Errorf("unknown network action %q", action)
}

func (d *libvirtDriver) NetworkLeases(_ context.Context, name string) ([]Lease, error) {
	defer d.lock()()
	n, err := d.l.NetworkLookupByName(name)
	if err != nil {
		return nil, err
	}
	ls, _, err := d.l.NetworkGetDhcpLeases(n, nil, 1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Lease, 0, len(ls))
	for _, l := range ls {
		x := Lease{IP: l.Ipaddr, Prefix: int(l.Prefix), Expiry: l.Expirytime}
		if len(l.Mac) > 0 {
			x.MAC = l.Mac[0]
		}
		if len(l.Hostname) > 0 {
			x.Hostname = l.Hostname[0]
		}
		out = append(out, x)
	}
	return out, nil
}

func (d *libvirtDriver) Pools(context.Context) ([]PoolState, error) {
	defer d.lock()()
	pools, _, err := d.l.ConnectListAllStoragePools(1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]PoolState, 0, len(pools))
	for _, p := range pools {
		x, err := d.l.StoragePoolGetXMLDesc(p, 0)
		if err != nil {
			continue
		}
		s := PoolState{XML: x, Persistent: true}
		if st, c, a, av, err := d.l.StoragePoolGetInfo(p); err == nil {
			s.Active = st == uint8(libvirt.StoragePoolRunning)
			s.Capacity, s.Allocation, s.Available = c, a, av
		}
		if v, err := d.l.StoragePoolGetAutostart(p); err == nil {
			s.Autostart = v == 1
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *libvirtDriver) DefinePool(_ context.Context, xml string, build bool) error {
	defer d.lock()()
	p, err := d.l.StoragePoolDefineXML(xml, 0)
	if err != nil {
		return err
	}
	if build {
		if err := d.l.StoragePoolBuild(p, 0); err != nil {
			return fmt.Errorf("pool defined, but build failed: %w", err)
		}
	}
	if err := d.l.StoragePoolCreate(p, 0); err != nil {
		return fmt.Errorf("pool defined, but could not be started: %w", err)
	}
	return d.l.StoragePoolSetAutostart(p, 1)
}

func (d *libvirtDriver) PoolAction(_ context.Context, name, action string) error {
	defer d.lock()()
	p, err := d.l.StoragePoolLookupByName(name)
	if err != nil {
		return err
	}
	switch action {
	case "start":
		return d.l.StoragePoolCreate(p, 0)
	case "stop":
		return d.l.StoragePoolDestroy(p)
	case "refresh":
		return d.l.StoragePoolRefresh(p, 0)
	case "delete":
		if st, _, _, _, err := d.l.StoragePoolGetInfo(p); err == nil && st == uint8(libvirt.StoragePoolRunning) {
			if err := d.l.StoragePoolDestroy(p); err != nil {
				return err
			}
		}
		return d.l.StoragePoolUndefine(p)
	case "autostart", "noautostart":
		return d.l.StoragePoolSetAutostart(p, b2i(action == "autostart"))
	}
	return fmt.Errorf("unknown pool action %q", action)
}

func (d *libvirtDriver) Volumes(_ context.Context, pool string) ([]VolumeState, error) {
	defer d.lock()()
	p, err := d.l.StoragePoolLookupByName(pool)
	if err != nil {
		return nil, err
	}
	vols, _, err := d.l.StoragePoolListAllVolumes(p, 1, 0)
	if err != nil {
		return nil, err
	}
	out := make([]VolumeState, 0, len(vols))
	for _, v := range vols {
		s := VolumeState{Name: v.Name, Path: v.Key}
		if t, c, a, err := d.l.StorageVolGetInfo(v); err == nil {
			s.Type, s.Capacity, s.Allocation = int(t), c, a
		}
		if path, err := d.l.StorageVolGetPath(v); err == nil {
			s.Path = path
		}
		if x, err := d.l.StorageVolGetXMLDesc(v, 0); err == nil {
			s.XML = x
		}
		out = append(out, s)
	}
	return out, nil
}

func (d *libvirtDriver) CreateVolume(_ context.Context, pool, xml string) (string, error) {
	defer d.lock()()
	p, err := d.l.StoragePoolLookupByName(pool)
	if err != nil {
		return "", err
	}
	v, err := d.l.StorageVolCreateXML(p, xml, 0)
	if err != nil {
		return "", err
	}
	return d.l.StorageVolGetPath(v)
}

func (d *libvirtDriver) CopyVolume(ctx context.Context, pool, xml, from string) (string, error) {
	var want libvirtxml.StorageVolume
	if err := want.Unmarshal(xml); err != nil {
		return "", err
	}
	d.mu.Lock()
	p, err := d.l.StoragePoolLookupByName(pool)
	var src libvirt.StorageVol
	if err == nil {
		src, err = d.l.StorageVolLookupByPath(from)
	}
	d.mu.Unlock()
	if err != nil {
		return "", err
	}
	// Not holding d.mu: copying an image takes a while and must not block
	// polling. go-libvirt multiplexes calls on the connection.
	v, err := d.l.StorageVolCreateXMLFrom(p, xml, src, 0)
	if err != nil {
		return "", err
	}
	defer d.lock()()
	if want.Capacity != nil {
		size := want.Capacity.Value * unitBytes(want.Capacity.Unit)
		if _, capacity, _, err := d.l.StorageVolGetInfo(v); err == nil && capacity < size {
			if err := d.l.StorageVolResize(v, size, 0); err != nil {
				_ = d.l.StorageVolDelete(v, libvirt.StorageVolDeleteNormal)
				return "", fmt.Errorf("growing the copy to %d bytes: %w", size, err)
			}
		}
	}
	return d.l.StorageVolGetPath(v)
}

// unitBytes is the size of a libvirt capacity unit; "" and "bytes" are 1.
func unitBytes(u string) uint64 {
	switch strings.ToLower(u) {
	case "", "b", "bytes":
		return 1
	case "k", "kib":
		return 1 << 10
	case "kb":
		return 1000
	case "m", "mib":
		return 1 << 20
	case "mb":
		return 1000 * 1000
	case "g", "gib":
		return 1 << 30
	case "gb":
		return 1000 * 1000 * 1000
	case "t", "tib":
		return 1 << 40
	case "tb":
		return 1000 * 1000 * 1000 * 1000
	}
	return 1
}

func (d *libvirtDriver) DeleteVolume(_ context.Context, pool, name string) error {
	defer d.lock()()
	p, err := d.l.StoragePoolLookupByName(pool)
	if err != nil {
		return err
	}
	v, err := d.l.StorageVolLookupByName(p, name)
	if err != nil {
		return err
	}
	return d.l.StorageVolDelete(v, libvirt.StorageVolDeleteNormal)
}

func (d *libvirtDriver) UploadVolume(ctx context.Context, pool, name string, r io.Reader, length uint64) error {
	d.mu.Lock()
	p, err := d.l.StoragePoolLookupByName(pool)
	var v libvirt.StorageVol
	if err == nil {
		v, err = d.l.StorageVolLookupByName(p, name)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	// Not holding d.mu: an upload can take a long time and must not block
	// polling. go-libvirt multiplexes calls on the connection. Cancelling
	// ctx makes the reader fail, which aborts the stream.
	return d.l.StorageVolUpload(v, ctxReader{ctx, r}, 0, length, 0)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (d *libvirtDriver) VolumeByPath(_ context.Context, path string) (string, string, error) {
	defer d.lock()()
	v, err := d.l.StorageVolLookupByPath(path)
	if err != nil {
		return "", "", err
	}
	return v.Pool, v.Name, nil
}
