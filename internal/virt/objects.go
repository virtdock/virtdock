package virt

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"libvirt.org/go/libvirtxml"
)

// ---- Virtual networks ----

type Network struct {
	Name       string `json:"name"`
	UUID       string `json:"uuid"`
	Mode       string `json:"mode"` // nat, route, open, isolated, bridge, ...
	Bridge     string `json:"bridge"`
	ForwardDev string `json:"forwardDev,omitempty"`
	IPv4       string `json:"ipv4,omitempty"` // CIDR of the host side
	IPv6       string `json:"ipv6,omitempty"`
	DHCPStart  string `json:"dhcpStart,omitempty"`
	DHCPEnd    string `json:"dhcpEnd,omitempty"`
	Domain     string `json:"domain,omitempty"`
	Active     bool   `json:"active"`
	Autostart  bool   `json:"autostart"`
	Persistent bool   `json:"persistent"`
	XML        string `json:"xml,omitempty"`
}

func ParseNetwork(x string) (Network, error) {
	var n libvirtxml.Network
	if err := n.Unmarshal(x); err != nil {
		return Network{}, err
	}
	out := Network{Name: n.Name, UUID: n.UUID, Mode: "isolated"}
	if n.Forward != nil {
		out.Mode = n.Forward.Mode
		if out.Mode == "" {
			out.Mode = "nat"
		}
		out.ForwardDev = n.Forward.Dev
	}
	if n.Bridge != nil {
		out.Bridge = n.Bridge.Name
	}
	if n.Domain != nil {
		out.Domain = n.Domain.Name
	}
	for _, ip := range n.IPs {
		prefix := int(ip.Prefix)
		if ip.Netmask != "" {
			if m, err := netip.ParseAddr(ip.Netmask); err == nil {
				prefix = maskBits(m)
			}
		}
		cidr := ip.Address + "/" + strconv.Itoa(prefix)
		if ip.Family == "ipv6" || strings.Contains(ip.Address, ":") {
			out.IPv6 = cidr
			continue
		}
		out.IPv4 = cidr
		if ip.DHCP != nil && len(ip.DHCP.Ranges) > 0 {
			out.DHCPStart, out.DHCPEnd = ip.DHCP.Ranges[0].Start, ip.DHCP.Ranges[0].End
		}
	}
	return out, nil
}

func maskBits(m netip.Addr) int {
	n := 0
	for _, b := range m.AsSlice() {
		for i := 7; i >= 0; i-- {
			if b&(1<<i) != 0 {
				n++
			}
		}
	}
	return n
}

// NetworkSpec is what the UI submits to create a network.
type NetworkSpec struct {
	Name       string `json:"name"`
	Mode       string `json:"mode"`       // nat, route, open, isolated, bridge
	Bridge     string `json:"bridge"`     // host bridge for mode=bridge
	ForwardDev string `json:"forwardDev"` // optional uplink for nat/route
	IPv4       string `json:"ipv4"`       // e.g. 192.168.150.1/24
	DHCP       bool   `json:"dhcp"`
	DHCPStart  string `json:"dhcpStart"`
	DHCPEnd    string `json:"dhcpEnd"`
	Domain     string `json:"domain"`
	Autostart  bool   `json:"autostart"`
}

func NetworkXML(s NetworkSpec) (string, error) {
	if !ValidName(s.Name) {
		return "", fmt.Errorf("invalid network name")
	}
	n := libvirtxml.Network{Name: s.Name}
	switch s.Mode {
	case "nat", "route", "open":
		n.Forward = &libvirtxml.NetworkForward{Mode: s.Mode, Dev: s.ForwardDev}
	case "isolated", "":
	case "bridge":
		if s.Bridge == "" {
			return "", fmt.Errorf("choose the host bridge")
		}
		n.Forward = &libvirtxml.NetworkForward{Mode: "bridge"}
		n.Bridge = &libvirtxml.NetworkBridge{Name: s.Bridge}
		return n.Marshal()
	default:
		return "", fmt.Errorf("unknown network mode %q", s.Mode)
	}
	n.Bridge = &libvirtxml.NetworkBridge{STP: "on", Delay: "0"}
	if s.Domain != "" {
		n.Domain = &libvirtxml.NetworkDomain{Name: s.Domain, LocalOnly: "yes"}
	}
	if s.IPv4 != "" {
		pfx, err := netip.ParsePrefix(s.IPv4)
		if err != nil || !pfx.Addr().Is4() {
			return "", fmt.Errorf("IPv4 must be an address with prefix, e.g. 192.168.150.1/24")
		}
		ip := libvirtxml.NetworkIP{Address: pfx.Addr().String(), Prefix: uint(pfx.Bits())}
		if s.DHCP {
			start, end := s.DHCPStart, s.DHCPEnd
			if start == "" || end == "" {
				start, end = defaultRange(pfx)
			}
			for _, a := range []string{start, end} {
				x, err := netip.ParseAddr(a)
				if err != nil || !pfx.Masked().Contains(x) {
					return "", fmt.Errorf("DHCP range %s is not inside %s", a, pfx.Masked())
				}
			}
			ip.DHCP = &libvirtxml.NetworkDHCP{Ranges: []libvirtxml.NetworkDHCPRange{{Start: start, End: end}}}
		}
		n.IPs = []libvirtxml.NetworkIP{ip}
	} else if s.Mode == "nat" || s.Mode == "route" {
		return "", fmt.Errorf("%s networks need an IPv4 address", s.Mode)
	}
	return n.Marshal()
}

func defaultRange(p netip.Prefix) (string, string) {
	base := p.Masked().Addr().As4()
	if p.Bits() > 24 {
		return p.Addr().Next().String(), p.Addr().Next().Next().String()
	}
	s, e := base, base
	s[3], e[3] = 2, 254
	return netip.AddrFrom4(s).String(), netip.AddrFrom4(e).String()
}

// ---- Storage pools and volumes ----

type Pool struct {
	Name       string `json:"name"`
	UUID       string `json:"uuid"`
	Type       string `json:"type"`
	Path       string `json:"path"`
	Source     string `json:"source,omitempty"`
	Active     bool   `json:"active"`
	Autostart  bool   `json:"autostart"`
	Persistent bool   `json:"persistent"`
	Capacity   uint64 `json:"capacity"`
	Allocation uint64 `json:"allocation"`
	Available  uint64 `json:"available"`
	XML        string `json:"xml,omitempty"`
}

func ParsePool(x string) (Pool, error) {
	var p libvirtxml.StoragePool
	if err := p.Unmarshal(x); err != nil {
		return Pool{}, err
	}
	out := Pool{Name: p.Name, UUID: p.UUID, Type: p.Type}
	if p.Target != nil {
		out.Path = p.Target.Path
	}
	if s := p.Source; s != nil {
		var parts []string
		for _, h := range s.Host {
			parts = append(parts, h.Name)
		}
		if s.Dir != nil {
			if len(parts) > 0 {
				parts[len(parts)-1] += ":" + s.Dir.Path
			} else {
				parts = append(parts, s.Dir.Path)
			}
		}
		for _, d := range s.Device {
			parts = append(parts, d.Path)
		}
		if s.Name != "" && p.Type != "dir" {
			parts = append(parts, s.Name)
		}
		out.Source = strings.Join(parts, " ")
	}
	return out, nil
}

type PoolSpec struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`       // dir, netfs, logical, fs
	Path       string   `json:"path"`       // target path (mount point / directory)
	Host       string   `json:"host"`       // netfs server
	SourcePath string   `json:"sourcePath"` // netfs export, fs device
	Format     string   `json:"format"`     // netfs: nfs, cifs; fs: auto, ext4...
	NFSVersion string   `json:"nfsVersion"` // netfs nfs: "", "3", "4", "4.1", "4.2" ("" = negotiate)
	Devices    []string `json:"devices"`    // logical: PVs
	VGName     string   `json:"vgName"`     // logical
	Build      bool     `json:"build"`
	Autostart  bool     `json:"autostart"`
}

func PoolXML(s PoolSpec) (string, error) {
	if !ValidName(s.Name) {
		return "", fmt.Errorf("invalid pool name")
	}
	p := libvirtxml.StoragePool{Type: s.Type, Name: s.Name}
	abs := func(v, what string) error {
		if !strings.HasPrefix(v, "/") {
			return fmt.Errorf("%s must be an absolute path", what)
		}
		return nil
	}
	switch s.Type {
	case "dir":
		if err := abs(s.Path, "path"); err != nil {
			return "", err
		}
		p.Target = &libvirtxml.StoragePoolTarget{Path: s.Path}
	case "netfs":
		if s.Host == "" || s.SourcePath == "" {
			return "", fmt.Errorf("server and export path are required")
		}
		if err := abs(s.Path, "mount point"); err != nil {
			return "", err
		}
		f := s.Format
		if f == "" {
			f = "nfs"
		}
		p.Source = &libvirtxml.StoragePoolSource{
			Host:   []libvirtxml.StoragePoolSourceHost{{Name: s.Host}},
			Dir:    &libvirtxml.StoragePoolSourceDir{Path: s.SourcePath},
			Format: &libvirtxml.StoragePoolSourceFormat{Type: f},
		}
		switch s.NFSVersion {
		case "":
		case "3", "4", "4.0", "4.1", "4.2":
			if f != "nfs" {
				return "", fmt.Errorf("an NFS version only applies to NFS shares")
			}
			p.Source.Protocol = &libvirtxml.StoragePoolSourceProtocol{Version: s.NFSVersion}
		default:
			return "", fmt.Errorf("unsupported NFS version %q", s.NFSVersion)
		}
		p.Target = &libvirtxml.StoragePoolTarget{Path: s.Path}
	case "fs":
		if err := abs(s.SourcePath, "device"); err != nil {
			return "", err
		}
		if err := abs(s.Path, "mount point"); err != nil {
			return "", err
		}
		f := s.Format
		if f == "" {
			f = "auto"
		}
		p.Source = &libvirtxml.StoragePoolSource{Device: []libvirtxml.StoragePoolSourceDevice{{Path: s.SourcePath}}, Format: &libvirtxml.StoragePoolSourceFormat{Type: f}}
		p.Target = &libvirtxml.StoragePoolTarget{Path: s.Path}
	case "logical":
		vg := s.VGName
		if vg == "" {
			vg = s.Name
		}
		p.Source = &libvirtxml.StoragePoolSource{Name: vg, Format: &libvirtxml.StoragePoolSourceFormat{Type: "lvm2"}}
		for _, d := range s.Devices {
			if err := abs(d, "device"); err != nil {
				return "", err
			}
			p.Source.Device = append(p.Source.Device, libvirtxml.StoragePoolSourceDevice{Path: d})
		}
		p.Target = &libvirtxml.StoragePoolTarget{Path: "/dev/" + vg}
	default:
		return "", fmt.Errorf("unsupported pool type %q", s.Type)
	}
	return p.Marshal()
}

type Volume struct {
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Type       string   `json:"type"`
	Format     string   `json:"format"`
	Capacity   uint64   `json:"capacity"`
	Allocation uint64   `json:"allocation"`
	UsedBy     []string `json:"usedBy"`
}

func ParseVolume(x string) (format string) {
	var v libvirtxml.StorageVolume
	if v.Unmarshal(x) == nil && v.Target != nil && v.Target.Format != nil {
		return v.Target.Format.Type
	}
	return ""
}

// ---- Snapshots ----

type Snapshot struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	State       string    `json:"state"`
	Created     time.Time `json:"created"`
	Parent      string    `json:"parent,omitempty"`
	Current     bool      `json:"current"`
	Memory      bool      `json:"memory"` // includes RAM (VM resumes running)
	External    bool      `json:"external"`
}

func ParseSnapshot(x string, current bool) (Snapshot, error) {
	var s libvirtxml.DomainSnapshot
	if err := s.Unmarshal(x); err != nil {
		return Snapshot{}, err
	}
	out := Snapshot{Name: s.Name, Description: s.Description, State: s.State, Current: current}
	if ts, err := strconv.ParseInt(s.CreationTime, 10, 64); err == nil {
		out.Created = time.Unix(ts, 0).UTC()
	}
	if s.Parent != nil {
		out.Parent = s.Parent.Name
	}
	if s.Memory != nil {
		out.Memory = s.Memory.Snapshot == "internal" || s.Memory.Snapshot == "external"
		out.External = s.Memory.Snapshot == "external"
	}
	if !out.Memory && (s.State == "running" || s.State == "paused") {
		out.Memory = true
	}
	if s.Disks != nil {
		for _, d := range s.Disks.Disks {
			if d.Snapshot == "external" {
				out.External = true
			}
		}
	}
	return out, nil
}

type SnapshotSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// DiskOnly takes a crash-consistent disk snapshot of a running VM
	// without saving memory.
	DiskOnly bool `json:"diskOnly"`
}

// SnapshotXML builds a snapshot request. Internal snapshots (default)
// keep everything inside the qcow2 images. External snapshots are needed
// for UEFI VMs with raw NVRAM: disks get overlay files and, for a running
// VM, memory is saved to memFile.
func SnapshotXML(s SnapshotSpec, external bool, memFile string, disks map[string]string) (string, error) {
	if s.Name == "" {
		s.Name = time.Now().UTC().Format("snap-20060102-150405")
	}
	if !ValidName(s.Name) {
		return "", fmt.Errorf("invalid snapshot name")
	}
	x := libvirtxml.DomainSnapshot{Name: s.Name, Description: s.Description}
	if external {
		x.Memory = &libvirtxml.DomainSnapshotMemory{Snapshot: "no"}
		if memFile != "" && !s.DiskOnly {
			x.Memory = &libvirtxml.DomainSnapshotMemory{Snapshot: "external", File: memFile}
		}
		x.Disks = &libvirtxml.DomainSnapshotDisks{}
		names := make([]string, 0, len(disks))
		for d := range disks {
			names = append(names, d)
		}
		sort.Strings(names)
		for _, d := range names {
			x.Disks.Disks = append(x.Disks.Disks, libvirtxml.DomainSnapshotDisk{Name: d, Snapshot: disks[d]})
		}
	} else if s.DiskOnly {
		return "", fmt.Errorf("disk-only snapshots are always external")
	}
	return x.Marshal()
}

// ResolveVolumes replaces pool/volume disk sources with the volume paths
// (file or block), which every libvirt feature (external snapshots,
// migration) supports.
func ResolveVolumes(domXML string, paths map[string]string) (string, error) {
	d, err := ParseDomain(domXML)
	if err != nil {
		return "", err
	}
	if d.Devices != nil {
		for i := range d.Devices.Disks {
			src := d.Devices.Disks[i].Source
			if src == nil || src.Volume == nil {
				continue
			}
			if p, ok := paths[src.Volume.Pool+"/"+src.Volume.Volume]; ok {
				if strings.HasPrefix(p, "/dev/") {
					d.Devices.Disks[i].Source = &libvirtxml.DomainDiskSource{Block: &libvirtxml.DomainDiskSourceBlock{Dev: p}}
				} else {
					d.Devices.Disks[i].Source = &libvirtxml.DomainDiskSource{File: &libvirtxml.DomainDiskSourceFile{File: p}}
				}
			}
		}
	}
	return d.Marshal()
}
