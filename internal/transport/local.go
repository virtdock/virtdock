package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"strings"

	"github.com/creack/pty"
)

// localTransport is used when virtdock runs on the libvirt host itself.
type localTransport struct{ spec Spec }

func NewLocal(spec Spec) Transport { return &localTransport{spec: spec} }

func (t *localTransport) Kind() string { return "local" }
func (t *localTransport) Endpoint() Endpoint {
	h, _ := os.Hostname()
	return Endpoint{Kind: "local", Host: h}
}

func (t *localTransport) DialLibvirt(ctx context.Context) (net.Conn, error) {
	sockets := []string{DefaultSocket, ModularQEMUSocket}
	if t.spec.Socket != "" {
		sockets = []string{t.spec.Socket}
	}
	var d net.Dialer
	var errs []error
	for _, s := range sockets {
		c, err := d.DialContext(ctx, "unix", s)
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func (t *localTransport) Exec(ctx context.Context, cmd string) ([]byte, error) {
	c := exec.CommandContext(ctx, "/bin/sh", "-c", cmd) // #nosec G204 -- the local node runs host commands by design, like ssh does remotely
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (t *localTransport) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, addr)
}

func (t *localTransport) Shell(ctx context.Context, cmd string, cols, rows int) (Shell, error) {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	c := exec.Command(sh, "-l") // #nosec G204 G702 -- the user's own login shell from $SHELL
	if cmd != "" {
		c = exec.Command("/bin/sh", "-c", cmd) // #nosec G204 -- terminal commands are chosen by virtdock, not the browser
	}
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	if home, err := os.UserHomeDir(); err == nil {
		c.Dir = home
	}
	f, err := pty.StartWithSize(c, winsize(cols, rows))
	if err != nil {
		return nil, err
	}
	return &ptyShell{f: f, cmd: c}, nil
}

func (t *localTransport) Close() error { return nil }

type ptyShell struct {
	f   *os.File
	cmd *exec.Cmd
}

func (p *ptyShell) Read(b []byte) (int, error)  { return p.f.Read(b) }
func (p *ptyShell) Write(b []byte) (int, error) { return p.f.Write(b) }
func (p *ptyShell) Resize(cols, rows int) error {
	return pty.Setsize(p.f, winsize(cols, rows))
}

// winsize converts a terminal size from the browser, clamped to what a PTY
// can hold.
func winsize(cols, rows int) *pty.Winsize {
	return &pty.Winsize{Cols: clampU16(cols), Rows: clampU16(rows)}
}

func clampU16(v int) uint16 {
	return uint16(min(max(v, 1), math.MaxUint16)) // #nosec G115 -- clamped to the uint16 range
}
func (p *ptyShell) Close() error {
	p.f.Close()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
	return nil
}

// tcpTransport connects to libvirtd's (unauthenticated / SASL-less) TCP port.
// Only libvirt access is available; no exec, logs or terminal.
type tcpTransport struct{ spec Spec }

func NewTCP(spec Spec) Transport { return &tcpTransport{spec: spec} }

func (t *tcpTransport) Kind() string { return "tcp" }
func (t *tcpTransport) Endpoint() Endpoint {
	return Endpoint{Kind: "tcp", Host: t.spec.Host, Port: t.spec.Port}
}
func (t *tcpTransport) DialLibvirt(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", net.JoinHostPort(t.spec.Host, t.spec.Port))
}
func (t *tcpTransport) Exec(context.Context, string) ([]byte, error) { return nil, ErrUnsupported }
func (t *tcpTransport) Shell(context.Context, string, int, int) (Shell, error) {
	return nil, ErrUnsupported
}
func (t *tcpTransport) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	// Only works when the VM's display listens on a reachable address.
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		host = t.spec.Host
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(host, port))
}
func (t *tcpTransport) Close() error { return nil }
