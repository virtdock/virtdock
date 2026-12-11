// Package virt converts between libvirt XML (via libvirtxml) and the API
// models used by the web UI, and builds XML for new or changed objects.
// It is driver independent: the real libvirt driver and the mock share it.
package virt

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"libvirt.org/go/libvirtxml"
)

// MemBytes converts a libvirt memory value + unit to bytes.
func MemBytes(v uint, unit string) uint64 {
	n := uint64(v)
	switch strings.ToLower(unit) {
	case "b", "bytes":
		return n
	case "", "k", "kib":
		return n << 10
	case "kb":
		return n * 1000
	case "m", "mib":
		return n << 20
	case "mb":
		return n * 1000 * 1000
	case "g", "gib":
		return n << 30
	case "gb":
		return n * 1000 * 1000 * 1000
	case "t", "tib":
		return n << 40
	}
	return n << 10
}

type Disk struct {
	Target     string `json:"target"`
	Bus        string `json:"bus"`
	Device     string `json:"device"` // disk, cdrom, floppy, lun
	Type       string `json:"type"`   // file, block, volume, network
	Source     string `json:"source"` // path, pool/volume, or URL
	Pool       string `json:"pool,omitempty"`
	Volume     string `json:"volume,omitempty"`
	Format     string `json:"format,omitempty"`
	ReadOnly   bool   `json:"readonly"`
	Shareable  bool   `json:"shareable"`
	BootOrder  uint   `json:"bootOrder,omitempty"`
	Cache      string `json:"cache,omitempty"`
	Capacity   uint64 `json:"capacity,omitempty"`
	Allocation uint64 `json:"allocation,omitempty"`
}

type Interface struct {
	MAC       string   `json:"mac"`
	Type      string   `json:"type"`   // network, bridge, direct, user, ...
	Source    string   `json:"source"` // network name, bridge or host device
	Mode      string   `json:"mode,omitempty"`
	Model     string   `json:"model,omitempty"`
	LinkState string   `json:"linkState"`
	Target    string   `json:"target,omitempty"` // host side tap device
	BootOrder uint     `json:"bootOrder,omitempty"`
	IPs       []string `json:"ips"`
}

type Filesystem struct {
	Source   string `json:"source"`
	Target   string `json:"target"` // mount tag
	Driver   string `json:"driver"`
	ReadOnly bool   `json:"readonly"`
}

type Hostdev struct {
	Type    string `json:"type"` // pci, usb
	ID      string `json:"id"`   // stable key used for detaching
	Address string `json:"address,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Product string `json:"product,omitempty"`
	Label   string `json:"label,omitempty"`
}

type Graphics struct {
	Type     string `json:"type"` // vnc, spice
	Port     int    `json:"port"`
	Listen   string `json:"listen"`
	AutoPort bool   `json:"autoport"`
	Password bool   `json:"password"`
}

type DomainDetail struct {
	Name        string `json:"name"`
	UUID        string `json:"uuid"`
	ID          int    `json:"id,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	State       string `json:"state"`
	Persistent  bool   `json:"persistent"`
	Autostart   bool   `json:"autostart"`
	OSInfo      string `json:"osinfo,omitempty"`
	OSName      string `json:"osName,omitempty"` // set by virtdock's create wizard

	Type       string   `json:"type"` // kvm, qemu
	Arch       string   `json:"arch"`
	Machine    string   `json:"machine"`
	Firmware   string   `json:"firmware"` // bios, efi
	SecureBoot bool     `json:"secureBoot"`
	BootOrder  []string `json:"bootOrder"` // os-level <boot dev=...>

	VCPUs        int    `json:"vcpus"`
	MaxVCPUs     int    `json:"maxVcpus"`
	CPUMode      string `json:"cpuMode"`
	CPUModel     string `json:"cpuModel,omitempty"` // for mode custom
	MemoryBytes  uint64 `json:"memoryBytes"`
	MaxMemBytes  uint64 `json:"maxMemoryBytes"`
	SharedMemory bool   `json:"sharedMemory"`

	Disks       []Disk       `json:"disks"`
	Interfaces  []Interface  `json:"interfaces"`
	Filesystems []Filesystem `json:"filesystems"`
	Hostdevs    []Hostdev    `json:"hostdevs"`
	Graphics    []Graphics   `json:"graphics"`
	Video       string       `json:"video,omitempty"`
	Serial      bool         `json:"serial"`
	TPM         string       `json:"tpm,omitempty"`
	GuestAgent  bool         `json:"guestAgent"`
	AgentOnline bool         `json:"agentOnline"`

	// PendingRestart is set when the persistent config differs from the
	// running VM (changes take effect after a full shutdown + start).
	PendingRestart bool `json:"pendingRestart"`
}

func ParseDomain(x string) (*libvirtxml.Domain, error) {
	d := &libvirtxml.Domain{}
	if err := d.Unmarshal(x); err != nil {
		return nil, fmt.Errorf("parse domain xml: %w", err)
	}
	return d, nil
}

var osinfoRe = regexp.MustCompile(`os id="([^"]+)"`)

// metadataOSName returns the name attribute of virtdock's <os> element in
// a domain's <metadata>, whatever prefix libvirt serialised it with.
func metadataOSName(meta string) string {
	dec := xml.NewDecoder(strings.NewReader("<m>" + meta + "</m>"))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Space == virtdockNS && se.Name.Local == "os" {
			for _, a := range se.Attr {
				if a.Name.Local == "name" {
					return a.Value
				}
			}
		}
	}
}

// Detail builds the API view of a domain definition.
func Detail(d *libvirtxml.Domain) DomainDetail {
	out := DomainDetail{
		Name: d.Name, UUID: d.UUID, Title: d.Title, Description: d.Description, Type: d.Type,
		Disks: []Disk{}, Interfaces: []Interface{}, Filesystems: []Filesystem{}, Hostdevs: []Hostdev{},
		Graphics: []Graphics{}, BootOrder: []string{},
	}
	if d.ID != nil {
		out.ID = *d.ID
	}
	if d.Metadata != nil {
		if m := osinfoRe.FindStringSubmatch(d.Metadata.XML); m != nil {
			out.OSInfo = m[1]
		}
		out.OSName = metadataOSName(d.Metadata.XML)
	}
	if os := d.OS; os != nil {
		if os.Type != nil {
			out.Arch, out.Machine = os.Type.Arch, os.Type.Machine
		}
		out.Firmware = "bios"
		if os.Firmware == "efi" || (os.Loader != nil && os.Loader.Type == "pflash") {
			out.Firmware = "efi"
		}
		if os.Loader != nil && os.Loader.Secure == "yes" {
			out.SecureBoot = true
		}
		if os.FirmwareInfo != nil {
			for _, f := range os.FirmwareInfo.Features {
				if f.Name == "secure-boot" && f.Enabled == "yes" {
					out.SecureBoot = true
				}
			}
		}
		for _, b := range os.BootDevices {
			out.BootOrder = append(out.BootOrder, b.Dev)
		}
	}
	if d.VCPU != nil {
		out.MaxVCPUs = int(d.VCPU.Value)
		out.VCPUs = int(d.VCPU.Value)
		if d.VCPU.Current > 0 {
			out.VCPUs = int(d.VCPU.Current)
		}
	}
	if d.CPU != nil {
		out.CPUMode = d.CPU.Mode
		if d.CPU.Model != nil && (d.CPU.Mode == "" || d.CPU.Mode == "custom") {
			out.CPUMode, out.CPUModel = "custom", d.CPU.Model.Value
		}
	}
	if d.Memory != nil {
		out.MaxMemBytes = MemBytes(d.Memory.Value, d.Memory.Unit)
		out.MemoryBytes = out.MaxMemBytes
	}
	if d.CurrentMemory != nil {
		out.MemoryBytes = MemBytes(d.CurrentMemory.Value, d.CurrentMemory.Unit)
	}
	if mb := d.MemoryBacking; mb != nil && mb.MemoryAccess != nil && mb.MemoryAccess.Mode == "shared" {
		out.SharedMemory = true
	}
	dev := d.Devices
	if dev == nil {
		return out
	}
	for _, x := range dev.Disks {
		out.Disks = append(out.Disks, diskView(x))
	}
	for _, x := range dev.Interfaces {
		out.Interfaces = append(out.Interfaces, ifaceView(x))
	}
	for _, x := range dev.Filesystems {
		f := Filesystem{ReadOnly: x.ReadOnly != nil, Driver: "virtio-9p"}
		if x.Driver != nil && x.Driver.Type != "" {
			f.Driver = x.Driver.Type
		}
		if x.Source != nil && x.Source.Mount != nil {
			f.Source = x.Source.Mount.Dir
		}
		if x.Target != nil {
			f.Target = x.Target.Dir
		}
		out.Filesystems = append(out.Filesystems, f)
	}
	for _, x := range dev.Hostdevs {
		if h, ok := hostdevView(x); ok {
			out.Hostdevs = append(out.Hostdevs, h)
		}
	}
	for _, g := range dev.Graphics {
		switch {
		case g.VNC != nil:
			out.Graphics = append(out.Graphics, Graphics{Type: "vnc", Port: g.VNC.Port, Listen: graphicsListen(g.VNC.Listen, g.VNC.Listeners), AutoPort: g.VNC.AutoPort == "yes", Password: g.VNC.Passwd != ""})
		case g.Spice != nil:
			out.Graphics = append(out.Graphics, Graphics{Type: "spice", Port: g.Spice.Port, Listen: graphicsListen(g.Spice.Listen, g.Spice.Listeners), AutoPort: g.Spice.AutoPort == "yes", Password: g.Spice.Passwd != ""})
		}
	}
	if len(dev.Videos) > 0 {
		out.Video = dev.Videos[0].Model.Type
	}
	out.Serial = len(dev.Serials) > 0 || len(dev.Consoles) > 0
	for _, t := range dev.TPMs {
		out.TPM = "passthrough"
		if t.Backend != nil && t.Backend.Emulator != nil {
			out.TPM = "emulated " + t.Backend.Emulator.Version
		}
	}
	for _, c := range dev.Channels {
		if c.Target != nil && c.Target.VirtIO != nil && c.Target.VirtIO.Name == "org.qemu.guest_agent.0" {
			out.GuestAgent = true
			out.AgentOnline = c.Target.VirtIO.State == "connected"
		}
	}
	return out
}

func graphicsListen(attr string, ls []libvirtxml.DomainGraphicListener) string {
	if attr != "" {
		return attr
	}
	for _, l := range ls {
		if l.Address != nil && l.Address.Address != "" {
			return l.Address.Address
		}
	}
	return "127.0.0.1"
}

func diskView(x libvirtxml.DomainDisk) Disk {
	d := Disk{Device: x.Device, ReadOnly: x.ReadOnly != nil, Shareable: x.Shareable != nil}
	if d.Device == "" {
		d.Device = "disk"
	}
	if x.Target != nil {
		d.Target, d.Bus = x.Target.Dev, x.Target.Bus
	}
	if x.Driver != nil {
		d.Format, d.Cache = x.Driver.Type, x.Driver.Cache
	}
	if x.Boot != nil {
		d.BootOrder = x.Boot.Order
	}
	if s := x.Source; s != nil {
		switch {
		case s.File != nil:
			d.Type, d.Source = "file", s.File.File
		case s.Block != nil:
			d.Type, d.Source = "block", s.Block.Dev
		case s.Volume != nil:
			d.Type, d.Pool, d.Volume = "volume", s.Volume.Pool, s.Volume.Volume
			d.Source = s.Volume.Pool + "/" + s.Volume.Volume
		case s.Network != nil:
			d.Type = "network"
			d.Source = s.Network.Protocol + "://" + s.Network.Name
		}
	}
	return d
}

func ifaceView(x libvirtxml.DomainInterface) Interface {
	i := Interface{LinkState: "up", IPs: []string{}}
	if x.MAC != nil {
		i.MAC = strings.ToLower(x.MAC.Address)
	}
	if x.Model != nil {
		i.Model = x.Model.Type
	}
	if x.Link != nil && x.Link.State != "" {
		i.LinkState = x.Link.State
	}
	if x.Target != nil {
		i.Target = x.Target.Dev
	}
	if x.Boot != nil {
		i.BootOrder = x.Boot.Order
	}
	if s := x.Source; s != nil {
		switch {
		case s.Network != nil:
			i.Type, i.Source = "network", s.Network.Network
		case s.Bridge != nil:
			i.Type, i.Source = "bridge", s.Bridge.Bridge
		case s.Direct != nil:
			i.Type, i.Source, i.Mode = "direct", s.Direct.Dev, s.Direct.Mode
		case s.User != nil:
			i.Type, i.Source = "user", "usermode (SLIRP)"
		case s.Hostdev != nil:
			i.Type = "hostdev"
		default:
			i.Type = "other"
		}
	}
	return i
}

func pciAddr(a *libvirtxml.DomainAddressPCI) string {
	if a == nil {
		return ""
	}
	u := func(p *uint) uint {
		if p == nil {
			return 0
		}
		return *p
	}
	return fmt.Sprintf("%04x:%02x:%02x.%x", u(a.Domain), u(a.Bus), u(a.Slot), u(a.Function))
}

func hostdevView(x libvirtxml.DomainHostdev) (Hostdev, bool) {
	switch {
	case x.SubsysPCI != nil && x.SubsysPCI.Source != nil:
		a := pciAddr(x.SubsysPCI.Source.Address)
		return Hostdev{Type: "pci", ID: "pci_" + a, Address: a}, true
	case x.SubsysUSB != nil && x.SubsysUSB.Source != nil:
		s := x.SubsysUSB.Source
		h := Hostdev{Type: "usb"}
		if s.Vendor != nil {
			h.Vendor = s.Vendor.ID
		}
		if s.Product != nil {
			h.Product = s.Product.ID
		}
		h.ID = "usb_" + h.Vendor + "_" + h.Product
		if s.Address != nil && s.Address.Bus != nil && s.Address.Device != nil {
			h.Address = fmt.Sprintf("%03d:%03d", *s.Address.Bus, *s.Address.Device)
			if h.Vendor == "" {
				h.ID = "usb_addr_" + h.Address
			}
		}
		return h, true
	}
	return Hostdev{}, false
}

// PendingChanges lists, in words, what the next full shutdown and start
// would change: the differences between the running VM (live) and its saved
// definition (inactive). It only compares settings that a running VM can't
// pick up, so runtime details (addresses, ports, CD media) never count.
func PendingChanges(live, inactive *libvirtxml.Domain) []string {
	a, b := Detail(live), Detail(inactive)
	// libvirt shows a running host-model VM with the model it expanded to.
	if b.CPUMode == "host-model" && a.CPUMode == "custom" {
		a.CPUMode, a.CPUModel = b.CPUMode, b.CPUModel
	}
	var out []string
	val := func(what string, now, next any) {
		if now != next {
			out = append(out, fmt.Sprintf("%s: %v → %v", what, orNone(now), orNone(next)))
		}
	}
	val("Machine type", a.Machine, b.Machine)
	val("Firmware", a.Firmware, b.Firmware)
	val("Secure Boot", onOff(a.SecureBoot), onOff(b.SecureBoot))
	val("Max. CPUs", a.MaxVCPUs, b.MaxVCPUs)
	val("CPU mode", a.CPUMode, b.CPUMode)
	val("CPU model", a.CPUModel, b.CPUModel)
	val("Max. memory", gib(a.MaxMemBytes), gib(b.MaxMemBytes))
	val("Shared memory", onOff(a.SharedMemory), onOff(b.SharedMemory))
	val("Boot order", strings.Join(a.BootOrder, ", "), strings.Join(b.BootOrder, ", "))
	val("Video", a.Video, b.Video)
	val("TPM", a.TPM, b.TPM)

	var disks [2][]string
	for i, v := range []DomainDetail{a, b} {
		for _, x := range v.Disks {
			if x.Device != "cdrom" { // media changes apply live
				disks[i] = append(disks[i], x.Target+" "+x.Source)
			}
		}
	}
	out = append(out, listChanges("Disk", disks[0], disks[1])...)
	var nics [2][]string
	for i, v := range []DomainDetail{a, b} {
		for _, x := range v.Interfaces {
			nics[i] = append(nics[i], strings.TrimSpace(x.MAC+" "+x.Source+" "+x.Model))
		}
	}
	out = append(out, listChanges("Network interface", nics[0], nics[1])...)
	var fss [2][]string
	for i, v := range []DomainDetail{a, b} {
		for _, x := range v.Filesystems {
			fss[i] = append(fss[i], x.Target+" "+x.Source)
		}
	}
	out = append(out, listChanges("Shared folder", fss[0], fss[1])...)
	var hds [2][]string
	for i, v := range []DomainDetail{a, b} {
		for _, x := range v.Hostdevs {
			hds[i] = append(hds[i], x.ID)
		}
	}
	out = append(out, listChanges("Host device", hds[0], hds[1])...)
	var gfx [2][]string
	for i, v := range []DomainDetail{a, b} {
		for _, x := range v.Graphics {
			gfx[i] = append(gfx[i], x.Type)
		}
	}
	out = append(out, listChanges("Display", gfx[0], gfx[1])...)
	return out
}

// NeedsRestart reports whether the saved definition differs from the
// running VM in a way only a full shutdown and start applies.
func NeedsRestart(live, inactive *libvirtxml.Domain) bool {
	return len(PendingChanges(live, inactive)) > 0
}

// listChanges reports items only in now ("removed") or only in next
// ("added"). An item is "<key> <rest>"; the same key on both sides with a
// different rest is "changed".
func listChanges(what string, now, next []string) []string {
	key := func(s string) string { k, _, _ := strings.Cut(s, " "); return k }
	var out []string
	for _, x := range now {
		if slices.Contains(next, x) {
			continue
		}
		if i := slices.IndexFunc(next, func(y string) bool { return key(y) == key(x) }); i >= 0 && key(x) != "" {
			out = append(out, fmt.Sprintf("%s %s: %s → %s", what, key(x), orNone(strings.TrimSpace(strings.TrimPrefix(x, key(x)))), orNone(strings.TrimSpace(strings.TrimPrefix(next[i], key(x))))))
			continue
		}
		out = append(out, fmt.Sprintf("%s %s removed", what, strings.TrimSpace(x)))
	}
	for _, y := range next {
		if slices.Contains(now, y) || slices.ContainsFunc(now, func(x string) bool { return key(x) == key(y) && key(y) != "" }) {
			continue
		}
		out = append(out, fmt.Sprintf("%s %s added", what, strings.TrimSpace(y)))
	}
	return out
}

func orNone(v any) any {
	if v == "" {
		return "none"
	}
	return v
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func gib(b uint64) string {
	if b%(1<<30) == 0 {
		return fmt.Sprintf("%d GiB", b>>30)
	}
	return fmt.Sprintf("%d MiB", b>>20)
}
