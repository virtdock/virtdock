package hv

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"libvirt.org/go/libvirtxml"
)

// Extended (configuration) API for the mock driver. State is kept as
// libvirt XML documents so the shared internal/virt code paths are
// exercised exactly as with a real host.

type mockNet struct {
	xml               string
	active, autostart bool
}

type mockVol struct {
	name, xml  string
	path       string
	cap, alloc uint64
}

type mockPool struct {
	xml               string
	path              string
	active, autostart bool
	vols              []*mockVol
}

type mockSnap struct {
	xml  string
	name string
}

type mockExt struct {
	nets  map[string]*mockNet
	pools map[string]*mockPool
}

// per-domain extended state lives beside the simulated Domain.
type mockDomExt struct {
	xml string
	// running is the definition of the running VM when it differs from
	// the saved one (xml); "" means they are the same.
	running                    string
	snaps                      []mockSnap
	current                    string
	blkRd, blkWr, netRx, netTx uint64
}

var mockExtState = map[*mockHost]*mockExt{}
var mockDomState = map[*mockDomain]*mockDomExt{}

// ext returns (creating on first use) the host's configuration state.
// Caller holds h.mu.
func (h *mockHost) ext() *mockExt {
	mockMu.Lock()
	defer mockMu.Unlock()
	if e, ok := mockExtState[h]; ok {
		return e
	}
	e := &mockExt{nets: map[string]*mockNet{}, pools: map[string]*mockPool{}}
	e.nets["default"] = &mockNet{active: true, autostart: true, xml: `<network><name>default</name><uuid>9a05da11-e96b-47f3-8253-a3a482e445f5</uuid><forward mode="nat"/><bridge name="virbr0" stp="on" delay="0"/><ip address="192.168.122.1" netmask="255.255.255.0"><dhcp><range start="192.168.122.2" end="192.168.122.254"/></dhcp></ip></network>`}
	e.nets["isolated"] = &mockNet{active: false, autostart: false, xml: `<network><name>isolated</name><uuid>3c1f0c6e-1b0a-4a2b-9b7e-8a1d2c3e4f50</uuid><bridge name="virbr1" stp="on" delay="0"/><ip address="10.10.0.1" prefix="24"/></network>`}
	def := &mockPool{active: true, autostart: true, path: "/var/lib/libvirt/images",
		xml: `<pool type="dir"><name>default</name><uuid>1b2c3d4e-0000-4000-8000-000000000001</uuid><target><path>/var/lib/libvirt/images</path></target></pool>`}
	iso := &mockPool{active: true, autostart: true, path: "/srv/iso",
		xml: `<pool type="dir"><name>iso</name><uuid>1b2c3d4e-0000-4000-8000-000000000002</uuid><target><path>/srv/iso</path></target></pool>`}
	for _, n := range []struct {
		n string
		s uint64
	}{{"debian-13.2.0-amd64-netinst.iso", 754 << 20}, {"ubuntu-24.04.3-live-server-amd64.iso", 3 << 30}, {"Win11_24H2_English_x64.iso", 5800 << 20}, {"virtio-win-0.1.271.iso", 700 << 20}} {
		iso.vols = append(iso.vols, newMockVol(iso.path, n.n, n.s, n.s, "raw"))
	}
	e.pools["default"], e.pools["iso"] = def, iso
	for _, d := range h.domains {
		if _, ok := mockDomState[d]; !ok {
			mockDomState[d] = &mockDomExt{xml: mockDomainXML(d, def)}
		}
	}
	mockExtState[h] = e
	return e
}

func newMockVol(dir, name string, capacity, alloc uint64, format string) *mockVol {
	v := libvirtxml.StorageVolume{Name: name, Capacity: &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: capacity},
		Allocation: &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: alloc},
		Target:     &libvirtxml.StorageVolumeTarget{Path: dir + "/" + name, Format: &libvirtxml.StorageVolumeTargetFormat{Type: format}}}
	x, _ := v.Marshal()
	return &mockVol{name: name, xml: x, path: dir + "/" + name, cap: capacity, alloc: alloc}
}

func mockMAC(seed string) string {
	f := fnv.New32a()
	f.Write([]byte(seed))
	s := f.Sum32()
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", byte(s>>16), byte(s>>8), byte(s)) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
}

// mockDomainXML synthesises a plausible definition for a seeded domain and
// creates its disk volume in the default pool.
func mockDomainXML(d *mockDomain, pool *mockPool) string {
	win := strings.HasPrefix(d.Name, "win")
	disk := d.Name + ".qcow2"
	capacity := uint64(20+rand.IntN(4)*20) << 30 // #nosec G404 G115 -- mock driver: simulated data, not security relevant
	pool.vols = append(pool.vols, newMockVol(pool.path, disk, capacity, capacity/3, "qcow2"))
	bus, model, osid, video := "virtio", "virtio", "http://debian.org/debian/13", "virtio"
	if win {
		bus, model, osid, video = "sata", "e1000e", "http://microsoft.com/win/11", "vga"
	}
	return fmt.Sprintf(`<domain type="kvm"><name>%s</name><uuid>%s</uuid>
<metadata><libosinfo:libosinfo xmlns:libosinfo="http://libosinfo.org/xmlns/libvirt/domain/1.0"><libosinfo:os id="%s"/></libosinfo:libosinfo></metadata>
<memory unit="KiB">%d</memory><currentMemory unit="KiB">%d</currentMemory><vcpu placement="static">%d</vcpu>
<os firmware="efi"><type arch="x86_64" machine="pc-q35-9.2">hvm</type><firmware><feature enabled="%s" name="secure-boot"/></firmware><boot dev="hd"/></os>
<features><acpi/><apic/></features><cpu mode="host-passthrough" check="none" migratable="on"/>
<devices>
<disk type="file" device="disk"><driver name="qemu" type="qcow2" discard="unmap"/><source file="%s/%s"/><target dev="%sa" bus="%s"/></disk>
<disk type="file" device="cdrom"><driver name="qemu" type="raw"/><target dev="sdb" bus="sata"/><readonly/></disk>
<interface type="network"><mac address="%s"/><source network="default"/><model type="%s"/></interface>
<serial type="pty"><target port="0"/></serial><console type="pty"><target type="serial" port="0"/></console>
<channel type="unix"><source mode="bind"/><target type="virtio" name="org.qemu.guest_agent.0"/></channel>
<graphics type="vnc" port="-1" autoport="yes"><listen type="address" address="127.0.0.1"/></graphics>
<video><model type="%s" primary="yes"/></video>
<memballoon model="virtio"/></devices></domain>`,
		d.Name, d.UUID, osid, d.MaxMemoryBytes>>10, d.MemoryBytes>>10, d.VCPUs,
		map[bool]string{true: "yes", false: "no"}[win], pool.path, disk,
		map[string]string{"virtio": "vd", "sata": "sd"}[bus], bus, mockMAC(d.Name), model, video)
}

func (m *mockDriver) dom(name string) (*mockDomain, *mockDomExt, error) {
	m.h.ext()
	d, ok := m.h.domains[name]
	if !ok {
		return nil, nil, fmt.Errorf("domain %q not found", name)
	}
	mockMu.Lock()
	defer mockMu.Unlock()
	x, ok := mockDomState[d]
	if !ok {
		x = &mockDomExt{}
		mockDomState[d] = x
	}
	return d, x, nil
}

func (m *mockDriver) Capabilities(context.Context) (string, error) {
	// alpha runs a newer QEMU than the other mock nodes, like a cluster in
	// the middle of an upgrade: its newest machine type exists only there.
	versions := []string{"8.2", "9.0", "9.1", "9.2"}
	if m.h.name == "alpha" {
		versions = append(versions, "10.0")
	}
	newest := versions[len(versions)-1]
	var b strings.Builder
	for _, v := range versions {
		fmt.Fprintf(&b, `<machine maxCpus="288">pc-q35-%s</machine><machine maxCpus="255">pc-i440fx-%s</machine>`, v, v)
	}
	return `<capabilities><host><cpu><arch>x86_64</arch><model>` + m.cpuModel() + `</model><vendor>AMD</vendor></cpu></host>
<guest><os_type>hvm</os_type><arch name="x86_64"><wordsize>64</wordsize><emulator>/usr/bin/qemu-system-x86_64</emulator>
` + b.String() + `<machine canonical="pc-q35-` + newest + `" maxCpus="288">q35</machine><machine canonical="pc-i440fx-` + newest + `" maxCpus="255">pc</machine>
<domain type="qemu"/><domain type="kvm"/></arch></guest></capabilities>`, nil
}

// cpuModel is the mock host's CPU: gamma has a newer generation than the
// others, so host-passthrough VMs can't live-migrate to or from it.
func (m *mockDriver) cpuModel() string {
	if m.h.name == "gamma" {
		return "EPYC-Milan"
	}
	return "EPYC-Rome"
}

// mockCPUModels are the named models the mock QEMU knows, oldest first.
var mockCPUModels = []string{"qemu64", "Opteron_G1", "Opteron_G2", "Opteron_G3", "Opteron_G4", "Opteron_G5", "EPYC", "EPYC-IBPB", "EPYC-Rome", "EPYC-Milan", "EPYC-Genoa",
	"Nehalem", "SandyBridge", "IvyBridge-IBRS", "Haswell-noTSX-IBRS", "Skylake-Client-IBRS"}

func (m *mockDriver) cpuXML() string {
	own := m.cpuModel()
	var b strings.Builder
	b.WriteString(`<cpu><mode name="host-passthrough" supported="yes"/><mode name="maximum" supported="yes"/>`)
	fmt.Fprintf(&b, `<mode name="host-model" supported="yes"><model fallback="forbid">%s</model><vendor>AMD</vendor><feature policy="require" name="x2apic"/></mode>`, own)
	b.WriteString(`<mode name="custom" supported="yes">`)
	usable := "yes"
	for _, mdl := range mockCPUModels {
		u, vendor := usable, "AMD"
		switch {
		case mdl == "qemu64":
			vendor = "unknown"
		case !strings.HasPrefix(mdl, "EPYC") && !strings.HasPrefix(mdl, "Opteron"):
			u, vendor = "no", "Intel"
		}
		dep := ""
		if mdl == "Opteron_G1" || mdl == "Opteron_G2" || mdl == "Opteron_G3" {
			dep = ` deprecated="yes"`
		}
		fmt.Fprintf(&b, `<model usable="%s" vendor="%s"%s>%s</model>`, u, vendor, dep, mdl)
		if mdl == own {
			usable = "no" // newer than this host
		}
	}
	b.WriteString(`</mode></cpu>`)
	return b.String()
}

func (m *mockDriver) DomainCapabilities(context.Context, string, string, string) (string, error) {
	return `<domainCapabilities><path>/usr/bin/qemu-system-x86_64</path><domain>kvm</domain><machine>pc-q35-9.2</machine><arch>x86_64</arch>
<vcpu max="255"/>` + m.cpuXML() + `<os supported="yes"><enum name="firmware"><value>bios</value><value>efi</value></enum>
<loader supported="yes"><enum name="type"><value>rom</value><value>pflash</value></enum><enum name="secure"><value>no</value><value>yes</value></enum></loader></os>
<devices><graphics supported="yes"><enum name="type"><value>vnc</value><value>spice</value></enum></graphics>
<video supported="yes"><enum name="modelType"><value>vga</value><value>qxl</value><value>virtio</value><value>bochs</value></enum></video>
<filesystem supported="yes"><enum name="driverType"><value>path</value><value>virtiofs</value></enum></filesystem>
<tpm supported="yes"><enum name="model"><value>tpm-tis</value><value>tpm-crb</value></enum><enum name="backendModel"><value>passthrough</value><value>emulator</value></enum></tpm></devices></domainCapabilities>`, nil
}

func (m *mockDriver) Sysinfo(context.Context) (string, error) {
	return `<sysinfo type='smbios'>
<bios><entry name='vendor'>Mockwerk</entry><entry name='version'>1.4.2</entry><entry name='date'>03/14/2025</entry></bios>
<system><entry name='manufacturer'>Mockwerk</entry><entry name='product'>MW-1</entry><entry name='version'>Hypervisor Appliance</entry><entry name='family'>Not Specified</entry><entry name='serial'>MW1-0042</entry></system>
<processor><entry name='socket_destination'>CPU0</entry><entry name='family'>Ryzen 9</entry><entry name='manufacturer'>Advanced Micro Devices, Inc.</entry><entry name='version'>AMD Ryzen 9 7950X 16-Core Processor</entry><entry name='max_speed'>5700 MHz</entry></processor>
<memory_device><entry name='size'>32 GiB</entry><entry name='form_factor'>DIMM</entry><entry name='locator'>DIMM_A1</entry><entry name='bank_locator'>BANK 0</entry><entry name='type'>DDR5</entry><entry name='speed'>4800 MT/s</entry><entry name='manufacturer'>Kingston</entry><entry name='part_number'>KF548C38-32</entry></memory_device>
<memory_device><entry name='size'>32 GiB</entry><entry name='form_factor'>DIMM</entry><entry name='locator'>DIMM_B1</entry><entry name='bank_locator'>BANK 1</entry><entry name='type'>DDR5</entry><entry name='speed'>4800 MT/s</entry><entry name='manufacturer'>Kingston</entry><entry name='part_number'>KF548C38-32</entry></memory_device>
<memory_device><entry name='size'>No Module Installed</entry><entry name='locator'>DIMM_A2</entry></memory_device>
</sysinfo>`, nil
}

func (m *mockDriver) NodeDevices(context.Context) ([]string, error) {
	return []string{
		`<device><name>pci_0000_01_00_0</name><driver><name>vfio-pci</name></driver><capability type="pci"><class>0x030000</class><domain>0</domain><bus>1</bus><slot>0</slot><function>0</function><product id="0x2684">AD102 [GeForce RTX 4090]</product><vendor id="0x10de">NVIDIA Corporation</vendor><iommuGroup number="14"/></capability></device>`,
		`<device><name>pci_0000_01_00_1</name><driver><name>vfio-pci</name></driver><capability type="pci"><class>0x040300</class><domain>0</domain><bus>1</bus><slot>0</slot><function>1</function><product id="0x22ba">AD102 High Definition Audio Controller</product><vendor id="0x10de">NVIDIA Corporation</vendor><iommuGroup number="14"/></capability></device>`,
		`<device><name>pci_0000_03_00_0</name><driver><name>igb</name></driver><capability type="pci"><class>0x020000</class><domain>0</domain><bus>3</bus><slot>0</slot><function>0</function><product id="0x1533">I210 Gigabit Network Connection</product><vendor id="0x8086">Intel Corporation</vendor><iommuGroup number="17"/></capability></device>`,
		`<device><name>pci_0000_00_14_0</name><capability type="pci"><class>0x060400</class><domain>0</domain><bus>0</bus><slot>20</slot><function>0</function><product id="0x1234">PCI bridge</product><vendor id="0x8086">Intel Corporation</vendor></capability></device>`,
		`<device><name>usb_1_4</name><driver><name>usb</name></driver><capability type="usb_device"><bus>1</bus><device>4</device><product id="0x5591">Ultra Fit</product><vendor id="0x0781">SanDisk Corp.</vendor></capability></device>`,
		`<device><name>usb_1_7</name><driver><name>usb</name></driver><capability type="usb_device"><bus>1</bus><device>7</device><product id="0x0030">Zigbee 3.0 USB Dongle</product><vendor id="0x10c4">Silicon Labs</vendor></capability></device>`,
	}, nil
}

// HostInterfaces: gamma has no br0, so VMs bridged there can't move to it.
func (m *mockDriver) HostInterfaces(context.Context) ([]string, error) {
	if m.h.name == "gamma" {
		return []string{"lo", "enp1s0", "virbr0"}, nil
	}
	return []string{"lo", "enp1s0", "br0", "virbr0"}, nil
}

func (m *mockDriver) DomainXML(_ context.Context, name string, inactive bool) (string, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	d, x, err := m.dom(name)
	if err != nil {
		return "", err
	}
	if inactive || (d.State != "running" && d.State != "paused") {
		return x.xml, nil
	}
	cur := x.xml
	if x.running != "" {
		cur = x.running
	}
	// Live XML: add the runtime bits the UI reads (agent state, port).
	dd := &libvirtxml.Domain{}
	if err := dd.Unmarshal(cur); err != nil {
		return cur, nil
	}
	id := 1 + int(fnv32(name)%90)
	dd.ID = &id
	if dd.Devices != nil {
		for i := range dd.Devices.Channels {
			if c := dd.Devices.Channels[i].Target; c != nil && c.VirtIO != nil {
				c.VirtIO.State = "connected"
			}
		}
		for i := range dd.Devices.Graphics {
			if g := dd.Devices.Graphics[i].VNC; g != nil {
				g.Port = 5900 + i
			}
		}
	}
	s, _ := dd.Marshal()
	return s, nil
}

func fnv32(s string) uint32 {
	f := fnv.New32a()
	f.Write([]byte(s))
	return f.Sum32()
}

func (m *mockDriver) DefineDomain(_ context.Context, x string) error {
	dd := &libvirtxml.Domain{}
	if err := dd.Unmarshal(x); err != nil {
		return err
	}
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.ext()
	// Validate volume references like libvirt does.
	if dd.Devices != nil {
		for _, dk := range dd.Devices.Disks {
			if s := dk.Source; s != nil && s.Volume != nil {
				p, ok := e.pools[s.Volume.Pool]
				if !ok || !slices.ContainsFunc(p.vols, func(v *mockVol) bool { return v.name == s.Volume.Volume }) {
					return fmt.Errorf("storage volume '%s/%s' not found", s.Volume.Pool, s.Volume.Volume)
				}
			}
		}
	}
	d, ok := h.domains[dd.Name]
	if !ok {
		if dd.UUID == "" {
			dd.UUID = fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", rand.Uint32(), rand.IntN(65536), rand.IntN(4096), rand.IntN(4096), rand.Uint64()&0xffffffffffff) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
		}
		d = &mockDomain{Domain: Domain{Name: dd.Name, UUID: dd.UUID, State: "shutoff", Persistent: true}, load: 0.2}
		h.domains[dd.Name] = d
	} else {
		dd.UUID = d.UUID
	}
	// Assign MACs like libvirt.
	if dd.Devices != nil {
		for i := range dd.Devices.Interfaces {
			if dd.Devices.Interfaces[i].MAC == nil {
				dd.Devices.Interfaces[i].MAC = &libvirtxml.DomainInterfaceMAC{Address: mockMAC(dd.Name + fmt.Sprint(i, time.Now().UnixNano()))}
			}
		}
	}
	// A running VM keeps what it runs with; the new definition applies at
	// the next start (like libvirt).
	running := d.State == "running" || d.State == "paused"
	if !running {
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
	s, err := dd.Marshal()
	if err != nil {
		return err
	}
	mockMu.Lock()
	st := mockDomState[d]
	if st == nil {
		st = &mockDomExt{}
		mockDomState[d] = st
	}
	if running && st.running == "" {
		st.running = st.xml
	}
	st.xml = s
	if st.running == s {
		st.running = ""
	}
	mockMu.Unlock()
	h.emit(dd.Name, "defined")
	return nil
}

func (m *mockDriver) UndefineDomain(_ context.Context, name string) error {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d, _, err := m.dom(name)
	if err != nil {
		return err
	}
	if d.State == "running" || d.State == "paused" {
		d.Persistent = false
		return nil
	}
	delete(h.domains, name)
	mockMu.Lock()
	delete(mockDomState, d)
	mockMu.Unlock()
	h.emit(name, "undefined")
	return nil
}

func (m *mockDriver) SetAutostart(_ context.Context, name string, on bool) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	d, _, err := m.dom(name)
	if err != nil {
		return err
	}
	d.Autostart = on
	return nil
}

func (m *mockDriver) AllDomainStats(context.Context) ([]DomainStats, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ext()
	out := []DomainStats{}
	for _, d := range h.domains {
		mockMu.Lock()
		x := mockDomState[d]
		mockMu.Unlock()
		if x == nil {
			continue
		}
		st := DomainStats{Name: d.Name, UUID: d.UUID, CPUTime: d.CPUTime}
		if d.State == "running" {
			l := d.load
			x.blkRd += uint64(l * l * 40e6 * rand.Float64()) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
			x.blkWr += uint64(l * 12e6 * rand.Float64())     // #nosec G404 G115 -- mock driver: simulated data, not security relevant
			x.netRx += uint64(l * 8e6 * rand.Float64())      // #nosec G404 G115 -- mock driver: simulated data, not security relevant
			x.netTx += uint64(l * l * 5e6 * rand.Float64())  // #nosec G404 G115 -- mock driver: simulated data, not security relevant
			st.MemCurrent = d.MemoryBytes
			st.MemRSS = uint64(float64(d.MemoryBytes) * (0.4 + l*0.5))
			st.MemAvail = d.MemoryBytes
			st.MemUsable = uint64(float64(d.MemoryBytes) * (0.7 - l*0.4))
		}
		st.BlockRd, st.BlockWr, st.NetRx, st.NetTx = x.blkRd, x.blkWr, x.netRx, x.netTx
		out = append(out, st)
	}
	return out, nil
}

func (m *mockDriver) BlockInfo(_ context.Context, name, target string) (BlockInfo, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	_, x, err := m.dom(name)
	if err != nil {
		return BlockInfo{}, err
	}
	dd := &libvirtxml.Domain{}
	if err := dd.Unmarshal(x.xml); err != nil || dd.Devices == nil {
		return BlockInfo{}, fmt.Errorf("no such disk")
	}
	for _, dk := range dd.Devices.Disks {
		if dk.Target == nil || dk.Target.Dev != target || dk.Source == nil {
			continue
		}
		path := ""
		switch {
		case dk.Source.File != nil:
			path = dk.Source.File.File
		case dk.Source.Volume != nil:
			if p, ok := h.ext().pools[dk.Source.Volume.Pool]; ok {
				path = p.path + "/" + dk.Source.Volume.Volume
			}
		}
		for _, p := range h.ext().pools {
			for _, v := range p.vols {
				if v.path == path {
					return BlockInfo{Capacity: v.cap, Allocation: v.alloc, Physical: v.alloc}, nil
				}
			}
		}
	}
	return BlockInfo{}, fmt.Errorf("disk %s has no backing volume", target)
}

func (m *mockDriver) InterfaceAddresses(_ context.Context, name string) ([]IfAddr, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d, x, err := m.dom(name)
	if err != nil {
		return nil, err
	}
	if d.State != "running" {
		return []IfAddr{}, nil
	}
	dd := &libvirtxml.Domain{}
	if dd.Unmarshal(x.xml) != nil || dd.Devices == nil {
		return []IfAddr{}, nil
	}
	out := []IfAddr{}
	for i, ifc := range dd.Devices.Interfaces {
		if ifc.MAC == nil {
			continue
		}
		mac := strings.ToLower(ifc.MAC.Address)
		n := fnv32(mac)
		out = append(out, IfAddr{Name: fmt.Sprintf("enp%ds0", i+1), MAC: mac,
			Addrs: []string{fmt.Sprintf("192.168.122.%d/24", 2+n%250), fmt.Sprintf("fe80::5054:ff:fe%02x:%04x/64", byte(n>>16), uint16(n))}}) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
	}
	return out, nil
}

// ModifyDevice applies attach/detach/update to the running VM (Live), the
// saved definition (Config) or both, like libvirt; neither flag means the
// running VM if it runs, else the definition.
func (m *mockDriver) ModifyDevice(_ context.Context, name string, op DeviceOp) error {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d, x, err := m.dom(name)
	if err != nil {
		return err
	}
	running := d.State == "running" || d.State == "paused"
	live, cfg := op.Live, op.Config
	if !live && !cfg {
		live, cfg = running, !running
	}
	if live && !running {
		return errors.New("domain is not running")
	}
	cur, saved := x.running, x.xml
	if cur == "" {
		cur = x.xml
	}
	if live {
		if cur, err = modifyDoc(cur, name, op); err != nil {
			return err
		}
	}
	if cfg {
		if saved, err = modifyDoc(saved, name, op); err != nil {
			return err
		}
	}
	x.xml, x.running = saved, ""
	if running && cur != saved {
		x.running = cur
	}
	return nil
}

func modifyDoc(doc, name string, op DeviceOp) (string, error) {
	dd := &libvirtxml.Domain{}
	if err := dd.Unmarshal(doc); err != nil {
		return "", err
	}
	if dd.Devices == nil {
		dd.Devices = &libvirtxml.DomainDeviceList{}
	}
	dev := dd.Devices
	var probe struct{ XMLName xml.Name }
	if err := xml.Unmarshal([]byte(op.XML), &probe); err != nil {
		return "", fmt.Errorf("invalid device xml: %w", err)
	}
	switch probe.XMLName.Local {
	case "disk":
		var v libvirtxml.DomainDisk
		if err := v.Unmarshal(op.XML); err != nil {
			return "", err
		}
		i := slices.IndexFunc(dev.Disks, func(o libvirtxml.DomainDisk) bool {
			return o.Target != nil && v.Target != nil && o.Target.Dev == v.Target.Dev
		})
		if err := applyOp(&dev.Disks, i, v, op.Op, "disk"); err != nil {
			return "", err
		}
	case "interface":
		var v libvirtxml.DomainInterface
		if err := v.Unmarshal(op.XML); err != nil {
			return "", err
		}
		if v.MAC == nil && op.Op == "attach" {
			v.MAC = &libvirtxml.DomainInterfaceMAC{Address: mockMAC(fmt.Sprint(name, time.Now().UnixNano()))}
		}
		i := slices.IndexFunc(dev.Interfaces, func(o libvirtxml.DomainInterface) bool {
			return o.MAC != nil && v.MAC != nil && strings.EqualFold(o.MAC.Address, v.MAC.Address)
		})
		if err := applyOp(&dev.Interfaces, i, v, op.Op, "interface"); err != nil {
			return "", err
		}
	case "filesystem":
		var v libvirtxml.DomainFilesystem
		if err := v.Unmarshal(op.XML); err != nil {
			return "", err
		}
		i := slices.IndexFunc(dev.Filesystems, func(o libvirtxml.DomainFilesystem) bool {
			return o.Target != nil && v.Target != nil && o.Target.Dir == v.Target.Dir
		})
		if err := applyOp(&dev.Filesystems, i, v, op.Op, "filesystem"); err != nil {
			return "", err
		}
	case "hostdev":
		var v libvirtxml.DomainHostdev
		if err := v.Unmarshal(op.XML); err != nil {
			return "", err
		}
		key := func(o libvirtxml.DomainHostdev) string { s, _ := o.Marshal(); return s }
		i := slices.IndexFunc(dev.Hostdevs, func(o libvirtxml.DomainHostdev) bool { return key(o) == key(v) })
		if err := applyOp(&dev.Hostdevs, i, v, op.Op, "host device"); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("mock: unsupported device <%s>", probe.XMLName.Local)
	}
	return dd.Marshal()
}

func applyOp[T any](list *[]T, i int, v T, op, what string) error {
	switch op {
	case "attach":
		if i >= 0 {
			return fmt.Errorf("the %s already exists", what)
		}
		*list = append(*list, v)
	case "detach":
		if i < 0 {
			return fmt.Errorf("%s not found", what)
		}
		*list = slices.Delete(*list, i, i+1)
	case "update":
		if i < 0 {
			return fmt.Errorf("%s not found", what)
		}
		(*list)[i] = v
	default:
		return fmt.Errorf("unknown device op %q", op)
	}
	return nil
}

func (m *mockDriver) Snapshots(_ context.Context, name string) ([]SnapshotState, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	_, x, err := m.dom(name)
	if err != nil {
		return nil, err
	}
	out := []SnapshotState{}
	for _, s := range x.snaps {
		out = append(out, SnapshotState{XML: s.xml, Current: s.name == x.current})
	}
	return out, nil
}

func (m *mockDriver) CreateSnapshot(_ context.Context, name, sx string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	d, x, err := m.dom(name)
	if err != nil {
		return err
	}
	var s libvirtxml.DomainSnapshot
	if err := s.Unmarshal(sx); err != nil {
		return err
	}
	if slices.ContainsFunc(x.snaps, func(o mockSnap) bool { return o.name == s.Name }) {
		return fmt.Errorf("snapshot %q already exists", s.Name)
	}
	s.State = d.State
	s.CreationTime = fmt.Sprint(time.Now().Unix())
	if x.current != "" {
		s.Parent = &libvirtxml.DomainSnapshotParent{Name: x.current}
	}
	if d.State == "running" {
		s.Memory = &libvirtxml.DomainSnapshotMemory{Snapshot: "internal"}
	} else {
		s.Memory = &libvirtxml.DomainSnapshotMemory{Snapshot: "no"}
	}
	out, _ := s.Marshal()
	x.snaps = append(x.snaps, mockSnap{xml: out, name: s.Name})
	x.current = s.Name
	return nil
}

func (m *mockDriver) RevertSnapshot(_ context.Context, name, snap string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	d, x, err := m.dom(name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(x.snaps, func(o mockSnap) bool { return o.name == snap })
	if i < 0 {
		return fmt.Errorf("snapshot %q not found", snap)
	}
	var s libvirtxml.DomainSnapshot
	_ = s.Unmarshal(x.snaps[i].xml)
	if s.State == "running" {
		d.State = "running"
	} else {
		d.State = "shutoff"
	}
	x.current = snap
	m.h.emit(name, "started")
	return nil
}

func (m *mockDriver) DeleteSnapshot(_ context.Context, name, snap string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	_, x, err := m.dom(name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(x.snaps, func(o mockSnap) bool { return o.name == snap })
	if i < 0 {
		return fmt.Errorf("snapshot %q not found", snap)
	}
	x.snaps = slices.Delete(x.snaps, i, i+1)
	if x.current == snap {
		x.current = ""
		if len(x.snaps) > 0 {
			x.current = x.snaps[len(x.snaps)-1].name
		}
	}
	return nil
}

func (m *mockDriver) Networks(context.Context) ([]NetworkState, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	out := []NetworkState{}
	for _, n := range m.h.ext().nets {
		out = append(out, NetworkState{XML: n.xml, Active: n.active, Autostart: n.autostart, Persistent: true})
	}
	return out, nil
}

func (m *mockDriver) DefineNetwork(_ context.Context, x string) error {
	var n libvirtxml.Network
	if err := n.Unmarshal(x); err != nil {
		return err
	}
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	e := m.h.ext()
	if old, ok := e.nets[n.Name]; ok {
		old.xml = x
		return nil
	}
	if n.UUID == "" {
		n.UUID = fmt.Sprintf("%08x-0000-4000-8000-%012x", rand.Uint32(), rand.Uint64()&0xffffffffffff) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
	}
	if n.Bridge != nil && n.Bridge.Name == "" {
		n.Bridge.Name = fmt.Sprintf("virbr%d", len(e.nets))
	}
	s, _ := n.Marshal()
	e.nets[n.Name] = &mockNet{xml: s}
	return nil
}

func (m *mockDriver) NetworkAction(_ context.Context, name, action string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	e := m.h.ext()
	n, ok := e.nets[name]
	if !ok {
		return fmt.Errorf("network %q not found", name)
	}
	switch action {
	case "start":
		n.active = true
	case "stop":
		n.active = false
	case "autostart", "noautostart":
		n.autostart = action == "autostart"
	case "delete":
		if n.active {
			return fmt.Errorf("stop the network before deleting it")
		}
		delete(e.nets, name)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return nil
}

func (m *mockDriver) NetworkLeases(_ context.Context, name string) ([]Lease, error) {
	h := m.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.ext().nets[name]; !ok {
		return nil, fmt.Errorf("network %q not found", name)
	}
	out := []Lease{}
	if name != "default" {
		return out, nil
	}
	for _, d := range h.domains {
		if d.State != "running" {
			continue
		}
		mac := mockMAC(d.Name)
		out = append(out, Lease{MAC: mac, IP: fmt.Sprintf("192.168.122.%d", 2+fnv32(mac)%250), Prefix: 24, Hostname: d.Name, Expiry: time.Now().Add(47 * time.Minute).Unix()})
	}
	return out, nil
}

func (m *mockDriver) Pools(context.Context) ([]PoolState, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	out := []PoolState{}
	for _, p := range m.h.ext().pools {
		var alloc uint64
		for _, v := range p.vols {
			alloc += v.alloc
		}
		capacity := uint64(1800) << 30
		ps := PoolState{XML: p.xml, Active: p.active, Autostart: p.autostart, Persistent: true}
		if p.active {
			ps.Capacity, ps.Allocation, ps.Available = capacity, alloc+(200<<30), capacity-alloc-(200<<30)
		}
		out = append(out, ps)
	}
	return out, nil
}

func (m *mockDriver) DefinePool(_ context.Context, x string, _ bool) error {
	var p libvirtxml.StoragePool
	if err := p.Unmarshal(x); err != nil {
		return err
	}
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	e := m.h.ext()
	if _, ok := e.pools[p.Name]; ok {
		return fmt.Errorf("pool %q already exists", p.Name)
	}
	mp := &mockPool{xml: x, active: true}
	if p.Target != nil {
		mp.path = p.Target.Path
	}
	e.pools[p.Name] = mp
	return nil
}

func (m *mockDriver) PoolAction(_ context.Context, name, action string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	e := m.h.ext()
	p, ok := e.pools[name]
	if !ok {
		return fmt.Errorf("pool %q not found", name)
	}
	switch action {
	case "start":
		p.active = true
	case "stop":
		p.active = false
	case "refresh":
	case "autostart", "noautostart":
		p.autostart = action == "autostart"
	case "delete":
		if p.active {
			return fmt.Errorf("stop the pool before deleting it")
		}
		delete(e.pools, name)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return nil
}

func (m *mockDriver) Volumes(_ context.Context, pool string) ([]VolumeState, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	p, ok := m.h.ext().pools[pool]
	if !ok {
		return nil, fmt.Errorf("pool %q not found", pool)
	}
	if !p.active {
		return nil, fmt.Errorf("pool %q is not active", pool)
	}
	out := []VolumeState{}
	for _, v := range p.vols {
		out = append(out, VolumeState{Name: v.name, Path: v.path, Capacity: v.cap, Allocation: v.alloc, XML: v.xml})
	}
	return out, nil
}

func (m *mockDriver) CreateVolume(_ context.Context, pool, x string) (string, error) {
	var v libvirtxml.StorageVolume
	if err := v.Unmarshal(x); err != nil {
		return "", err
	}
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	p, ok := m.h.ext().pools[pool]
	if !ok || !p.active {
		return "", fmt.Errorf("pool %q is not available", pool)
	}
	if slices.ContainsFunc(p.vols, func(o *mockVol) bool { return o.name == v.Name }) {
		return "", fmt.Errorf("storage volume %q already exists", v.Name)
	}
	var capacity uint64
	if v.Capacity != nil {
		capacity = v.Capacity.Value
	}
	format := "raw"
	if v.Target != nil && v.Target.Format != nil {
		format = v.Target.Format.Type
	}
	nv := newMockVol(p.path, v.Name, capacity, 200<<10, format)
	p.vols = append(p.vols, nv)
	return nv.path, nil
}

func (m *mockDriver) CopyVolume(ctx context.Context, pool, x, from string) (string, error) {
	var v libvirtxml.StorageVolume
	if err := v.Unmarshal(x); err != nil {
		return "", err
	}
	m.h.mu.Lock()
	var src *mockVol
	for _, p := range m.h.ext().pools {
		for _, o := range p.vols {
			if o.path == from {
				src = o
			}
		}
	}
	m.h.mu.Unlock()
	if src == nil {
		return "", fmt.Errorf("no storage volume with path %s", from)
	}
	if v.Capacity == nil || v.Capacity.Value < src.cap {
		v.Capacity = &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: src.cap}
	}
	nx, err := v.Marshal()
	if err != nil {
		return "", err
	}
	return m.CreateVolume(ctx, pool, nx)
}

func (m *mockDriver) DeleteVolume(_ context.Context, pool, name string) error {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	p, ok := m.h.ext().pools[pool]
	if !ok {
		return fmt.Errorf("pool %q not found", pool)
	}
	i := slices.IndexFunc(p.vols, func(o *mockVol) bool { return o.name == name })
	if i < 0 {
		return fmt.Errorf("volume %q not found", name)
	}
	p.vols = slices.Delete(p.vols, i, i+1)
	return nil
}

// UploadVolume reads the whole stream (the mock keeps no data) and
// records the size, like libvirt's refresh after an upload.
func (m *mockDriver) UploadVolume(ctx context.Context, pool, name string, r io.Reader, length uint64) error {
	var head [4]byte
	n, err := io.ReadFull(r, head[:])
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return err
	}
	buf := make([]byte, 256<<10)
	total := uint64(n) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, err := r.Read(buf)
		total += uint64(k) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if length > 0 && total != length {
		return fmt.Errorf("stream ended after %d of %d bytes", total, length)
	}
	format := "raw"
	if string(head[:n]) == "QFI\xfb" {
		format = "qcow2"
	}
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	p, ok := m.h.ext().pools[pool]
	if !ok {
		return fmt.Errorf("pool %q not found", pool)
	}
	for i, v := range p.vols {
		if v.name == name {
			p.vols[i] = newMockVol(p.path, name, total, total, format)
			return nil
		}
	}
	return fmt.Errorf("volume %q not found", name)
}

func (m *mockDriver) VolumeByPath(_ context.Context, path string) (string, string, error) {
	m.h.mu.Lock()
	defer m.h.mu.Unlock()
	for pn, p := range m.h.ext().pools {
		for _, v := range p.vols {
			if v.path == path {
				return pn, v.name, nil
			}
		}
	}
	return "", "", fmt.Errorf("no volume with path %s", path)
}
