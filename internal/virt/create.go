package virt

import (
	"crypto/rand"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/virtdock/virtdock/internal/cloudinit"
	"libvirt.org/go/libvirtxml"
)

// CreateRequest is what the create-VM wizard submits.
type CreateRequest struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`

	// OSInfo is a libosinfo id (e.g. http://debian.org/debian/12); OSFamily
	// (linux, windows, bsd, other) selects device defaults.
	OSInfo   string `json:"osinfo,omitempty"`
	OSFamily string `json:"osFamily"`
	// OSName is the name picked in the wizard (e.g. "Debian"). It is kept
	// in virtdock's own metadata because libosinfo ids are per version and
	// most distributions have no versionless id.
	OSName string `json:"osName,omitempty"`

	Machine    string `json:"machine,omitempty"`
	Firmware   string `json:"firmware"` // bios, efi
	SecureBoot bool   `json:"secureBoot"`
	TPM        bool   `json:"tpm"`

	VCPUs   int    `json:"vcpus"`
	CPUMode string `json:"cpuMode,omitempty"` // host-passthrough, host-model, maximum, custom
	// CPUModel is the named model for mode custom (e.g. IvyBridge-IBRS);
	// the caller checks that the host can run it.
	CPUModel    string `json:"cpuModel,omitempty"`
	MemoryBytes uint64 `json:"memoryBytes"`

	// Install: iso, pxe, import, none.
	Install    string           `json:"install"`
	ISO        string           `json:"iso,omitempty"` // path of the install media
	Disks      []DiskSpec       `json:"disks"`
	NICs       []NICSpec        `json:"nics"`
	Filesystem []FilesystemSpec `json:"filesystems,omitempty"`

	Graphics   string `json:"graphics"` // vnc, spice, none
	Video      string `json:"video,omitempty"`
	GuestAgent bool   `json:"guestAgent"`
	RNG        bool   `json:"rng"`
	Serial     bool   `json:"serial"`

	Autostart bool `json:"autostart"`
	Start     bool `json:"start"`

	// CloudInit sets the VM up on its first boot: virtdock writes a
	// NoCloud seed disk and attaches it as a CD.
	CloudInit *cloudinit.Spec `json:"cloudInit,omitempty"`
}

// NewVolume is a volume the caller must create before defining the domain.
type NewVolume struct {
	Pool string `json:"pool"`
	Name string `json:"name"`
	XML  string `json:"xml"`
	// From is the path of the volume to copy into it (disk mode "copy").
	From string `json:"from,omitempty"`
	// Data is the volume's content, uploaded after creating it (the
	// cloud-init seed).
	Data []byte `json:"-"`
}

// CreatePlan is the result of BuildDomain.
type CreatePlan struct {
	XML     string      `json:"xml"`
	Volumes []NewVolume `json:"volumes"`
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$`)

// ValidName reports whether a VM/network/pool name is acceptable.
func ValidName(n string) bool { return nameRe.MatchString(n) }

// BuildDomain turns a CreateRequest into domain XML for the given host.
func BuildDomain(r CreateRequest, hc HostCaps) (CreatePlan, error) {
	var plan CreatePlan
	if !ValidName(r.Name) {
		return plan, fmt.Errorf("name must start with a letter or digit and contain only letters, digits, _ . + -")
	}
	if r.VCPUs < 1 {
		return plan, fmt.Errorf("at least one vCPU is required")
	}
	if hc.MaxVCPUs > 0 && r.VCPUs > hc.MaxVCPUs {
		return plan, fmt.Errorf("at most %d vCPUs are supported", hc.MaxVCPUs)
	}
	if r.MemoryBytes < 64<<20 {
		return plan, fmt.Errorf("at least 64 MiB of memory is required")
	}
	arch := hc.Arch
	x86 := arch == "x86_64" || arch == "i686"
	arm := arch == "aarch64"
	win := r.OSFamily == "windows"
	machine := r.Machine
	if machine == "" {
		machine = hc.DefaultMachine
	}
	firmware := r.Firmware
	if firmware == "" || arm {
		firmware = map[bool]string{true: "efi", false: "bios"}[arm]
	}

	d := libvirtxml.Domain{
		Type:          hc.DomainType,
		Name:          r.Name,
		Title:         r.Title,
		Description:   r.Description,
		Memory:        &libvirtxml.DomainMemory{Value: uint(r.MemoryBytes >> 10), Unit: "KiB"},
		CurrentMemory: &libvirtxml.DomainCurrentMemory{Value: uint(r.MemoryBytes >> 10), Unit: "KiB"},
		VCPU:          &libvirtxml.DomainVCPU{Placement: "static", Value: uint(r.VCPUs)},
		OS: &libvirtxml.DomainOS{
			Type: &libvirtxml.DomainOSType{Type: "hvm", Arch: arch, Machine: machine},
		},
		Features:   &libvirtxml.DomainFeatureList{ACPI: &libvirtxml.DomainFeature{}},
		Clock:      &libvirtxml.DomainClock{Offset: "utc"},
		OnPoweroff: "destroy", OnReboot: "restart", OnCrash: "destroy",
		Devices: &libvirtxml.DomainDeviceList{},
	}
	if d.Type == "" {
		d.Type = "qemu"
	}
	if meta := domainMetadata(r.OSInfo, r.OSName); meta != "" {
		d.Metadata = &libvirtxml.DomainMetadata{XML: meta}
	}

	// CPU: passthrough with KVM; with emulation (TCG) use the maximum model.
	cpuMode := r.CPUMode
	if cpuMode == "" {
		cpuMode = "host-passthrough"
		if r.CPUModel != "" {
			cpuMode = "custom"
		}
	}
	if d.Type != "kvm" && (cpuMode == "host-passthrough" || cpuMode == "host-model") {
		cpuMode = "maximum"
	}
	cpu, err := cpuElement(cpuMode, r.CPUModel)
	if err != nil {
		return plan, err
	}
	d.CPU = cpu

	if x86 {
		d.Features.APIC = &libvirtxml.DomainFeatureAPIC{}
		d.Features.VMPort = &libvirtxml.DomainFeatureState{State: "off"}
		d.Clock.Timer = []libvirtxml.DomainTimer{
			{Name: "rtc", TickPolicy: "catchup"},
			{Name: "pit", TickPolicy: "delay"},
			{Name: "hpet", Present: "no"},
		}
		d.PM = &libvirtxml.DomainPM{
			SuspendToMem:  &libvirtxml.DomainPMPolicy{Enabled: "no"},
			SuspendToDisk: &libvirtxml.DomainPMPolicy{Enabled: "no"},
		}
	}
	if arm {
		d.Features.GIC = &libvirtxml.DomainFeatureGIC{Version: "3"}
	}
	if win && x86 {
		d.Clock.Offset = "localtime"
		d.Clock.Timer = append(d.Clock.Timer, libvirtxml.DomainTimer{Name: "hypervclock", Present: "yes"})
		on := &libvirtxml.DomainFeatureState{State: "on"}
		d.Features.HyperV = &libvirtxml.DomainFeatureHyperV{
			Mode:      "custom",
			Relaxed:   on,
			VAPIC:     on,
			Spinlocks: &libvirtxml.DomainFeatureHyperVSpinlocks{DomainFeatureState: libvirtxml.DomainFeatureState{State: "on"}, Retries: 8191},
			VPIndex:   on, Runtime: on, Synic: on,
			STimer:      &libvirtxml.DomainFeatureHyperVSTimer{DomainFeatureState: libvirtxml.DomainFeatureState{State: "on"}},
			Frequencies: on, TLBFlush: &libvirtxml.DomainFeatureHyperVTLBFlush{DomainFeatureState: libvirtxml.DomainFeatureState{State: "on"}},
			IPI: on,
		}
	}

	// Firmware.
	if firmware == "efi" {
		d.OS.Firmware = "efi"
		sb := "no"
		if r.SecureBoot {
			sb = "yes"
		}
		d.OS.FirmwareInfo = &libvirtxml.DomainOSFirmwareInfo{Features: []libvirtxml.DomainOSFirmwareFeature{
			{Name: "secure-boot", Enabled: sb},
		}}
		if r.SecureBoot {
			d.OS.FirmwareInfo.Features = append(d.OS.FirmwareInfo.Features, libvirtxml.DomainOSFirmwareFeature{Name: "enrolled-keys", Enabled: "yes"})
			if x86 {
				d.Features.SMM = &libvirtxml.DomainFeatureSMM{State: "on"}
			}
		}
	} else if r.SecureBoot {
		return plan, fmt.Errorf("secure boot requires UEFI firmware")
	}

	dev := d.Devices
	// Disks: the install media first so its target is stable.
	defaultBus := "virtio"
	if win {
		defaultBus = "sata"
	}
	cdBus := "sata"
	switch {
	case !x86:
		cdBus = "scsi"
	case strings.HasPrefix(machine, "pc") && !strings.Contains(machine, "q35"):
		cdBus = "ide" // i440fx has no AHCI controller
	}
	var targets []string
	needSCSI := cdBus == "scsi"
	if r.Install == "iso" {
		if r.ISO == "" {
			return plan, fmt.Errorf("choose installation media")
		}
		disk, err := DiskDevice(DiskSpec{Mode: "cdrom", Path: r.ISO, Bus: cdBus, Target: NextTarget(nil, cdBus)})
		if err != nil {
			return plan, err
		}
		targets = append(targets, disk.Target.Dev)
		dev.Disks = append(dev.Disks, disk)
	}
	for i, s := range r.Disks {
		if s.Bus == "" {
			s.Bus = defaultBus
		}
		if s.Mode == "cdrom" {
			if s.Bus == "virtio" || s.Bus == "sata" && cdBus != "sata" {
				s.Bus = cdBus
			}
		}
		if s.Bus == "scsi" {
			needSCSI = true
		}
		if s.Mode == "copy" && s.Source == "" {
			return plan, fmt.Errorf("disk %d: choose the image to copy", i+1)
		}
		if s.Mode == "new" || s.Mode == "copy" {
			if s.Pool == "" {
				return plan, fmt.Errorf("disk %d: choose a storage pool", i+1)
			}
			if s.Name == "" {
				ext := ".qcow2"
				if s.Format == "raw" {
					ext = ".img"
				}
				s.Name = r.Name
				if i > 0 {
					s.Name += fmt.Sprintf("-%d", i)
				}
				s.Name += ext
			}
			vx, err := VolumeXML(s.Name, s.SizeBytes, s.Format)
			if err != nil {
				return plan, fmt.Errorf("disk %d: %w", i+1, err)
			}
			nv := NewVolume{Pool: s.Pool, Name: s.Name, XML: vx}
			if s.Mode == "copy" {
				nv.From = s.Source
			}
			plan.Volumes = append(plan.Volumes, nv)
		}
		s.Target = NextTarget(nil, s.Bus, targets...)
		disk, err := DiskDevice(s)
		if err != nil {
			return plan, fmt.Errorf("disk %d: %w", i+1, err)
		}
		targets = append(targets, s.Target)
		dev.Disks = append(dev.Disks, disk)
	}
	if r.CloudInit != nil {
		seed, err := seedVolume(&r, plan.Volumes)
		if err != nil {
			return plan, err
		}
		plan.Volumes = append(plan.Volumes, seed)
		target := NextTarget(nil, cdBus, targets...)
		disk, err := DiskDevice(DiskSpec{Mode: "cdrom", Pool: seed.Pool, Volume: seed.Name, Bus: cdBus, Target: target})
		if err != nil {
			return plan, err
		}
		dev.Disks = append(dev.Disks, disk)
	}
	if needSCSI {
		dev.Controllers = append(dev.Controllers, libvirtxml.DomainController{Type: "scsi", Model: "virtio-scsi"})
	}

	// Boot order: disk first, then install media / network. An empty disk
	// is not bootable, so the installer starts; after install the disk wins.
	d.OS.BootDevices = []libvirtxml.DomainBootDevice{{Dev: "hd"}}
	switch r.Install {
	case "iso":
		d.OS.BootDevices = append(d.OS.BootDevices, libvirtxml.DomainBootDevice{Dev: "cdrom"})
	case "pxe":
		d.OS.BootDevices = append(d.OS.BootDevices, libvirtxml.DomainBootDevice{Dev: "network"})
		if len(r.NICs) == 0 {
			return plan, fmt.Errorf("network boot needs a network interface")
		}
	}

	for i, s := range r.NICs {
		if s.Model == "" {
			s.Model = "virtio"
			if win {
				s.Model = "e1000e"
			}
		}
		nic, err := NICDevice(s)
		if err != nil {
			return plan, fmt.Errorf("network interface %d: %w", i+1, err)
		}
		dev.Interfaces = append(dev.Interfaces, nic)
	}

	for _, s := range r.Filesystem {
		fs, err := FilesystemDevice(s)
		if err != nil {
			return plan, err
		}
		if fs.Driver != nil && fs.Driver.Type == "virtiofs" {
			EnsureSharedMemory(&d)
		}
		dev.Filesystems = append(dev.Filesystems, fs)
	}

	// USB controller + input. A tablet gives absolute pointer positions in VNC.
	dev.Controllers = append(dev.Controllers, libvirtxml.DomainController{Type: "usb", Model: "qemu-xhci"})
	if r.Graphics != "none" {
		dev.Inputs = append(dev.Inputs, libvirtxml.DomainInput{Type: "tablet", Bus: "usb"})
		if arm {
			dev.Inputs = append(dev.Inputs, libvirtxml.DomainInput{Type: "keyboard", Bus: "usb"})
		}
	}

	// Serial console: always useful for headless guests and the web console.
	if r.Serial || r.Graphics == "none" {
		port := uint(0)
		dev.Serials = append(dev.Serials, libvirtxml.DomainSerial{
			Source: &libvirtxml.DomainChardevSource{Pty: &libvirtxml.DomainChardevSourcePty{}},
			Target: &libvirtxml.DomainSerialTarget{Port: &port},
		})
		dev.Consoles = append(dev.Consoles, libvirtxml.DomainConsole{
			Source: &libvirtxml.DomainChardevSource{Pty: &libvirtxml.DomainChardevSourcePty{}},
			Target: &libvirtxml.DomainConsoleTarget{Type: "serial", Port: &port},
		})
	}
	if r.GuestAgent {
		dev.Channels = append(dev.Channels, libvirtxml.DomainChannel{
			Source: &libvirtxml.DomainChardevSource{UNIX: &libvirtxml.DomainChardevSourceUNIX{Mode: "bind"}},
			Target: &libvirtxml.DomainChannelTarget{VirtIO: &libvirtxml.DomainChannelTargetVirtIO{Name: "org.qemu.guest_agent.0"}},
		})
	}

	switch r.Graphics {
	case "vnc", "":
		dev.Graphics = append(dev.Graphics, libvirtxml.DomainGraphic{VNC: &libvirtxml.DomainGraphicVNC{
			Port: -1, AutoPort: "yes",
			Listeners: []libvirtxml.DomainGraphicListener{{Address: &libvirtxml.DomainGraphicListenerAddress{Address: "127.0.0.1"}}},
		}})
	case "spice":
		dev.Graphics = append(dev.Graphics, libvirtxml.DomainGraphic{Spice: &libvirtxml.DomainGraphicSpice{
			Port: -1, AutoPort: "yes",
			Listeners: []libvirtxml.DomainGraphicListener{{Address: &libvirtxml.DomainGraphicListenerAddress{Address: "127.0.0.1"}}},
		}})
		dev.Channels = append(dev.Channels, libvirtxml.DomainChannel{
			Source: &libvirtxml.DomainChardevSource{SpiceVMC: &libvirtxml.DomainChardevSourceSpiceVMC{}},
			Target: &libvirtxml.DomainChannelTarget{VirtIO: &libvirtxml.DomainChannelTargetVirtIO{Name: "com.redhat.spice.0"}},
		})
	case "none":
	default:
		return plan, fmt.Errorf("unknown graphics type %q", r.Graphics)
	}
	if r.Graphics != "none" {
		video := r.Video
		if video == "" {
			video = "virtio"
			if win {
				video = "vga"
			}
			if r.Graphics == "spice" && win {
				video = "qxl"
			}
		}
		dev.Videos = append(dev.Videos, libvirtxml.DomainVideo{Model: libvirtxml.DomainVideoModel{Type: video, Primary: "yes"}})
	}

	if r.TPM {
		if !hc.TPM {
			return plan, fmt.Errorf("this host cannot emulate a TPM (install swtpm)")
		}
		t := libvirtxml.DomainTPM{Backend: &libvirtxml.DomainTPMBackend{Emulator: &libvirtxml.DomainTPMBackendEmulator{Version: "2.0"}}}
		if x86 {
			t.Model = "tpm-crb"
		}
		dev.TPMs = append(dev.TPMs, t)
	}
	if r.RNG {
		dev.RNGs = append(dev.RNGs, libvirtxml.DomainRNG{Model: "virtio", Backend: &libvirtxml.DomainRNGBackend{Random: &libvirtxml.DomainRNGBackendRandom{Device: "/dev/urandom"}}})
	}
	dev.MemBalloon = &libvirtxml.DomainMemBalloon{Model: "virtio", Stats: &libvirtxml.DomainMemBalloonStats{Period: 5}}
	if win {
		dev.MemBalloon.Stats = nil
	}

	x, err := d.Marshal()
	if err != nil {
		return plan, err
	}
	plan.XML = x
	return plan, nil
}

// seedVolume makes the cloud-init seed disk for r, in the pool the spec
// names or else the pool of the first new disk. A fixed address is tied to
// the first interface's MAC, which gets one here if it has none yet.
func seedVolume(r *CreateRequest, vols []NewVolume) (NewVolume, error) {
	spec := *r.CloudInit
	if spec.Mode == "simple" && spec.Simple != nil && spec.Simple.Network != nil && len(r.NICs) > 0 {
		simple, network := *spec.Simple, *spec.Simple.Network
		if r.NICs[0].MAC == "" {
			r.NICs[0].MAC = newMAC()
		}
		network.MAC = r.NICs[0].MAC
		simple.Network = &network
		spec.Simple = &simple
	}
	pool := spec.Pool
	if pool == "" && len(vols) > 0 {
		pool = vols[0].Pool
	}
	if pool == "" {
		return NewVolume{}, fmt.Errorf("cloud-init: choose a storage pool for the seed disk")
	}
	files, err := spec.Prepare(r.Name)
	if err != nil {
		return NewVolume{}, err
	}
	data, err := files.Seed()
	if err != nil {
		return NewVolume{}, err
	}
	name := r.Name + SeedSuffix
	vx, err := VolumeXML(name, uint64(len(data)), "raw")
	if err != nil {
		return NewVolume{}, err
	}
	return NewVolume{Pool: pool, Name: name, XML: vx, Data: data}, nil
}

// newMAC is a random address in QEMU's range, as libvirt would pick.
func newMAC() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

// Settings are the general fields editable on a defined domain.
type Settings struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	VCPUs       *int    `json:"vcpus,omitempty"`
	MaxVCPUs    *int    `json:"maxVcpus,omitempty"`
	CPUMode     *string `json:"cpuMode,omitempty"`
	// CPUModel goes with CPUMode "custom" (and implies it); the caller
	// checks that the host can run it.
	CPUModel    *string   `json:"cpuModel,omitempty"`
	MemoryBytes *uint64   `json:"memoryBytes,omitempty"`
	MaxMemBytes *uint64   `json:"maxMemoryBytes,omitempty"`
	BootOrder   *[]string `json:"bootOrder,omitempty"`
	Autostart   *bool     `json:"autostart,omitempty"`
	// Machine is the machine type (e.g. pc-q35-10.0); the caller checks that
	// the host offers it.
	Machine *string `json:"machine,omitempty"`
}

// ApplySettings changes the persistent definition.
func ApplySettings(d *libvirtxml.Domain, s Settings) error {
	if s.Machine != nil {
		if *s.Machine == "" {
			return fmt.Errorf("machine type must not be empty")
		}
		if d.OS == nil || d.OS.Type == nil {
			return fmt.Errorf("the VM has no <os><type> to set a machine type on")
		}
		d.OS.Type.Machine = *s.Machine
	}
	if s.Title != nil {
		d.Title = *s.Title
	}
	if s.Description != nil {
		d.Description = *s.Description
	}
	if s.MaxVCPUs != nil || s.VCPUs != nil {
		if d.VCPU == nil {
			d.VCPU = &libvirtxml.DomainVCPU{Placement: "static"}
		}
		maxV := int(d.VCPU.Value)
		cur := maxV
		if d.VCPU.Current > 0 {
			cur = int(d.VCPU.Current)
		}
		if s.MaxVCPUs != nil {
			maxV = *s.MaxVCPUs
		}
		if s.VCPUs != nil {
			cur = *s.VCPUs
			if s.MaxVCPUs == nil && cur > maxV {
				maxV = cur
			}
		}
		if cur < 1 || cur > maxV {
			return fmt.Errorf("vCPUs must be between 1 and the maximum (%d)", maxV)
		}
		d.VCPU.Value = uint(maxV)
		d.VCPU.Current = 0
		if cur != maxV {
			d.VCPU.Current = uint(cur)
		}
		d.VCPUs = nil // let libvirt regenerate per-vCPU state
	}
	if s.CPUMode != nil || s.CPUModel != nil {
		mode, model := "", ""
		if s.CPUMode != nil {
			mode = *s.CPUMode
		}
		if s.CPUModel != nil {
			model = *s.CPUModel
			if mode == "" {
				mode = "custom"
			}
		}
		cpu, err := cpuElement(mode, model)
		if err != nil {
			return err
		}
		if d.CPU != nil {
			cpu.Topology = d.CPU.Topology // sockets/cores/threads stay
		}
		d.CPU = cpu
	}
	if s.MaxMemBytes != nil || s.MemoryBytes != nil {
		maxM := uint64(0)
		if d.Memory != nil {
			maxM = MemBytes(d.Memory.Value, d.Memory.Unit)
		}
		cur := maxM
		if d.CurrentMemory != nil {
			cur = MemBytes(d.CurrentMemory.Value, d.CurrentMemory.Unit)
		}
		if s.MaxMemBytes != nil {
			maxM = *s.MaxMemBytes
		}
		if s.MemoryBytes != nil {
			cur = *s.MemoryBytes
			if s.MaxMemBytes == nil && cur > maxM {
				maxM = cur
			}
		}
		if cur < 64<<20 || cur > maxM {
			return fmt.Errorf("memory must be at least 64 MiB and not above the maximum")
		}
		d.Memory = &libvirtxml.DomainMemory{Value: uint(maxM >> 10), Unit: "KiB"}
		d.CurrentMemory = &libvirtxml.DomainCurrentMemory{Value: uint(cur >> 10), Unit: "KiB"}
	}
	if s.BootOrder != nil {
		if d.OS == nil {
			d.OS = &libvirtxml.DomainOS{}
		}
		d.OS.BootDevices = nil
		for _, b := range *s.BootOrder {
			switch b {
			case "hd", "cdrom", "network", "fd":
				d.OS.BootDevices = append(d.OS.BootDevices, libvirtxml.DomainBootDevice{Dev: b})
			default:
				return fmt.Errorf("unknown boot device %q", b)
			}
		}
		// Per-device boot order and os-level boot are mutually exclusive.
		if len(d.OS.BootDevices) > 0 && d.Devices != nil {
			for i := range d.Devices.Disks {
				d.Devices.Disks[i].Boot = nil
			}
			for i := range d.Devices.Interfaces {
				d.Devices.Interfaces[i].Boot = nil
			}
			for i := range d.Devices.Hostdevs {
				d.Devices.Hostdevs[i].Boot = nil
			}
		}
	}
	return nil
}

// virtdockNS is the XML namespace of virtdock's own domain metadata.
const virtdockNS = "https://github.com/virtdock/virtdock/xmlns/domain/1.0"

// domainMetadata returns the <metadata> content for a new domain: the
// libosinfo id that libvirt tools understand, plus the OS name shown in
// virtdock.
func domainMetadata(osinfo, osName string) string {
	var b strings.Builder
	if osinfo != "" {
		fmt.Fprintf(&b, `<libosinfo:libosinfo xmlns:libosinfo="http://libosinfo.org/xmlns/libvirt/domain/1.0"><libosinfo:os id="%s"/></libosinfo:libosinfo>`, html.EscapeString(osinfo))
	}
	if osName = strings.TrimSpace(osName); osName != "" {
		fmt.Fprintf(&b, `<virtdock:os xmlns:virtdock="%s" name="%s"/>`, virtdockNS, html.EscapeString(osName))
	}
	return b.String()
}

// cpuElement builds <cpu> for a mode, and for mode custom its named model.
// A custom model must be exactly that model (fallback forbid): a VM that
// silently got a lesser CPU would fail to migrate later in confusing ways.
func cpuElement(mode, model string) (*libvirtxml.DomainCPU, error) {
	switch mode {
	case "host-passthrough", "maximum":
		if model != "" {
			return nil, fmt.Errorf("CPU mode %s takes no model", mode)
		}
		return &libvirtxml.DomainCPU{Mode: mode, Check: "none", Migratable: "on"}, nil
	case "host-model":
		if model != "" {
			return nil, fmt.Errorf("CPU mode %s takes no model", mode)
		}
		return &libvirtxml.DomainCPU{Mode: mode}, nil
	case "custom":
		if model == "" || strings.ContainsAny(model, " <>&\"'") {
			return nil, fmt.Errorf("CPU mode custom needs a model name, e.g. IvyBridge-IBRS")
		}
		return &libvirtxml.DomainCPU{Mode: "custom", Match: "exact", Check: "partial",
			Model: &libvirtxml.DomainCPUModel{Fallback: "forbid", Value: model}}, nil
	}
	return nil, fmt.Errorf("unsupported CPU mode %q", mode)
}

// SeedSuffix ends the name of the cloud-init seed volume made for a VM.
const SeedSuffix = "-cidata.iso"

// IsSeed reports whether a volume name is a VM's own cloud-init seed, which
// belongs to that VM and goes when it is deleted (unlike an install ISO).
func IsSeed(volume string) bool {
	return strings.HasSuffix(volume, SeedSuffix) && len(volume) > len(SeedSuffix)
}
