package virt

import (
	"fmt"
	"regexp"
	"strings"

	"libvirt.org/go/libvirtxml"
)

// DiskSpec describes a disk to create or attach.
type DiskSpec struct {
	// Mode: "new" (create a volume), "copy" (a new volume copied from the
	// image at Source, e.g. a cloud image, grown to SizeBytes),
	// "existing" (path or pool volume), "cdrom" (ISO path, may be empty
	// for an empty drive).
	Mode      string `json:"mode"`
	Source    string `json:"source,omitempty"` // for "copy"
	Pool      string `json:"pool,omitempty"`
	Name      string `json:"name,omitempty"`   // volume name for "new"
	SizeBytes uint64 `json:"sizeBytes"`        // for "new"
	Format    string `json:"format,omitempty"` // qcow2, raw
	Path      string `json:"path,omitempty"`   // for "existing"/"cdrom"
	Volume    string `json:"volume,omitempty"` // pool volume for "existing"
	Bus       string `json:"bus,omitempty"`    // virtio, sata, scsi, usb
	Target    string `json:"target,omitempty"` // auto when empty
	Cache     string `json:"cache,omitempty"`
	ReadOnly  bool   `json:"readonly,omitempty"`
	BootOrder uint   `json:"bootOrder,omitempty"`
	// BootFirst makes this the first boot device (see BootFirst).
	BootFirst bool `json:"bootFirst,omitempty"`
	// Removable marks a USB disk as a removable stick.
	Removable bool `json:"removable,omitempty"`
	// SelfContained stops libvirt from following a backing file named in
	// the image header (an empty <backingStore/>), so an image cannot pull
	// other host files into the VM. Set by the server, never by clients.
	SelfContained bool `json:"-"`
}

// NICSpec describes a network interface.
type NICSpec struct {
	Type   string `json:"type"`   // network, bridge, direct
	Source string `json:"source"` // network name, bridge or host interface
	Mode   string `json:"mode,omitempty"`
	Model  string `json:"model,omitempty"`
	MAC    string `json:"mac,omitempty"`
}

// FilesystemSpec describes a shared directory.
type FilesystemSpec struct {
	Source   string `json:"source"`
	Target   string `json:"target"` // mount tag in the guest
	Driver   string `json:"driver"` // virtiofs or 9p
	ReadOnly bool   `json:"readonly"`
}

var tagRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,36}$`)

func busPrefix(bus string) string {
	switch bus {
	case "virtio":
		return "vd"
	case "ide":
		return "hd"
	case "fdc":
		return "fd"
	}
	return "sd"
}

// NextTarget picks the first free target name (vda, vdb, ...) for a bus.
func NextTarget(d *libvirtxml.Domain, bus string, extra ...string) string {
	used := map[string]bool{}
	for _, t := range extra {
		used[t] = true
	}
	if d != nil && d.Devices != nil {
		for _, x := range d.Devices.Disks {
			if x.Target != nil {
				used[x.Target.Dev] = true
			}
		}
	}
	p := busPrefix(bus)
	for i := 0; i < 26*27; i++ {
		var name string
		if i < 26 {
			name = p + string(rune('a'+i))
		} else {
			name = p + string(rune('a'+i/26-1)) + string(rune('a'+i%26))
		}
		if !used[name] {
			return name
		}
	}
	return p + "zz"
}

// VolumeXML builds a storage volume definition.
func VolumeXML(name string, size uint64, format string) (string, error) {
	if name == "" || strings.ContainsAny(name, "/\x00") {
		return "", fmt.Errorf("invalid volume name %q", name)
	}
	if size == 0 {
		return "", fmt.Errorf("volume size must be > 0")
	}
	if format == "" {
		format = "qcow2"
	}
	v := libvirtxml.StorageVolume{
		Name:     name,
		Capacity: &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: size},
		Target:   &libvirtxml.StorageVolumeTarget{Format: &libvirtxml.StorageVolumeTargetFormat{Type: format}},
	}
	if format == "qcow2" {
		v.Allocation = &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: 0}
	}
	return v.Marshal()
}

// DiskDevice builds a <disk>. For "new" disks the volume must exist (the
// caller creates it from VolumeXML first).
func DiskDevice(s DiskSpec) (libvirtxml.DomainDisk, error) {
	d := libvirtxml.DomainDisk{Device: "disk", Target: &libvirtxml.DomainDiskTarget{Dev: s.Target, Bus: s.Bus}}
	if s.Bus == "" {
		d.Target.Bus = "virtio"
	}
	format := s.Format
	switch s.Mode {
	case "new", "copy":
		if format == "" {
			format = "qcow2"
		}
		d.Source = &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: s.Pool, Volume: s.Name}}
	case "existing":
		switch {
		case s.Pool != "" && s.Volume != "":
			d.Source = &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: s.Pool, Volume: s.Volume}}
		case strings.HasPrefix(s.Path, "/dev/"):
			d.Source = &libvirtxml.DomainDiskSource{Block: &libvirtxml.DomainDiskSourceBlock{Dev: s.Path}}
		case s.Path != "":
			d.Source = &libvirtxml.DomainDiskSource{File: &libvirtxml.DomainDiskSourceFile{File: s.Path}}
		default:
			return d, fmt.Errorf("existing disk needs a path or a pool volume")
		}
		if format == "" {
			format = guessFormat(s.Path + s.Volume)
		}
	case "cdrom":
		d.Device = "cdrom"
		d.ReadOnly = &libvirtxml.DomainDiskReadOnly{}
		if s.Bus == "" || s.Bus == "virtio" {
			d.Target.Bus = "sata"
		}
		format = "raw"
		switch {
		case s.Pool != "" && s.Volume != "":
			d.Source = &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: s.Pool, Volume: s.Volume}}
		case s.Path != "":
			d.Source = &libvirtxml.DomainDiskSource{File: &libvirtxml.DomainDiskSourceFile{File: s.Path}}
		}
	default:
		return d, fmt.Errorf("unknown disk mode %q", s.Mode)
	}
	d.Driver = &libvirtxml.DomainDiskDriver{Name: "qemu", Type: format, Cache: s.Cache}
	if d.Device == "disk" && (d.Target.Bus == "virtio" || d.Target.Bus == "scsi") {
		d.Driver.Discard = "unmap"
	}
	if s.ReadOnly {
		d.ReadOnly = &libvirtxml.DomainDiskReadOnly{}
	}
	if s.Removable && d.Target.Bus == "usb" {
		d.Target.Removable = "on"
	}
	if s.BootOrder > 0 {
		d.Boot = &libvirtxml.DomainDeviceBoot{Order: s.BootOrder}
	}
	if s.SelfContained && d.Device == "disk" {
		d.BackingStore = &libvirtxml.DomainDiskBackingStore{}
	}
	return d, nil
}

func guessFormat(p string) string {
	switch {
	case strings.HasSuffix(p, ".qcow2"), strings.HasSuffix(p, ".qcow"):
		return "qcow2"
	case strings.HasSuffix(p, ".vmdk"):
		return "vmdk"
	case strings.HasSuffix(p, ".vdi"):
		return "vdi"
	}
	return "raw"
}

var macRe = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

// NICDevice builds an <interface>.
func NICDevice(s NICSpec) (libvirtxml.DomainInterface, error) {
	i := libvirtxml.DomainInterface{Source: &libvirtxml.DomainInterfaceSource{}}
	if s.Source == "" {
		return i, fmt.Errorf("interface source is required")
	}
	switch s.Type {
	case "", "network":
		i.Source.Network = &libvirtxml.DomainInterfaceSourceNetwork{Network: s.Source}
	case "bridge":
		i.Source.Bridge = &libvirtxml.DomainInterfaceSourceBridge{Bridge: s.Source}
	case "direct":
		mode := s.Mode
		if mode == "" {
			mode = "bridge"
		}
		i.Source.Direct = &libvirtxml.DomainInterfaceSourceDirect{Dev: s.Source, Mode: mode}
	default:
		return i, fmt.Errorf("unknown interface type %q", s.Type)
	}
	model := s.Model
	if model == "" {
		model = "virtio"
	}
	i.Model = &libvirtxml.DomainInterfaceModel{Type: model}
	if s.MAC != "" {
		if !macRe.MatchString(s.MAC) {
			return i, fmt.Errorf("invalid MAC address %q", s.MAC)
		}
		i.MAC = &libvirtxml.DomainInterfaceMAC{Address: strings.ToLower(s.MAC)}
	}
	return i, nil
}

// FilesystemDevice builds a <filesystem>.
func FilesystemDevice(s FilesystemSpec) (libvirtxml.DomainFilesystem, error) {
	f := libvirtxml.DomainFilesystem{}
	if !strings.HasPrefix(s.Source, "/") {
		return f, fmt.Errorf("source must be an absolute host path")
	}
	if !tagRe.MatchString(s.Target) {
		return f, fmt.Errorf("mount tag must be 1-36 characters of A-Z a-z 0-9 _ . -")
	}
	f.Source = &libvirtxml.DomainFilesystemSource{Mount: &libvirtxml.DomainFilesystemSourceMount{Dir: s.Source}}
	f.Target = &libvirtxml.DomainFilesystemTarget{Dir: s.Target}
	switch s.Driver {
	case "", "virtiofs":
		f.Driver = &libvirtxml.DomainFilesystemDriver{Type: "virtiofs"}
		f.AccessMode = "passthrough"
	case "9p", "virtio-9p", "path":
		f.AccessMode = "mapped"
	default:
		return f, fmt.Errorf("unknown filesystem driver %q", s.Driver)
	}
	if s.ReadOnly {
		f.ReadOnly = &libvirtxml.DomainFilesystemReadOnly{}
	}
	return f, nil
}

// EnsureSharedMemory enables the memory backing virtiofs needs. It reports
// whether the definition changed.
func EnsureSharedMemory(d *libvirtxml.Domain) bool {
	if d.MemoryBacking != nil && d.MemoryBacking.MemoryAccess != nil && d.MemoryBacking.MemoryAccess.Mode == "shared" {
		return false
	}
	if d.MemoryBacking == nil {
		d.MemoryBacking = &libvirtxml.DomainMemoryBacking{}
	}
	if d.MemoryBacking.MemorySource == nil && d.MemoryBacking.MemoryHugePages == nil {
		d.MemoryBacking.MemorySource = &libvirtxml.DomainMemorySource{Type: "memfd"}
	}
	d.MemoryBacking.MemoryAccess = &libvirtxml.DomainMemoryAccess{Mode: "shared"}
	return true
}

// Device lookup by the stable keys the API uses. Each returns the
// marshalled device XML, or "" when the domain does not have it.

func FindDisk(d *libvirtxml.Domain, target string) (string, *libvirtxml.DomainDisk) {
	if d.Devices == nil {
		return "", nil
	}
	for i := range d.Devices.Disks {
		x := &d.Devices.Disks[i]
		if x.Target != nil && x.Target.Dev == target {
			s, _ := x.Marshal()
			return s, x
		}
	}
	return "", nil
}

func FindInterface(d *libvirtxml.Domain, mac string) (string, *libvirtxml.DomainInterface) {
	if d.Devices == nil {
		return "", nil
	}
	for i := range d.Devices.Interfaces {
		x := &d.Devices.Interfaces[i]
		if x.MAC != nil && strings.EqualFold(x.MAC.Address, mac) {
			s, _ := x.Marshal()
			return s, x
		}
	}
	return "", nil
}

func FindFilesystem(d *libvirtxml.Domain, tag string) (int, bool) {
	if d.Devices == nil {
		return -1, false
	}
	for i, x := range d.Devices.Filesystems {
		if x.Target != nil && x.Target.Dir == tag {
			return i, true
		}
	}
	return -1, false
}

func FindHostdev(d *libvirtxml.Domain, id string) string {
	if d.Devices == nil {
		return ""
	}
	for _, x := range d.Devices.Hostdevs {
		if h, ok := hostdevView(x); ok && h.ID == id {
			s, _ := x.Marshal()
			return s
		}
	}
	return ""
}

// HostdevID returns the key under which a host device appears in
// DomainDetail.Hostdevs once attached.
func HostdevID(h HostDevice) string {
	if h.Type == "pci" {
		return "pci_" + h.Address
	}
	return "usb_" + h.VendorID + "_" + h.ProductID
}

// MediaXML returns a cdrom disk with a new (or no) source, for update.
func MediaXML(cur libvirtxml.DomainDisk, path string) (string, error) {
	if cur.Device != "cdrom" && cur.Device != "floppy" {
		return "", fmt.Errorf("%s is not a removable drive", cur.Target.Dev)
	}
	n := libvirtxml.DomainDisk{Device: cur.Device, Driver: cur.Driver, Target: cur.Target, ReadOnly: cur.ReadOnly, Boot: cur.Boot, Alias: cur.Alias, Address: cur.Address}
	if path != "" {
		n.Source = &libvirtxml.DomainDiskSource{File: &libvirtxml.DomainDiskSourceFile{File: path}}
	}
	return n.Marshal()
}

// SetLinkState returns interface XML with a new link state, for update.
func SetLinkState(cur libvirtxml.DomainInterface, up bool) (string, error) {
	st := "down"
	if up {
		st = "up"
	}
	cur.Link = &libvirtxml.DomainInterfaceLink{State: st}
	return cur.Marshal()
}
