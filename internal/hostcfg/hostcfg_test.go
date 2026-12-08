package hostcfg

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/virtdock/virtdock/internal/transport"
)

// fakeHost runs the generated shell scripts with /bin/sh against stub
// id, sudo and firewall-cmd binaries, so the privilege logic is tested
// as the node would run it.
type fakeHost struct {
	transport.Transport
	dir string
	env []string
}

func (h *fakeHost) Exec(ctx context.Context, cmd string) ([]byte, error) {
	c := exec.CommandContext(ctx, "/bin/sh", "-c", cmd)
	c.Env = append([]string{"PATH=" + h.dir + ":/usr/bin:/bin", "FAKE_LOG=" + filepath.Join(h.dir, "log")}, h.env...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (h *fakeHost) log() string {
	b, _ := os.ReadFile(filepath.Join(h.dir, "log"))
	return string(b)
}

const stubID = `#!/bin/sh
case "$1" in -u) echo "${FAKE_UID:-1000}" ;; -un) echo "${FAKE_USER:-ops}" ;; esac
`

// sudo only allows the commands listed in FAKE_SUDO, like a sudoers rule.
const stubSudo = `#!/bin/sh
[ "$1" = -n ] && shift
for c in $FAKE_SUDO; do
  if [ "$c" = "$1" ]; then FAKE_ROOT=1 exec "$@"; fi
done
echo "sudo: a password is required" >&2; exit 1
`

// firewall-cmd answers like firewalld under polkit: an SSH session that is
// not root gets "Authorization failed" for everything but --version.
const stubFirewallCmd = `#!/bin/sh
echo "$FAKE_ROOT $*" >> "$FAKE_LOG"
[ "$1" = --version ] && { echo 2.1.0; exit 0; }
if [ "${FAKE_UID:-1000}" != 0 ] && [ "$FAKE_ROOT" != 1 ]; then echo "Authorization failed." >&2; echo "Authorization failed."; exit 252; fi
case "$*" in
  --state) echo running ;;
  --get-default-zone) echo public ;;
  --get-services) echo "http https ssh" ;;
  --get-active-zones) printf 'public\n  interfaces: eth0\n' ;;
  "--zone=public --list-all") printf 'public (default, active)\n  target: default\n  interfaces: eth0\n  services: ssh\n  ports: 8080/tcp\n  masquerade: no\n  forward: yes\n' ;;
esac
`

func newFakeHost(t *testing.T, env ...string) *fakeHost {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"id": stubID, "sudo": stubSudo, "firewall-cmd": stubFirewallCmd} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil { // #nosec G306 -- test stub must be executable
			t.Fatal(err)
		}
	}
	return &fakeHost{dir: dir, env: env}
}

func TestGetFirewall(t *testing.T) {
	tests := []struct {
		name     string
		env      []string
		running  bool
		writable bool
		message  string
	}{
		{name: "root", env: []string{"FAKE_UID=0"}, running: true, writable: true},
		{name: "sudo limited to firewall-cmd", env: []string{"FAKE_SUDO=firewall-cmd"}, running: true, writable: true},
		{name: "sudo for other commands only", env: []string{"FAKE_SUDO=systemctl"}, message: "ops ALL=(root) NOPASSWD: "},
		{name: "no sudo", message: `firewalld refused the SSH user "ops"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t, tc.env...)
			fw, err := GetFirewall(context.Background(), h)
			if err != nil {
				t.Fatal(err)
			}
			if fw.Running != tc.running || fw.Writable != tc.writable {
				t.Errorf("running=%v writable=%v, want %v %v (message %q)", fw.Running, fw.Writable, tc.running, tc.writable, fw.Message)
			}
			if tc.message != "" && !strings.Contains(fw.Message, tc.message) {
				t.Errorf("message = %q, want it to contain %q", fw.Message, tc.message)
			}
			if tc.running {
				if len(fw.Zones) != 1 || fw.Zones[0].Name != "public" || !fw.Zones[0].Default || fw.Zones[0].Ports[0] != "8080/tcp" {
					t.Errorf("zones = %+v", fw.Zones)
				}
			}
		})
	}
}

func TestGetFirewallSuggestsRealPath(t *testing.T) {
	h := newFakeHost(t)
	fw, err := GetFirewall(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if want := "NOPASSWD: " + filepath.Join(h.dir, "firewall-cmd"); !strings.Contains(fw.Message, want) {
		t.Errorf("message = %q, want it to contain %q", fw.Message, want)
	}
}

func TestChangeFirewall(t *testing.T) {
	c := FirewallChange{Zone: "public", Op: "add", Kind: "port", Value: "8443/tcp"}

	h := newFakeHost(t, "FAKE_SUDO=firewall-cmd")
	if err := ChangeFirewall(context.Background(), h, c); err != nil {
		t.Fatal(err)
	}
	if got, want := h.log(), "1 --zone=public --add-port=8443/tcp\n1 --permanent --zone=public --add-port=8443/tcp\n"; !strings.HasSuffix(got, want) {
		t.Errorf("firewall-cmd calls:\n%s\nwant suffix:\n%s", got, want)
	}

	h = newFakeHost(t)
	err := ChangeFirewall(context.Background(), h, c)
	if err == nil || !strings.Contains(err.Error(), "ops ALL=(root) NOPASSWD: ") {
		t.Errorf("err = %v, want a sudoers hint", err)
	}
}

func TestChangeFirewallRejectsBadInput(t *testing.T) {
	for _, c := range []FirewallChange{
		{Zone: "public; reboot", Op: "add", Kind: "port", Value: "80/tcp"},
		{Zone: "public", Op: "add", Kind: "port", Value: "80/tcp && reboot"},
		{Zone: "public", Op: "add", Kind: "service", Value: "$(reboot)"},
		{Zone: "public", Op: "drop", Kind: "port", Value: "80/tcp"},
	} {
		if err := ChangeFirewall(context.Background(), nil, c); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
}
