package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"
)

// mockTransport pretends to be a host. Used with mock:// node URIs.
type mockTransport struct {
	spec  Spec
	start time.Time
	mu    sync.Mutex
	rx    uint64
	tx    uint64
	fw    map[string][]string // "services"/"ports" of the public zone
}

func NewMock(spec Spec) Transport {
	return &mockTransport{spec: spec, start: time.Now().Add(-73 * time.Hour)}
}

func (t *mockTransport) Kind() string       { return "mock" }
func (t *mockTransport) Endpoint() Endpoint { return Endpoint{Kind: "mock", Host: t.spec.Host} }
func (t *mockTransport) Close() error       { return nil }
func (t *mockTransport) DialLibvirt(context.Context) (net.Conn, error) {
	return nil, ErrUnsupported
}

var mockLogLines = []struct {
	prio int
	id   string
	msg  string
}{
	{6, "systemd", "Started Session 42 of User admin."},
	{6, "virtqemud", "Domain id=3 name='web-01' started"},
	{4, "kernel", "kvm: vcpu 2: requested 3200 ns lapic timer period limited to 200000 ns"},
	{6, "sshd", "Accepted publickey for admin from 10.0.0.12 port 51122"},
	{3, "virtqemud", "internal error: QEMU unexpectedly closed the monitor"},
	{5, "NetworkManager", "device (vnet3): carrier: link connected"},
	{4, "smartd", "Device: /dev/sda, SMART Usage Attribute: 194 Temperature_Celsius changed from 61 to 63"},
	{6, "CROND", "(root) CMD (run-parts /etc/cron.hourly)"},
}

func (t *mockTransport) Exec(ctx context.Context, cmd string) ([]byte, error) {
	switch {
	case strings.Contains(cmd, "journalctl"):
		var b bytes.Buffer
		now := time.Now()
		for i := 0; i < 40; i++ {
			l := mockLogLines[(i*7+len(t.spec.Host))%len(mockLogLines)]
			ts := now.Add(-time.Duration(i*97) * time.Second)
			_ = json.NewEncoder(&b).Encode(map[string]string{
				"__REALTIME_TIMESTAMP": fmt.Sprint(ts.UnixMicro()),
				"PRIORITY":             fmt.Sprint(l.prio),
				"SYSLOG_IDENTIFIER":    l.id,
				"MESSAGE":              l.msg,
				"_HOSTNAME":            t.spec.Host,
			})
		}
		return b.Bytes(), nil
	case strings.Contains(cmd, "/proc/loadavg"):
		t.mu.Lock()
		t.rx += uint64(rand.IntN(4 << 20)) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
		t.tx += uint64(rand.IntN(1 << 20)) // #nosec G404 G115 -- mock driver: simulated data, not security relevant
		rx, tx := t.rx, t.tx
		t.mu.Unlock()
		l := 0.5 + rand.Float64()*2 // #nosec G404 G115 -- mock driver: simulated data, not security relevant
		return fmt.Appendf(nil, "%.2f %.2f %.2f 2/512 1234\n%.2f 1000.00\nInter-|   Receive |  Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes\n    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0\n  eth0: %d 100 0 0 0 0 0 0 %d 100 0 0 0 0 0 0\n",
			l, l*0.9, l*0.8, time.Since(t.start).Seconds(), rx, tx), nil
	case strings.Contains(cmd, "ip -j -d addr"):
		return []byte(`[{"ifname":"lo","flags":["LOOPBACK","UP"],"mtu":65536,"operstate":"UNKNOWN","link_type":"loopback","address":"00:00:00:00:00:00","addr_info":[{"family":"inet","local":"127.0.0.1","prefixlen":8,"scope":"host"}]},
{"ifname":"enp3s0","flags":["UP"],"mtu":1500,"operstate":"UP","link_type":"ether","address":"a8:a1:59:10:22:4e","master":"br0","addr_info":[]},
{"ifname":"br0","flags":["UP"],"mtu":1500,"operstate":"UP","link_type":"ether","address":"a8:a1:59:10:22:4e","linkinfo":{"info_kind":"bridge"},"addr_info":[{"family":"inet","local":"10.0.0.` + fmt.Sprint(10+len(t.spec.Host)) + `","prefixlen":24,"scope":"global"},{"family":"inet6","local":"fe80::aaa1:59ff:fe10:224e","prefixlen":64,"scope":"link"}]},
{"ifname":"virbr0","flags":["UP"],"mtu":1500,"operstate":"UP","link_type":"ether","address":"52:54:00:8e:11:02","linkinfo":{"info_kind":"bridge"},"addr_info":[{"family":"inet","local":"192.168.122.1","prefixlen":24,"scope":"global"}]},
{"ifname":"vnet0","flags":["UP"],"mtu":1500,"operstate":"UNKNOWN","link_type":"ether","address":"fe:54:00:12:34:56","master":"virbr0","linkinfo":{"info_kind":"tun"},"addr_info":[]}]`), nil
	case strings.Contains(cmd, "firewall-cmd"):
		return t.firewall(cmd)
	case strings.Contains(cmd, "systemctl"):
		return nil, fmt.Errorf("mock node: power actions are simulated only")
	}
	return nil, ErrUnsupported
}

func (t *mockTransport) Dial(context.Context, string, string) (net.Conn, error) {
	return nil, fmt.Errorf("graphical consoles are not available on mock nodes")
}

// Shell returns a tiny fake shell that echoes input.
func (t *mockTransport) Shell(ctx context.Context, cmd string, cols, rows int) (Shell, error) {
	pr, pw := io.Pipe()
	s := &mockShell{out: pr, w: pw, host: t.spec.Host}
	if strings.Contains(cmd, "console") {
		s.host = "vm"
		go s.write("Connected to domain (mock serial console)\r\nEscape character is ^]\r\n\r\nmock login: ")
		return s, nil
	}
	go s.write(fmt.Sprintf("Welcome to %s (mock node)\r\nThis is a simulated shell; commands are not executed.\r\n\r\n%s", t.spec.Host, s.prompt()))
	return s, nil
}

type mockShell struct {
	out  *io.PipeReader
	w    *io.PipeWriter
	host string
	line []byte
	mu   sync.Mutex
}

func (s *mockShell) prompt() string             { return "admin@" + s.host + ":~$ " }
func (s *mockShell) write(str string)           { _, _ = s.w.Write([]byte(str)) }
func (s *mockShell) Read(p []byte) (int, error) { return s.out.Read(p) }
func (s *mockShell) Resize(int, int) error      { return nil }
func (s *mockShell) Close() error               { s.w.Close(); return s.out.Close() }
func (s *mockShell) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range p {
		switch c {
		case '\r', '\n':
			cmd := strings.TrimSpace(string(s.line))
			s.line = s.line[:0]
			resp := "\r\n"
			switch cmd {
			case "":
			case "hostname":
				resp += s.host + "\r\n"
			case "uptime":
				resp += " 10:42:01 up 3 days,  1:02,  1 user,  load average: 0.52, 0.48, 0.40\r\n"
			default:
				resp += "mock: " + cmd + ": simulated\r\n"
			}
			s.write(resp + s.prompt())
		case 127, 8:
			if len(s.line) > 0 {
				s.line = s.line[:len(s.line)-1]
				s.write("\b \b")
			}
		default:
			s.line = append(s.line, c)
			s.write(string(c))
		}
	}
	return len(p), nil
}

func (t *mockTransport) firewall(cmd string) ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fw == nil {
		t.fw = map[string][]string{"services": {"cockpit", "dhcpv6-client", "ssh"}, "ports": {"8080/tcp"}}
	}
	if i := strings.Index(cmd, "--zone=public --"); i >= 0 && !strings.Contains(cmd, "--list-all") {
		rest := cmd[i+len("--zone=public --"):]
		op, rest, _ := strings.Cut(rest, "-")
		kind, val, _ := strings.Cut(rest, "=")
		val, _, _ = strings.Cut(val, ";")
		val = strings.Fields(val)[0]
		key := kind + "s"
		list := t.fw[key]
		if op == "add" {
			for _, v := range list {
				if v == val {
					return nil, fmt.Errorf("ALREADY_ENABLED: %s", val)
				}
			}
			t.fw[key] = append(list, val)
		} else {
			out := list[:0:0]
			for _, v := range list {
				if v != val {
					out = append(out, v)
				}
			}
			t.fw[key] = out
		}
		return nil, nil
	}
	return []byte("@WRITABLE\n@STATE running\n@DEFAULT public\n@SERVICES cockpit dhcp dhcpv6-client dns http https libvirt libvirt-tls nfs samba ssh vnc-server\n" +
		"@ZONE libvirt\nlibvirt (active)\n  target: ACCEPT\n  interfaces: virbr0\n  sources: \n  services: dhcp dhcpv6 dns ssh tftp\n  ports: \n  masquerade: no\n  forward: no\n  rich rules: \n\trule priority=\"32767\" reject\n" +
		"@ZONE public\npublic (default, active)\n  target: default\n  interfaces: br0\n  sources: \n  services: " + strings.Join(t.fw["services"], " ") + "\n  ports: " + strings.Join(t.fw["ports"], " ") + "\n  masquerade: no\n  forward: yes\n  rich rules: \n"), nil
}
