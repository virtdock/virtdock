package node

import (
	"context"
	"strings"
	"testing"
)

type fakePlatform struct{ caps, domcaps string }

func (f fakePlatform) Capabilities(context.Context) (string, error) { return f.caps, nil }
func (f fakePlatform) DomainCapabilities(context.Context, string, string, string) (string, error) {
	return f.domcaps, nil
}

// virt2: Debian 13, QEMU 10.0.
var virt2 = fakePlatform{
	caps: `<capabilities><guest><arch name='x86_64'>
	  <machine>pc-q35-9.2</machine><machine>pc-q35-10.0</machine><machine canonical='pc-q35-10.0'>q35</machine>
	  <machine>pc-i440fx-10.0</machine></arch></guest></capabilities>`,
	domcaps: `<domainCapabilities><os><loader><value>/usr/share/OVMF/OVMF_CODE_4M.fd</value></loader></os></domainCapabilities>`,
}

func TestPlatformIssues(t *testing.T) {
	// A VM made on Fedora (QEMU 11.1) can't run on virt2.
	newer := `<domain><os><type arch='x86_64' machine='pc-q35-11.1'>hvm</type></os></domain>`
	is := platformIssues(context.Background(), virt2, "virt2", newer)
	if len(is) != 1 || is[0].Level != "error" || !strings.Contains(is[0].Msg, "change its machine type to pc-q35-10.0") {
		t.Fatalf("%+v", is)
	}

	// Automatic UEFI firmware from Fedora: virtdock adapts it, no issue.
	auto := `<domain><os firmware='efi'><type arch='x86_64' machine='pc-q35-10.0'>hvm</type>
	  <loader readonly='yes' type='pflash' format='qcow2'>/usr/share/edk2/ovmf/OVMF_CODE_4M.qcow2</loader></os></domain>`
	if is := platformIssues(context.Background(), virt2, "virt2", auto); len(is) != 0 {
		t.Fatalf("auto firmware: %+v", is)
	}

	// Hand-picked firmware the target lacks: a warning.
	manual := strings.Replace(auto, " firmware='efi'", "", 1)
	if is := platformIssues(context.Background(), virt2, "virt2", manual); len(is) != 1 || is[0].Level != "warn" {
		t.Fatalf("manual firmware: %+v", is)
	}

	// Machine type by alias, BIOS: fine.
	if is := platformIssues(context.Background(), virt2, "virt2", `<domain><os><type arch='x86_64' machine='q35'>hvm</type></os></domain>`); len(is) != 0 {
		t.Fatalf("alias: %+v", is)
	}
}

func TestNewestLike(t *testing.T) {
	have := []string{"pc-q35-9.2", "pc-q35-10.0", "pc-q35-10.10", "q35", "pc-i440fx-11.0"}
	if got := newestLike(have, "pc-q35-11.1"); got != "pc-q35-10.10" {
		t.Fatalf("got %q", got)
	}
}
