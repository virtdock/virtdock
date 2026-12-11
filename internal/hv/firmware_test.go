package hv

import (
	"slices"
	"strings"
	"testing"
)

// The test VM on a Debian host, as libvirt 11 shows it.
const debianUEFI = `<domain type='kvm'>
  <name>test</name>
  <os firmware='efi'>
    <type arch='x86_64' machine='pc-q35-10.0'>hvm</type>
    <firmware>
      <feature enabled='no' name='enrolled-keys'/>
      <feature enabled='no' name='secure-boot'/>
    </firmware>
    <loader readonly='yes' type='pflash' format='raw'>/usr/share/OVMF/OVMF_CODE_4M.fd</loader>
    <nvram template='/usr/share/OVMF/OVMF_VARS_4M.fd' templateFormat='raw' format='raw'>/var/lib/libvirt/qemu/nvram/test_VARS.fd</nvram>
    <boot dev='hd'/>
  </os>
  <devices><disk type='file'><source file='/x.qcow2'/></disk></devices>
</domain>`

func TestAdaptFirmware(t *testing.T) {
	fedora := []string{"/usr/share/edk2/ovmf/OVMF_CODE_4M.qcow2", "/usr/share/edk2/ovmf/OVMF_CODE.fd"}
	out, changed, err := AdaptFirmware(debianUEFI, fedora)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if strings.Contains(out, "<loader") || strings.Contains(out, "<nvram") {
		t.Fatalf("loader/nvram left:\n%s", out)
	}
	for _, keep := range []string{"<os firmware='efi'>", "name='secure-boot'", "<boot dev='hd'/>", "<source file='/x.qcow2'/>"} {
		if !strings.Contains(out, keep) {
			t.Errorf("lost %q:\n%s", keep, out)
		}
	}
	info, err := DomainOS(out)
	if err != nil || info.Arch != "x86_64" || info.Machine != "pc-q35-10.0" || info.Loader != "" {
		t.Errorf("result doesn't parse as expected: %+v %v", info, err)
	}

	// The target has the same firmware: nothing changes.
	if _, changed, _ := AdaptFirmware(debianUEFI, []string{"/usr/share/OVMF/OVMF_CODE_4M.fd"}); changed {
		t.Error("changed although the target has the loader")
	}
	// Firmware chosen by hand (no firmware='efi'): left alone, the plan warns.
	manual := strings.Replace(debianUEFI, "<os firmware='efi'>", "<os>", 1)
	if _, changed, _ := AdaptFirmware(manual, fedora); changed {
		t.Error("changed a VM with a hand-picked loader")
	}
	// BIOS VMs have no loader.
	bios := `<domain><os><type arch='x86_64' machine='pc-q35-11.1'>hvm</type></os></domain>`
	if _, changed, _ := AdaptFirmware(bios, fedora); changed {
		t.Error("changed a BIOS VM")
	}
}

func TestFirmwareAndMachines(t *testing.T) {
	domcaps := `<domainCapabilities><os supported='yes'><loader supported='yes'>
	  <value>/usr/share/OVMF/OVMF_CODE_4M.fd</value><enum name='type'><value>pflash</value></enum>
	</loader></os></domainCapabilities>`
	got, err := FirmwarePaths(domcaps)
	if err != nil || !slices.Equal(got, []string{"/usr/share/OVMF/OVMF_CODE_4M.fd"}) {
		t.Fatalf("%v %v", got, err)
	}
	caps := `<capabilities><guest><os_type>hvm</os_type><arch name='x86_64'>
	  <machine maxCpus='288'>pc-q35-10.0</machine><machine canonical='pc-q35-10.0' maxCpus='288'>q35</machine>
	  <machine>pc-i440fx-10.0</machine>
	  <domain type='kvm'/></arch></guest>
	  <guest><arch name='aarch64'><machine>virt-10.0</machine></arch></guest></capabilities>`
	m, err := Machines(caps, "x86_64")
	if err != nil || !slices.Contains(m, "pc-q35-10.0") || !slices.Contains(m, "q35") || slices.Contains(m, "virt-10.0") {
		t.Fatalf("%v %v", m, err)
	}
}
