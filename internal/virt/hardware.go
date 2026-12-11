package virt

import (
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"libvirt.org/go/libvirtxml"
)

// Hardware is a host's inventory: what the machine is, its BIOS, CPUs,
// memory modules and PCI devices. Serial numbers and UUIDs are left out on
// purpose: viewers can read this.
type Hardware struct {
	System HWSystem   `json:"system"`
	BIOS   HWBIOS     `json:"bios"`
	Board  HWSystem   `json:"board"`
	CPUs   []HWCPU    `json:"cpus"`
	Memory []HWMemory `json:"memory"`
	PCI    []HWPCI    `json:"pci"`
}

type HWSystem struct {
	Vendor  string `json:"vendor,omitempty"`
	Product string `json:"product,omitempty"`
	Version string `json:"version,omitempty"`
	Family  string `json:"family,omitempty"`
}

type HWBIOS struct {
	Vendor  string `json:"vendor,omitempty"`
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
}

type HWCPU struct {
	Socket string `json:"socket,omitempty"`
	Model  string `json:"model,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Family string `json:"family,omitempty"`
	MaxMHz int    `json:"maxMhz,omitempty"`
}

type HWMemory struct {
	Locator      string `json:"locator,omitempty"`
	Bank         string `json:"bank,omitempty"`
	Size         string `json:"size"`
	Type         string `json:"type,omitempty"`
	FormFactor   string `json:"formFactor,omitempty"`
	Speed        string `json:"speed,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	PartNumber   string `json:"partNumber,omitempty"`
}

type HWPCI struct {
	Address string `json:"address"`
	Class   string `json:"class"`
	Product string `json:"product,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Driver  string `json:"driver,omitempty"`
}

type smbiosEntry struct {
	Name  string `xml:"name,attr"`
	Value string `xml:",chardata"`
}

type smbiosGroup struct {
	Entries []smbiosEntry `xml:"entry"`
}

func (g *smbiosGroup) get(name string) string {
	if g == nil {
		return ""
	}
	for _, e := range g.Entries {
		if e.Name == name {
			return clean(e.Value)
		}
	}
	return ""
}

type sysinfoXML struct {
	BIOS      *smbiosGroup  `xml:"bios"`
	System    *smbiosGroup  `xml:"system"`
	BaseBoard *smbiosGroup  `xml:"baseBoard"`
	Processor []smbiosGroup `xml:"processor"`
	Memory    []smbiosGroup `xml:"memory_device"`
}

// placeholders are what firmware vendors put in fields they didn't fill in.
var placeholders = []string{
	"not specified", "to be filled by o.e.m.", "fill by oem", "default string", "none",
	"invalid", "not available", "unknown", "system product name", "system manufacturer",
	"system version", "o.e.m.", "oem",
}

func clean(s string) string {
	s = strings.TrimSpace(s)
	if slices.Contains(placeholders, strings.ToLower(s)) {
		return ""
	}
	return s
}

// pciClasses names PCI base classes (the first byte of the class code).
var pciClasses = map[string]string{
	"00": "Unclassified device", "01": "Mass storage controller", "02": "Network controller",
	"03": "Display controller", "04": "Multimedia controller", "05": "Memory controller",
	"06": "Bridge", "07": "Communication controller", "08": "Generic system peripheral",
	"09": "Input device controller", "0a": "Docking station", "0b": "Processor",
	"0c": "Serial bus controller", "0d": "Wireless controller", "0e": "Intelligent controller",
	"0f": "Satellite communications controller", "10": "Encryption controller",
	"11": "Signal processing controller", "12": "Processing accelerator",
	"13": "Non-essential instrumentation", "40": "Coprocessor",
}

// PCIClassName turns a class code such as 0x020000 into "Network controller".
func PCIClassName(class string) string {
	c := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(class, "0x"), "0X"))
	if len(c) < 2 {
		return "Unknown"
	}
	if name, ok := pciClasses[c[:2]]; ok {
		return name
	}
	return "Unknown"
}

// ParseHardware builds the inventory from libvirt's <sysinfo> and the host's
// node device XML (as returned by NodeDevices). Either may be empty.
func ParseHardware(sysinfo string, nodeDevices []string) (Hardware, error) {
	hw := Hardware{CPUs: []HWCPU{}, Memory: []HWMemory{}, PCI: []HWPCI{}}
	if strings.TrimSpace(sysinfo) != "" {
		var si sysinfoXML
		if err := xml.Unmarshal([]byte(sysinfo), &si); err != nil {
			return hw, fmt.Errorf("sysinfo: %w", err)
		}
		hw.BIOS = HWBIOS{Vendor: si.BIOS.get("vendor"), Version: si.BIOS.get("version"), Date: si.BIOS.get("date")}
		hw.System = HWSystem{Vendor: si.System.get("manufacturer"), Product: si.System.get("product"), Version: si.System.get("version"), Family: si.System.get("family")}
		hw.Board = HWSystem{Vendor: si.BaseBoard.get("manufacturer"), Product: si.BaseBoard.get("product"), Version: si.BaseBoard.get("version")}
		for i := range si.Processor {
			p := &si.Processor[i]
			c := HWCPU{Socket: p.get("socket_destination"), Model: p.get("version"), Vendor: p.get("manufacturer"), Family: p.get("family")}
			if mhz, ok := strings.CutSuffix(p.get("max_speed"), " MHz"); ok {
				c.MaxMHz, _ = strconv.Atoi(mhz)
			}
			if c.Model != "" || c.Family != "" {
				hw.CPUs = append(hw.CPUs, c)
			}
		}
		for i := range si.Memory {
			m := &si.Memory[i]
			size := m.get("size")
			// Empty slots report "No Module Installed" (or nothing).
			if size == "" || !strings.ContainsAny(size, "0123456789") {
				continue
			}
			hw.Memory = append(hw.Memory, HWMemory{
				Locator: m.get("locator"), Bank: m.get("bank_locator"), Size: size, Type: m.get("type"),
				FormFactor: m.get("form_factor"), Speed: m.get("speed"),
				Manufacturer: m.get("manufacturer"), PartNumber: m.get("part_number"),
			})
		}
	}
	for _, x := range nodeDevices {
		var nd libvirtxml.NodeDevice
		if nd.Unmarshal(x) != nil || nd.Capability.PCI == nil {
			continue
		}
		p := nd.Capability.PCI
		u := func(x *uint) uint {
			if x == nil {
				return 0
			}
			return *x
		}
		d := HWPCI{
			Address: fmt.Sprintf("%04x:%02x:%02x.%x", u(p.Domain), u(p.Bus), u(p.Slot), u(p.Function)),
			Class:   PCIClassName(p.Class),
			Product: p.Product.Name, Vendor: p.Vendor.Name,
		}
		if nd.Driver != nil {
			d.Driver = nd.Driver.Name
		}
		hw.PCI = append(hw.PCI, d)
	}
	slices.SortFunc(hw.PCI, func(a, b HWPCI) int {
		if c := strings.Compare(a.Class, b.Class); c != 0 {
			return c
		}
		return strings.Compare(a.Address, b.Address)
	})
	return hw, nil
}
