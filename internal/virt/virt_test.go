package virt

import (
	"strings"
	"testing"

	"github.com/virtdock/virtdock/internal/cloudinit"
	"libvirt.org/go/libvirtxml"
)

var x86 = HostCaps{Arch: "x86_64", DomainType: "kvm", DefaultMachine: "q35", MaxVCPUs: 255, Firmwares: []string{"bios", "efi"}, SecureBoot: true, TPM: true}

func TestBuildDomainWindows(t *testing.T) {
	plan, err := BuildDomain(CreateRequest{
		Name: "win11", OSFamily: "windows", OSInfo: "http://microsoft.com/win/11",
		Firmware: "efi", SecureBoot: true, TPM: true, VCPUs: 4, MemoryBytes: 8 << 30,
		Install: "iso", ISO: "/srv/iso/win.iso",
		Disks:    []DiskSpec{{Mode: "new", Pool: "default", SizeBytes: 64 << 30}},
		NICs:     []NICSpec{{Type: "bridge", Source: "br0"}},
		Graphics: "spice",
	}, x86)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<os firmware="efi">`, `name="secure-boot"`, `<smm state="on">`, `<hyperv mode="custom">`,
		`offset="localtime"`, `<model type="e1000e">`, `bus="sata"`, `<tpm model="tpm-crb">`,
		`<graphics type="spice"`, `<model type="qxl"`, `<boot dev="cdrom">`, `libosinfo:os id="http://microsoft.com/win/11"`,
	} {
		if !strings.Contains(plan.XML, want) {
			t.Errorf("missing %s in\n%s", want, plan.XML)
		}
	}
	if len(plan.Volumes) != 1 || plan.Volumes[0].Name != "win11.qcow2" {
		t.Errorf("volumes = %+v", plan.Volumes)
	}
	// The ISO is sda, so the new SATA disk must not collide with it.
	if strings.Count(plan.XML, `dev="sda"`) != 1 || !strings.Contains(plan.XML, `dev="sdb"`) {
		t.Errorf("disk targets collide:\n%s", plan.XML)
	}
}

func TestBuildDomainValidation(t *testing.T) {
	base := CreateRequest{Name: "ok", VCPUs: 1, MemoryBytes: 1 << 30, Graphics: "vnc"}
	cases := map[string]func(*CreateRequest){
		"bad name":     func(r *CreateRequest) { r.Name = "../x" },
		"no cpu":       func(r *CreateRequest) { r.VCPUs = 0 },
		"tiny memory":  func(r *CreateRequest) { r.MemoryBytes = 1 << 20 },
		"sb bios":      func(r *CreateRequest) { r.Firmware = "bios"; r.SecureBoot = true },
		"iso missing":  func(r *CreateRequest) { r.Install = "iso" },
		"pxe w/o nic":  func(r *CreateRequest) { r.Install = "pxe" },
		"no pool":      func(r *CreateRequest) { r.Disks = []DiskSpec{{Mode: "new", SizeBytes: 1}} },
		"bad mac":      func(r *CreateRequest) { r.NICs = []NICSpec{{Source: "default", MAC: "zz"}} },
		"too many cpu": func(r *CreateRequest) { r.VCPUs = 999 },
	}
	for name, mod := range cases {
		r := base
		mod(&r)
		if _, err := BuildDomain(r, x86); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := BuildDomain(base, x86); err != nil {
		t.Errorf("base request: %v", err)
	}
}

func TestSettingsAndRestart(t *testing.T) {
	plan, err := BuildDomain(CreateRequest{Name: "vm", VCPUs: 2, MemoryBytes: 2 << 30, Graphics: "vnc", OSFamily: "linux"}, x86)
	if err != nil {
		t.Fatal(err)
	}
	live, _ := ParseDomain(plan.XML)
	cfg, _ := ParseDomain(plan.XML)
	v, m := 4, uint64(4<<30)
	if err := ApplySettings(cfg, Settings{VCPUs: &v, MemoryBytes: &m}); err != nil {
		t.Fatal(err)
	}
	if d := Detail(cfg); d.VCPUs != 4 || d.MemoryBytes != 4<<30 {
		t.Errorf("settings not applied: %+v", d)
	}
	if !NeedsRestart(live, cfg) {
		t.Error("expected pending restart")
	}
	one := 1
	bad := 0
	if ApplySettings(cfg, Settings{VCPUs: &bad}) == nil || ApplySettings(cfg, Settings{VCPUs: &one}) != nil {
		t.Error("vcpu validation")
	}
}

func TestNetworkXML(t *testing.T) {
	x, err := NetworkXML(NetworkSpec{Name: "lab", Mode: "nat", IPv4: "192.168.50.1/24", DHCP: true})
	if err != nil {
		t.Fatal(err)
	}
	n, err := ParseNetwork(x)
	if err != nil || n.IPv4 != "192.168.50.1/24" || n.DHCPStart != "192.168.50.2" || n.DHCPEnd != "192.168.50.254" || n.Mode != "nat" {
		t.Errorf("round trip: %+v %v\n%s", n, err, x)
	}
	if _, err := NetworkXML(NetworkSpec{Name: "x", Mode: "nat", IPv4: "10.0.0.1/24", DHCP: true, DHCPStart: "10.0.1.2", DHCPEnd: "10.0.1.9"}); err == nil {
		t.Error("expected out-of-subnet DHCP error")
	}
}

func TestNodeDevice(t *testing.T) {
	h, ok := ParseNodeDevice(`<device><name>pci_0000_01_00_0</name><capability type="pci"><class>0x030000</class><domain>0</domain><bus>1</bus><slot>0</slot><function>0</function><product id="0x2684">GPU</product><vendor id="0x10de">NVIDIA</vendor><iommuGroup number="14"/></capability></device>`)
	if !ok || h.Address != "0000:01:00.0" || h.IOMMUGroup != 14 {
		t.Fatalf("%+v", h)
	}
	x, err := HostdevXML(h)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := ParseDomain(`<domain><name>a</name><devices>` + x + `</devices></domain>`)
	if FindHostdev(d, HostdevID(h)) == "" {
		t.Errorf("attached device not found by id %s", HostdevID(h))
	}
}

func TestBootFirst(t *testing.T) {
	d, _ := ParseDomain(`<domain><name>a</name><os><type>hvm</type><boot dev="cdrom"/><boot dev="hd"/></os><devices>
<disk type="file" device="disk"><source file="/a.qcow2"/><target dev="vda" bus="virtio"/></disk>
<disk type="file" device="cdrom"><source file="/x.iso"/><target dev="sda" bus="sata"/></disk>
<disk type="file" device="disk"><source file="/stick.img"/><target dev="sdb" bus="usb"/></disk>
<interface type="network"><mac address="52:54:00:00:00:01"/><source network="default"/></interface>
</devices></domain>`)
	if err := BootFirst(d, "sdb"); err != nil {
		t.Fatal(err)
	}
	got := map[string]uint{}
	for _, x := range d.Devices.Disks {
		if x.Boot != nil {
			got[x.Target.Dev] = x.Boot.Order
		}
	}
	// stick first, then the old order: cdrom, then disks (minus the stick).
	if got["sdb"] != 1 || got["sda"] != 2 || got["vda"] != 3 || d.Devices.Interfaces[0].Boot != nil || len(d.OS.BootDevices) != 0 {
		t.Errorf("order = %v, nic %v, os %v", got, d.Devices.Interfaces[0].Boot, d.OS.BootDevices)
	}
	// Again on a per-device domain: vda moves to the front, the rest shift.
	if err := BootFirst(d, "vda"); err != nil {
		t.Fatal(err)
	}
	for _, x := range d.Devices.Disks {
		want := map[string]uint{"vda": 1, "sdb": 2, "sda": 3}[x.Target.Dev]
		if x.Boot == nil || x.Boot.Order != want {
			t.Errorf("%s: %+v, want %d", x.Target.Dev, x.Boot, want)
		}
	}
	if BootFirst(d, "nope") == nil {
		t.Error("expected error for unknown target")
	}
}

func TestDiskSelfContained(t *testing.T) {
	d, err := DiskDevice(DiskSpec{Mode: "existing", Path: "/pool/a.qcow2", Format: "qcow2", Target: "vda", SelfContained: true})
	if err != nil {
		t.Fatal(err)
	}
	x, _ := d.Marshal()
	if !strings.Contains(x, "<backingStore></backingStore>") {
		t.Fatalf("no empty backingStore:\n%s", x)
	}
	d, _ = DiskDevice(DiskSpec{Mode: "existing", Path: "/pool/a.qcow2", Format: "qcow2", Target: "vda"})
	if x, _ := d.Marshal(); strings.Contains(x, "backingStore") {
		t.Fatalf("admin disk got a backingStore:\n%s", x)
	}
}

func TestOSNameMetadata(t *testing.T) {
	plan, err := BuildDomain(CreateRequest{
		Name: "deb", OSFamily: "linux", OSInfo: "http://libosinfo.org/linux/2024", OSName: `Debian & "friends"`,
		VCPUs: 1, MemoryBytes: 1 << 30, Graphics: "vnc", Install: "none",
	}, x86)
	if err != nil {
		t.Fatal(err)
	}
	var d libvirtxml.Domain
	if err := d.Unmarshal(plan.XML); err != nil {
		t.Fatal(err)
	}
	if got := Detail(&d); got.OSInfo != "http://libosinfo.org/linux/2024" || got.OSName != `Debian & "friends"` {
		t.Errorf("osinfo=%q osName=%q", got.OSInfo, got.OSName)
	}

	// libvirt may serialise the element with another prefix; domains made
	// by other tools have no virtdock element at all.
	for meta, want := range map[string]string{
		`<vd:os xmlns:vd="` + virtdockNS + `" name="Alpine"/>`:                                                                              "Alpine",
		`<libosinfo:libosinfo xmlns:libosinfo="http://libosinfo.org/xmlns/libvirt/domain/1.0"><libosinfo:os id="x"/></libosinfo:libosinfo>`: "",
		`<other:os xmlns:other="urn:x" name="Nope"/>`:                                                                                       "",
	} {
		if got := metadataOSName(meta); got != want {
			t.Errorf("metadataOSName(%s) = %q, want %q", meta, got, want)
		}
	}
}

func TestPendingChanges(t *testing.T) {
	plan, err := BuildDomain(CreateRequest{Name: "vm", VCPUs: 2, MemoryBytes: 2 << 30, Graphics: "vnc", OSFamily: "linux"}, x86)
	if err != nil {
		t.Fatal(err)
	}
	live, _ := ParseDomain(plan.XML)
	cfg, _ := ParseDomain(plan.XML)
	if c := PendingChanges(live, cfg); len(c) != 0 {
		t.Fatalf("same definition: %q", c)
	}
	cfg.OS.Type.Machine = "pc-q35-10.0"
	cfg.Memory.Value, cfg.Memory.Unit = 4, "GiB"
	disk := func(f string) libvirtxml.DomainDisk {
		return libvirtxml.DomainDisk{
			Device: "disk",
			Source: &libvirtxml.DomainDiskSource{File: &libvirtxml.DomainDiskSourceFile{File: f}},
			Target: &libvirtxml.DomainDiskTarget{Dev: "vdb", Bus: "virtio"},
		}
	}
	live.Devices.Disks = append(live.Devices.Disks, disk("/old.qcow2"))
	cfg.Devices.Disks = append(cfg.Devices.Disks, disk("/new.qcow2"))
	cfg.Devices.Interfaces = append(cfg.Devices.Interfaces, libvirtxml.DomainInterface{
		MAC:    &libvirtxml.DomainInterfaceMAC{Address: "52:54:00:00:00:02"},
		Source: &libvirtxml.DomainInterfaceSource{Network: &libvirtxml.DomainInterfaceSourceNetwork{Network: "lab"}},
	})
	got := strings.Join(PendingChanges(live, cfg), "\n")
	for _, want := range []string{
		"Machine type: " + live.OS.Type.Machine + " → pc-q35-10.0",
		"Max. memory: 2 GiB → 4 GiB",
		"Disk vdb: /old.qcow2 → /new.qcow2",
		"Network interface 52:54:00:00:00:02 lab added",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if !NeedsRestart(live, cfg) {
		t.Error("NeedsRestart = false")
	}
}

func TestApplyMachine(t *testing.T) {
	plan, err := BuildDomain(CreateRequest{Name: "vm", VCPUs: 1, MemoryBytes: 1 << 30, Graphics: "vnc", OSFamily: "linux"}, x86)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := ParseDomain(plan.XML)
	m := "pc-q35-10.0"
	if err := ApplySettings(d, Settings{Machine: &m}); err != nil {
		t.Fatal(err)
	}
	if Detail(d).Machine != m {
		t.Errorf("machine %q", Detail(d).Machine)
	}
	empty := ""
	if ApplySettings(d, Settings{Machine: &empty}) == nil {
		t.Error("empty machine type accepted")
	}
}

func TestApplyCPUModel(t *testing.T) {
	d := &libvirtxml.Domain{CPU: &libvirtxml.DomainCPU{Mode: "host-passthrough", Topology: &libvirtxml.DomainCPUTopology{Sockets: 1, Cores: 2, Threads: 1}}}
	model := "IvyBridge-IBRS"
	if err := ApplySettings(d, Settings{CPUModel: &model}); err != nil {
		t.Fatal(err)
	}
	c := d.CPU
	if c.Mode != "custom" || c.Match != "exact" || c.Model == nil || c.Model.Value != model || c.Model.Fallback != "forbid" {
		t.Errorf("custom CPU: %+v %+v", c, c.Model)
	}
	if c.Topology == nil || c.Topology.Cores != 2 {
		t.Error("the topology was lost")
	}
	if got := Detail(d); got.CPUMode != "custom" || got.CPUModel != model {
		t.Errorf("detail: %s %s", got.CPUMode, got.CPUModel)
	}
	mode := "host-passthrough"
	if err := ApplySettings(d, Settings{CPUMode: &mode}); err != nil || d.CPU.Model != nil || d.CPU.Mode != mode {
		t.Errorf("back to passthrough: %v %+v", err, d.CPU)
	}
	custom, empty, bad := "custom", "", "Ivy<Bridge"
	for _, s := range []Settings{{CPUMode: &custom}, {CPUMode: &custom, CPUModel: &empty}, {CPUModel: &bad}, {CPUMode: &mode, CPUModel: &model}} {
		if err := ApplySettings(d, s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestPendingIgnoresExpandedHostModel(t *testing.T) {
	inactive := &libvirtxml.Domain{CPU: &libvirtxml.DomainCPU{Mode: "host-model"}}
	live := &libvirtxml.Domain{CPU: &libvirtxml.DomainCPU{Mode: "custom", Match: "exact", Model: &libvirtxml.DomainCPUModel{Value: "Skylake-Client-IBRS"}}}
	if p := PendingChanges(live, inactive); len(p) != 0 {
		t.Errorf("a running host-model VM needs no restart: %v", p)
	}
	changed := &libvirtxml.Domain{CPU: &libvirtxml.DomainCPU{Mode: "custom", Model: &libvirtxml.DomainCPUModel{Value: "IvyBridge-IBRS"}}}
	if p := PendingChanges(live, changed); len(p) != 1 || !strings.Contains(p[0], "IvyBridge-IBRS") {
		t.Errorf("a new model is pending: %v", p)
	}
}

func TestBuildDomainCloudInit(t *testing.T) {
	req := CreateRequest{
		Name: "web_1", OSFamily: "linux", VCPUs: 2, MemoryBytes: 2 << 30, Graphics: "vnc", Install: "import",
		Disks: []DiskSpec{{Mode: "copy", Source: "/var/lib/libvirt/images/debian-13.qcow2", Pool: "nas", SizeBytes: 20 << 30, Format: "qcow2"}},
		NICs:  []NICSpec{{Type: "network", Source: "default"}},
		CloudInit: &cloudinit.Spec{Mode: "simple", Simple: &cloudinit.Simple{
			User: "roger", Password: "long enough", Network: &cloudinit.StaticNetwork{Address: "10.0.0.5/24", Gateway: "10.0.0.1"},
		}},
	}
	plan, err := BuildDomain(req, x86)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Volumes) != 2 {
		t.Fatalf("volumes = %+v", plan.Volumes)
	}
	disk, seed := plan.Volumes[0], plan.Volumes[1]
	if disk.Name != "web_1.qcow2" || disk.From != "/var/lib/libvirt/images/debian-13.qcow2" || !strings.Contains(disk.XML, ">21474836480<") {
		t.Errorf("disk volume = %+v", disk)
	}
	if seed.Pool != "nas" || seed.Name != "web_1-cidata.iso" || len(seed.Data) == 0 || string(seed.Data[0x8001:0x8006]) != "CD001" {
		t.Errorf("seed volume = %+v", seed.Name)
	}
	// The seed is a read-only CD after the disk; the disk boots.
	for _, want := range []string{`<source pool="nas" volume="web_1-cidata.iso">`, `<readonly>`, `device="cdrom"`, `<boot dev="hd">`} {
		if !strings.Contains(plan.XML, want) {
			t.Errorf("missing %s in\n%s", want, plan.XML)
		}
	}
	// A fixed address needs the interface's MAC, which was empty.
	var d libvirtxml.Domain
	if err := d.Unmarshal(plan.XML); err != nil {
		t.Fatal(err)
	}
	mac := d.Devices.Interfaces[0].MAC
	if mac == nil || !strings.HasPrefix(mac.Address, "52:54:00:") {
		t.Fatalf("interface MAC = %+v", mac)
	}
	if !strings.Contains(string(seed.Data), "macaddress: "+mac.Address) {
		t.Error("network-config doesn't match the interface's MAC")
	}
	if strings.Contains(string(seed.Data), "long enough") {
		t.Error("the password is on the seed disk")
	}
	if req.CloudInit.Simple.Network.MAC != "" {
		t.Error("BuildDomain changed the caller's settings")
	}

	bad := req
	bad.CloudInit = &cloudinit.Spec{Mode: "custom", UserData: "#cloud-config\npackage: [x]\n"}
	if _, err := BuildDomain(bad, x86); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("invalid user-data: %v", err)
	}
	noSource := req
	noSource.Disks = []DiskSpec{{Mode: "copy", Pool: "nas", SizeBytes: 1}}
	if _, err := BuildDomain(noSource, x86); err == nil {
		t.Error("copy without a source passed")
	}
}
