package virt

import (
	"fmt"
	"slices"
	"strings"

	"libvirt.org/go/libvirtxml"
)

// HostCaps summarises what a node can run; it drives the create-VM form.
type HostCaps struct {
	Arch           string   `json:"arch"`
	DomainType     string   `json:"domainType"` // kvm or qemu (emulation)
	Emulator       string   `json:"emulator"`
	Machines       []string `json:"machines"`
	DefaultMachine string   `json:"defaultMachine"`
	MaxVCPUs       int      `json:"maxVcpus"`
	Firmwares      []string `json:"firmwares"` // bios, efi
	SecureBoot     bool     `json:"secureBoot"`
	TPM            bool     `json:"tpm"`      // emulated TPM 2.0 (swtpm) available
	Virtiofs       bool     `json:"virtiofs"` // virtiofsd available
	Videos         []string `json:"videos"`
	GraphicsTypes  []string `json:"graphics"`
}

func enumValues(d *libvirtxml.DomainCapsDevice, name string) []string {
	if d == nil || d.Supported != "yes" {
		return nil
	}
	for _, e := range d.Enums {
		if e.Name == name {
			return e.Values
		}
	}
	return nil
}

// usefulMachine hides the dozens of embedded boards QEMU emulates.
func usefulMachine(arch, m string) bool {
	switch arch {
	case "x86_64", "i686":
		return m == "q35" || m == "pc" || strings.HasPrefix(m, "pc-q35-") || strings.HasPrefix(m, "pc-i440fx-")
	case "aarch64", "armv7l", "riscv64":
		return m == "virt" || strings.HasPrefix(m, "virt-")
	}
	return true
}

func defaultMachine(arch string) string {
	switch arch {
	case "x86_64", "i686":
		return "q35"
	case "aarch64", "armv7l", "riscv64":
		return "virt"
	case "ppc64le", "ppc64":
		return "pseries"
	case "s390x":
		return "s390-ccw-virtio"
	}
	return ""
}

// ParseCaps extracts the guest capabilities for the host architecture.
func ParseCaps(capsXML string) (HostCaps, error) {
	var c libvirtxml.Caps
	if err := c.Unmarshal(capsXML); err != nil {
		return HostCaps{}, err
	}
	hc := HostCaps{Firmwares: []string{"bios"}}
	if c.Host.CPU != nil {
		hc.Arch = c.Host.CPU.Arch
	}
	for _, g := range c.Guests {
		if g.OSType != "hvm" || g.Arch.Name != hc.Arch {
			continue
		}
		hc.Emulator = g.Arch.Emulator
		hc.DomainType = "qemu"
		for _, d := range g.Arch.Domains {
			if d.Type == "kvm" {
				hc.DomainType = "kvm"
			}
		}
		seen := map[string]bool{}
		for _, m := range g.Arch.Machines {
			if m.Deprecated == "yes" {
				continue
			}
			for _, n := range []string{m.Name, m.Canonical} {
				if n != "" && !seen[n] && usefulMachine(hc.Arch, n) {
					seen[n] = true
					hc.Machines = append(hc.Machines, n)
				}
			}
			if m.MaxCPUs > hc.MaxVCPUs {
				hc.MaxVCPUs = m.MaxCPUs
			}
		}
		break
	}
	if hc.Emulator == "" {
		return hc, fmt.Errorf("host has no hardware virtualization guest for %s", hc.Arch)
	}
	slices.Sort(hc.Machines)
	hc.DefaultMachine = defaultMachine(hc.Arch)
	if !slices.Contains(hc.Machines, hc.DefaultMachine) && len(hc.Machines) > 0 {
		hc.DefaultMachine = hc.Machines[0]
	}
	return hc, nil
}

// ApplyDomainCaps adds firmware information from domain capabilities.
func (hc *HostCaps) ApplyDomainCaps(domCapsXML string) {
	var dc libvirtxml.DomainCaps
	if dc.Unmarshal(domCapsXML) != nil {
		return
	}
	if dc.VCPU != nil && dc.VCPU.Max > 0 {
		hc.MaxVCPUs = int(dc.VCPU.Max)
	}
	if dev := dc.Devices; dev != nil {
		hc.TPM = slices.Contains(enumValues(dev.TPM, "backendModel"), "emulator")
		hc.Virtiofs = slices.Contains(enumValues(dev.FileSystem, "driverType"), "virtiofs")
		hc.Videos = enumValues(dev.Video, "modelType")
		hc.GraphicsTypes = enumValues(dev.Graphics, "type")
	}
	if dc.OS == nil {
		return
	}
	for _, e := range dc.OS.Enums {
		if e.Name == "firmware" {
			for _, v := range e.Values {
				if v == "efi" && !slices.Contains(hc.Firmwares, "efi") {
					hc.Firmwares = append(hc.Firmwares, "efi")
				}
			}
		}
	}
	if dc.OS.Loader != nil {
		for _, e := range dc.OS.Loader.Enums {
			if e.Name == "secure" && slices.Contains(e.Values, "yes") {
				hc.SecureBoot = true
			}
		}
	}
	// Firmware-less architectures (e.g. aarch64 virt) only boot via UEFI.
	if hc.Arch == "aarch64" {
		hc.Firmwares = []string{"efi"}
	}
}

// HostDevice is a PCI or USB device that can be passed to a VM.
type HostDevice struct {
	ID         string `json:"id"` // e.g. pci_0000_01_00_0
	Type       string `json:"type"`
	Address    string `json:"address"`
	Vendor     string `json:"vendor"`
	Product    string `json:"product"`
	VendorID   string `json:"vendorId"`
	ProductID  string `json:"productId"`
	Class      string `json:"class,omitempty"`
	IOMMUGroup int    `json:"iommuGroup"`
	Driver     string `json:"driver,omitempty"`
	// UsedBy is filled in by the API layer.
	UsedBy string `json:"usedBy,omitempty"`
}

// ParseNodeDevice converts node device XML into a HostDevice.
func ParseNodeDevice(x string) (HostDevice, bool) {
	var nd libvirtxml.NodeDevice
	if nd.Unmarshal(x) != nil {
		return HostDevice{}, false
	}
	h := HostDevice{ID: nd.Name, IOMMUGroup: -1}
	if nd.Driver != nil {
		h.Driver = nd.Driver.Name
	}
	switch c := nd.Capability; {
	case c.PCI != nil:
		p := c.PCI
		u := func(x *uint) uint {
			if x == nil {
				return 0
			}
			return *x
		}
		h.Type = "pci"
		h.Address = fmt.Sprintf("%04x:%02x:%02x.%x", u(p.Domain), u(p.Bus), u(p.Slot), u(p.Function))
		h.Vendor, h.VendorID = p.Vendor.Name, p.Vendor.ID
		h.Product, h.ProductID = p.Product.Name, p.Product.ID
		h.Class = p.Class
		if p.IOMMUGroup != nil {
			h.IOMMUGroup = p.IOMMUGroup.Number
		}
		// Bridges and host controllers are never useful to pass through.
		if strings.HasPrefix(h.Class, "0x0604") || strings.HasPrefix(h.Class, "0x0600") {
			return h, false
		}
	case c.USBDevice != nil:
		u := c.USBDevice
		h.Type = "usb"
		h.Address = fmt.Sprintf("%03d:%03d", u.Bus, u.Device)
		h.Vendor, h.VendorID = u.Vendor.Name, u.Vendor.ID
		h.Product, h.ProductID = u.Product.Name, u.Product.ID
		// Root hubs.
		if h.VendorID == "0x1d6b" {
			return h, false
		}
	default:
		return h, false
	}
	return h, true
}

// HostdevXML builds a <hostdev> element for a host device.
func HostdevXML(h HostDevice) (string, error) {
	hd := libvirtxml.DomainHostdev{Managed: "yes"}
	switch h.Type {
	case "pci":
		var dom, bus, slot, fn uint
		if _, err := fmt.Sscanf(h.Address, "%x:%x:%x.%x", &dom, &bus, &slot, &fn); err != nil {
			return "", fmt.Errorf("bad pci address %q", h.Address)
		}
		hd.SubsysPCI = &libvirtxml.DomainHostdevSubsysPCI{Source: &libvirtxml.DomainHostdevSubsysPCISource{
			Address: &libvirtxml.DomainAddressPCI{Domain: &dom, Bus: &bus, Slot: &slot, Function: &fn},
		}}
	case "usb":
		hd.Managed = ""
		hd.SubsysUSB = &libvirtxml.DomainHostdevSubsysUSB{Source: &libvirtxml.DomainHostdevSubsysUSBSource{
			Vendor:  &libvirtxml.DomainHostDevProductVendorID{ID: h.VendorID},
			Product: &libvirtxml.DomainHostDevProductVendorID{ID: h.ProductID},
		}}
	default:
		return "", fmt.Errorf("unsupported device type %q", h.Type)
	}
	return hd.Marshal()
}
