package virt

import "testing"

// Trimmed from a real ThinkCentre's `virsh sysinfo` (serials removed).
const lenovoSysinfo = `<sysinfo type='smbios'>
  <bios><entry name='vendor'>LENOVO</entry><entry name='version'>M2WKT63A</entry><entry name='date'>11/24/2025</entry></bios>
  <system><entry name='manufacturer'>LENOVO</entry><entry name='product'>11DGS14800</entry><entry name='version'>ThinkCentre M90q</entry><entry name='family'>ThinkCentre M90q</entry><entry name='serial'>SECRET</entry></system>
  <baseBoard><entry name='manufacturer'>LENOVO</entry><entry name='product'>316A</entry><entry name='version'>NOK</entry><entry name='location'>Default string</entry></baseBoard>
  <processor><entry name='socket_destination'>U3E1</entry><entry name='family'>Core i5</entry><entry name='manufacturer'>Intel(R) Corporation</entry><entry name='version'>Intel(R) Core(TM) i5-10500T CPU @ 2.30GHz</entry><entry name='max_speed'>3800 MHz</entry><entry name='part_number'>To Be Filled By O.E.M.</entry></processor>
  <memory_device><entry name='size'>16 GB</entry><entry name='form_factor'>SODIMM</entry><entry name='locator'>ChannelA-DIMM0</entry><entry name='bank_locator'>BANK 0</entry><entry name='type'>DDR4</entry><entry name='speed'>2667 MT/s</entry><entry name='manufacturer'>Samsung</entry><entry name='part_number'>M471A2K43CB1-CTD</entry></memory_device>
  <memory_device><entry name='size'>No Module Installed</entry><entry name='locator'>ChannelA-DIMM1</entry></memory_device>
  <memory_device><entry name='size'>8 GB</entry><entry name='locator'>ChannelB-DIMM0</entry><entry name='bank_locator'>Not Specified</entry><entry name='type'>DDR4</entry></memory_device>
</sysinfo>`

const nicXML = `<device><name>pci_0000_03_00_0</name><driver><name>igb</name></driver><capability type='pci'><class>0x020000</class><domain>0</domain><bus>3</bus><slot>0</slot><function>0</function><product id='0x1521'>I350 Gigabit Network Connection</product><vendor id='0x8086'>Intel Corporation</vendor></capability></device>`
const bridgeXML = `<device><name>pci_0000_00_1c_0</name><capability type='pci'><class>0x060400</class><domain>0</domain><bus>0</bus><slot>28</slot><function>0</function><product id='0x1e10'>7 Series PCI Express Root Port 1</product><vendor id='0x8086'>Intel Corporation</vendor></capability></device>`
const usbXML = `<device><name>usb_1_4</name><capability type='usb_device'><bus>1</bus><device>4</device><product id='0x5591'>Ultra Fit</product><vendor id='0x0781'>SanDisk</vendor></capability></device>`

func TestParseHardware(t *testing.T) {
	hw, err := ParseHardware(lenovoSysinfo, []string{nicXML, bridgeXML, usbXML})
	if err != nil {
		t.Fatal(err)
	}
	if hw.System != (HWSystem{Vendor: "LENOVO", Product: "11DGS14800", Version: "ThinkCentre M90q", Family: "ThinkCentre M90q"}) {
		t.Errorf("system: %+v", hw.System)
	}
	if hw.BIOS != (HWBIOS{Vendor: "LENOVO", Version: "M2WKT63A", Date: "11/24/2025"}) {
		t.Errorf("bios: %+v", hw.BIOS)
	}
	if hw.Board.Product != "316A" {
		t.Errorf("board: %+v", hw.Board)
	}
	if len(hw.CPUs) != 1 || hw.CPUs[0].Model != "Intel(R) Core(TM) i5-10500T CPU @ 2.30GHz" || hw.CPUs[0].MaxMHz != 3800 {
		t.Errorf("cpus: %+v", hw.CPUs)
	}
	// The empty slot is skipped; placeholders become empty.
	if len(hw.Memory) != 2 || hw.Memory[0].Size != "16 GB" || hw.Memory[0].Manufacturer != "Samsung" || hw.Memory[1].Bank != "" {
		t.Errorf("memory: %+v", hw.Memory)
	}
	// PCI only (USB left out), sorted by class: Bridge before Network controller.
	if len(hw.PCI) != 2 || hw.PCI[0].Class != "Bridge" || hw.PCI[1].Class != "Network controller" ||
		hw.PCI[1].Address != "0000:03:00.0" || hw.PCI[1].Driver != "igb" || hw.PCI[1].Product != "I350 Gigabit Network Connection" {
		t.Errorf("pci: %+v", hw.PCI)
	}
}

func TestParseHardwareEmpty(t *testing.T) {
	hw, err := ParseHardware("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if hw.CPUs == nil || hw.Memory == nil || hw.PCI == nil {
		t.Error("lists must be empty, not nil (they're sent as JSON)")
	}
	if _, err := ParseHardware("<sysinfo", nil); err == nil {
		t.Error("bad XML: expected an error")
	}
}

func TestPCIClassName(t *testing.T) {
	for in, want := range map[string]string{"0x020000": "Network controller", "0x0c0330": "Serial bus controller", "0X030000": "Display controller", "0xff0000": "Unknown", "": "Unknown"} {
		if got := PCIClassName(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
