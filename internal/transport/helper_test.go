package transport

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestHelperCommand runs the fallback script with /bin/sh against a stub
// nc, as a host without virt-ssh-helper would.
func TestHelperCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	dir, err := os.MkdirTemp("", "vd") // short path: unix sockets are limited to ~100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "nc"), []byte("#!/bin/sh\necho \"nc $*\"\n"), 0o755); err != nil { // #nosec G306 -- test stub must be executable
		t.Fatal(err)
	}
	monolithic, modular := filepath.Join(dir, "libvirt-sock"), filepath.Join(dir, "virtqemud-sock")
	run := func() (string, error) {
		c := exec.Command("/bin/sh", "-c", helperCommand([]string{monolithic, modular}))
		// Only the stub dir: the script needs nothing but shell builtins and
		// nc, and a system PATH would find a real virt-ssh-helper on hosts
		// with libvirt installed, bypassing the fallback under test.
		c.Env = []string{"PATH=" + dir}
		out, err := c.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	if out, err := run(); err == nil || !strings.Contains(out, "no libvirt socket found") {
		t.Errorf("no sockets: out=%q err=%v, want an error", out, err)
	}
	l, err := net.Listen("unix", modular) // modular-only host, e.g. Fedora 35+
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if out, err := run(); err != nil || out != "nc -U "+modular {
		t.Errorf("modular only: out=%q err=%v", out, err)
	}
	l2, err := net.Listen("unix", monolithic)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l2.Close() }()
	if out, err := run(); err != nil || out != "nc -U "+monolithic {
		t.Errorf("both: out=%q err=%v, want the configured order", out, err)
	}
}
