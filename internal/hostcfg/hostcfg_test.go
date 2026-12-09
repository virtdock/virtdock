package hostcfg

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
  # firewalld 2.x marks the default zone: "public (default)".
  --get-active-zones) printf 'public (default)\n  interfaces: eth0\n' ;;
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

// fwOutput builds fwScript output: the prelude markers followed by each
// zone's --list-all text as the given firewalld version prints it.
func fwOutput(def string, zones ...string) []byte {
	s := "@USER ops\n@PATH /usr/bin/firewall-cmd\n@WRITABLE\n@STATE running\n@DEFAULT " + def + "\n@SERVICES dhcp dns http https ssh ssh\n"
	return []byte(s + strings.Join(zones, ""))
}

func TestParseFirewallVersions(t *testing.T) {
	tests := []struct {
		name string
		out  []byte
		want []Zone
	}{
		{
			// Captured from Fedora 45, firewalld 2.5.2. --get-active-zones
			// printed "FedoraWorkstation (default)", which used to yield the
			// zone twice plus a bogus "(default)" zone.
			name: "firewalld 2.x",
			out: fwOutput("FedoraWorkstation",
				"@ZONE FedoraWorkstation\nFedoraWorkstation (default, active)\n  target: default\n  ingress-priority: 0\n  egress-priority: 0\n  icmp-block-inversion: no\n  interfaces: br0 enp3s0\n  sources: \n  services: dhcpv6-client samba-client ssh\n  ports: 1025-65535/udp 1025-65535/tcp\n  protocols: \n  forward: yes\n  masquerade: no\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n",
				"@ZONE libvirt\nlibvirt (active)\n  target: ACCEPT\n  ingress-priority: 0\n  egress-priority: 0\n  icmp-block-inversion: no\n  interfaces: virbr0\n  sources: \n  services: dhcp dhcpv6 dns ssh tftp\n  ports: \n  protocols: icmp ipv6-icmp\n  forward: no\n  masquerade: no\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n\trule priority=\"32767\" reject\n"),
			want: []Zone{
				{Name: "FedoraWorkstation", Active: true, Default: true, Target: "default", Interfaces: []string{"br0", "enp3s0"}, Sources: []string{}, Services: []string{"dhcpv6-client", "samba-client", "ssh"}, Ports: []string{"1025-65535/udp", "1025-65535/tcp"}, Forward: true, RichRules: []string{}},
				{Name: "libvirt", Active: true, Target: "ACCEPT", Interfaces: []string{"virbr0"}, Sources: []string{}, Services: []string{"dhcp", "dhcpv6", "dns", "ssh", "tftp"}, Ports: []string{}, RichRules: []string{`rule priority="32767" reject`}},
			},
		},
		{
			name: "firewalld 1.x (EL9, Debian 12)",
			out: fwOutput("public",
				"@ZONE public\npublic (active)\n  target: default\n  icmp-block-inversion: no\n  interfaces: eth0\n  sources: \n  services: cockpit dhcpv6-client ssh\n  ports: \n  protocols: \n  forward: yes\n  masquerade: yes\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n"),
			want: []Zone{
				{Name: "public", Active: true, Default: true, Target: "default", Interfaces: []string{"eth0"}, Sources: []string{}, Services: []string{"cockpit", "dhcpv6-client", "ssh"}, Ports: []string{}, Masquerade: true, Forward: true, RichRules: []string{}},
			},
		},
		{
			// 0.6 to 0.9 (EL7, EL8) print no "forward:" line; an inactive
			// default zone has no "(active)" suffix; rich rules may use IPv6.
			name: "firewalld 0.x (EL7, EL8)",
			out: fwOutput("public",
				"@ZONE internal\ninternal (active)\n  target: default\n  icmp-block-inversion: no\n  interfaces: \n  sources: 10.0.0.0/8\n  services: ssh mdns\n  ports: 9090/tcp\n  protocols: \n  masquerade: no\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n\trule family=\"ipv6\" source address=\"fd00::/8\" accept\n\trule family=\"ipv4\" source address=\"192.168.0.0/24\" service name=\"http\" accept\n",
				"@ZONE public\npublic\n  target: default\n  icmp-block-inversion: no\n  interfaces: \n  sources: \n  services: ssh dhcpv6-client\n  ports: \n  protocols: \n  masquerade: no\n  forward-ports: \n  source-ports: \n  icmp-blocks: \n  rich rules: \n"),
			want: []Zone{
				{Name: "internal", Active: true, Target: "default", Interfaces: []string{}, Sources: []string{"10.0.0.0/8"}, Services: []string{"ssh", "mdns"}, Ports: []string{"9090/tcp"}, RichRules: []string{`rule family="ipv6" source address="fd00::/8" accept`, `rule family="ipv4" source address="192.168.0.0/24" service name="http" accept`}},
				{Name: "public", Default: true, Target: "default", Interfaces: []string{}, Sources: []string{}, Services: []string{"ssh", "dhcpv6-client"}, Ports: []string{}, RichRules: []string{}},
			},
		},
		{
			// Whatever the script emits, zones and list values must be unique
			// and never "(default)": the UI keys on them.
			name: "duplicates and stray words",
			out: fwOutput("public",
				"@ZONE public\npublic (default, active)\n  services: ssh ssh\n",
				"@ZONE (default)\nError: INVALID_ZONE: (default)\n",
				"@ZONE public\npublic (default, active)\n  services: http\n"),
			want: []Zone{
				{Name: "public", Active: true, Default: true, Interfaces: []string{}, Sources: []string{}, Services: []string{"ssh"}, Ports: []string{}, RichRules: []string{}},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fw := parseFirewall(tc.out)
			if !fw.Running || !fw.Writable || fw.Message != "" {
				t.Fatalf("running=%v writable=%v message=%q", fw.Running, fw.Writable, fw.Message)
			}
			if want := []string{"dhcp", "dns", "http", "https", "ssh"}; !reflect.DeepEqual(fw.Services, want) {
				t.Errorf("services = %v, want %v", fw.Services, want)
			}
			if !reflect.DeepEqual(fw.Zones, tc.want) {
				t.Errorf("zones =\n%+v\nwant\n%+v", fw.Zones, tc.want)
			}
		})
	}
}
