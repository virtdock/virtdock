package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kevinburke/ssh_config"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/store"
)

// SSHOptions are the global SSH settings plus node specific overrides.
type SSHOptions struct {
	config.SSHConfig
	DataDir      string
	IdentityFile string // node specific key
	// HostKeys is where host keys virtdock trusts itself go, shared by
	// every instance; nil: only known_hosts in DataDir.
	HostKeys *HostKeys
}

type sshTransport struct {
	spec Spec
	opts SSHOptions
	ep   Endpoint

	mu     sync.Mutex
	client *ssh.Client
	jumps  []*ssh.Client

	// useHelper is set once the host has refused unix socket forwarding
	// (sshd AllowStreamLocalForwarding=no, or SELinux on Fedora/RHEL, which
	// denies sshd access to the libvirt sockets). Later dials skip straight
	// to the helper instead of retrying, which would log an AVC denial on
	// the node every time.
	useHelper atomic.Bool
}

// hop is a fully resolved ssh destination.
type hop struct {
	alias, host, port, user string
	identityFiles           []string
}

func NewSSH(spec Spec, opts SSHOptions) Transport {
	t := &sshTransport{spec: spec, opts: opts}
	h := t.resolve(spec.Host, spec.User, spec.Port)
	t.ep = Endpoint{Kind: "ssh", Host: h.host, Port: h.port, User: h.user}
	return t
}

func (t *sshTransport) Kind() string       { return "ssh" }
func (t *sshTransport) Endpoint() Endpoint { return t.ep }

// resolve applies ~/.ssh/config to an alias.
func (t *sshTransport) resolve(alias, usr, port string) hop {
	h := hop{alias: alias, host: alias, port: port, user: usr}
	if *t.opts.UseSSHConfig {
		if v := ssh_config.Get(alias, "HostName"); v != "" {
			h.host = strings.ReplaceAll(v, "%h", alias)
		}
		if h.user == "" {
			h.user = ssh_config.Get(alias, "User")
		}
		if h.port == "" {
			h.port = ssh_config.Get(alias, "Port")
		}
		for _, f := range ssh_config.GetAll(alias, "IdentityFile") {
			h.identityFiles = append(h.identityFiles, config.ExpandHome(f))
		}
	}
	if h.port == "" {
		h.port = "22"
	}
	if h.user == "" {
		if u, err := user.Current(); err == nil {
			h.user = u.Username
		}
	}
	return h
}

func parseHop(s string) (alias, usr, port string) {
	if i := strings.LastIndex(s, "@"); i >= 0 {
		usr, s = s[:i], s[i+1:]
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, usr, p
	}
	return s, usr, ""
}

// conn returns a connected ssh client, (re)connecting when needed.
func (t *sshTransport) conn(ctx context.Context) (*ssh.Client, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil {
		return t.client, nil
	}

	var via *ssh.Client
	var jumps []*ssh.Client
	if *t.opts.UseSSHConfig {
		if pj := ssh_config.Get(t.spec.Host, "ProxyJump"); pj != "" && pj != "none" {
			for _, j := range strings.Split(pj, ",") {
				a, u, p := parseHop(strings.TrimSpace(j))
				c, err := t.connect(ctx, t.resolve(a, u, p), via)
				if err != nil {
					closeAll(jumps)
					return nil, fmt.Errorf("proxy jump %s: %w", j, err)
				}
				jumps = append(jumps, c)
				via = c
			}
		}
	}
	h := t.resolve(t.spec.Host, t.spec.User, t.spec.Port)
	c, err := t.connect(ctx, h, via)
	if err != nil {
		closeAll(jumps)
		return nil, err
	}
	t.client, t.jumps = c, jumps
	go func() {
		_ = c.Wait()
		t.mu.Lock()
		if t.client == c {
			t.client = nil
			closeAll(t.jumps)
			t.jumps = nil
		}
		t.mu.Unlock()
	}()
	return c, nil
}

func closeAll(cs []*ssh.Client) {
	for i := len(cs) - 1; i >= 0; i-- {
		cs[i].Close()
	}
}

func (t *sshTransport) connect(ctx context.Context, h hop, via *ssh.Client) (*ssh.Client, error) {
	addr := net.JoinHostPort(h.host, h.port)
	hkcb, algos, err := t.hostKeyCallback(addr)
	if err != nil {
		return nil, err
	}
	auth, cleanup := t.authMethods(h)
	defer cleanup()
	cfg := &ssh.ClientConfig{
		User:              h.user,
		Auth:              auth,
		HostKeyCallback:   hkcb,
		HostKeyAlgorithms: algos,
		Timeout:           15 * time.Second,
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var nc net.Conn
	if via != nil {
		nc, err = via.DialContext(dctx, "tcp", addr)
	} else {
		var d net.Dialer
		nc, err = d.DialContext(dctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	// Bound the handshake by the context as well.
	if dl, ok := dctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	sc, chans, reqs, err := ssh.NewClientConn(nc, addr, cfg)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("ssh %s@%s: %w", h.user, addr, err)
	}
	_ = nc.SetDeadline(time.Time{})
	c := ssh.NewClient(sc, chans, reqs)
	go keepalive(c)
	return c, nil
}

func keepalive(c *ssh.Client) {
	tk := time.NewTicker(30 * time.Second)
	defer tk.Stop()
	for range tk.C {
		if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err != nil {
			c.Close()
			return
		}
	}
}

func (t *sshTransport) authMethods(h hop) ([]ssh.AuthMethod, func()) {
	var signers []ssh.Signer
	files := append([]string{}, h.identityFiles...)
	if t.opts.IdentityFile != "" {
		files = append([]string{config.ExpandHome(t.opts.IdentityFile)}, files...)
	}
	files = append(files, t.opts.IdentityFiles...)
	if t.opts.DataDir != "" {
		files = append(files, OwnKeyFile(t.opts.DataDir))
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, n := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			files = append(files, filepath.Join(home, ".ssh", n))
		}
	}
	seen := map[string]bool{}
	for _, f := range files {
		f = config.ExpandHome(f)
		if seen[f] {
			continue
		}
		seen[f] = true
		b, err := os.ReadFile(f) // #nosec G304 -- identity files from the operator's config
		if err != nil {
			continue
		}
		s, err := ssh.ParsePrivateKey(b)
		if err != nil {
			var pm *ssh.PassphraseMissingError
			if !errors.As(err, &pm) {
				slog.Debug("skip identity file", "file", f, "err", err)
			}
			continue // passphrase protected keys must come via the agent
		}
		signers = append(signers, s)
	}

	cleanup := func() {}
	if *t.opts.UseAgent {
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			// #nosec G704 -- the ssh-agent socket from SSH_AUTH_SOCK
			if ac, err := net.Dial("unix", sock); err == nil {
				cleanup = func() { ac.Close() }
				if as, err := agent.NewClient(ac).Signers(); err == nil {
					signers = append(signers, as...)
				}
			}
		}
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, cleanup
}

func (t *sshTransport) tofuFile() string {
	return filepath.Join(t.opts.DataDir, "known_hosts")
}

// hostKeyCallback verifies host keys against known_hosts files. It also
// returns the host key algorithms of already known keys, so the server is
// asked for a key type we can actually verify.
func (t *sshTransport) hostKeyCallback(addr string) (ssh.HostKeyCallback, []string, error) {
	if t.opts.InsecureIgnoreHostKey {
		return ssh.InsecureIgnoreHostKey(), nil, nil // #nosec G106 -- explicit per-node opt-in (insecureIgnoreHostKey), off by default
	}
	files := slices.Clone(t.opts.KnownHostsFiles)
	if len(files) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			files = append(files, filepath.Join(home, ".ssh", "known_hosts"))
		}
	}
	// virtdock's own file: keys trusted on first use and those of nodes
	// that set themselves up. Read also when knownHostsFiles are set (they
	// are often a read-only Secret).
	if t.opts.DataDir != "" {
		files = append(files, t.tofuFile())
	}
	var existing []string
	for _, f := range files {
		f = config.ExpandHome(f)
		if _, err := os.Stat(f); err == nil {
			existing = append(existing, f)
		}
	}
	var cb ssh.HostKeyCallback
	if len(existing) > 0 {
		var err error
		cb, err = knownhosts.New(existing...)
		if err != nil {
			return nil, nil, err
		}
	} else {
		cb = func(string, net.Addr, ssh.PublicKey) error { return &knownhosts.KeyError{} }
	}

	// Probe with a dummy key to learn which key types we know for this host.
	var algos []string
	if err := cb(addr, &net.TCPAddr{}, dummyKey{}); err != nil {
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) {
			for _, k := range ke.Want {
				switch k.Key.Type() {
				case ssh.KeyAlgoRSA:
					algos = append(algos, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
				default:
					algos = append(algos, k.Key.Type())
				}
			}
		}
	}

	wrapped := func(host string, remote net.Addr, key ssh.PublicKey) error {
		err := cb(host, remote, key)
		var ke *knownhosts.KeyError
		if err == nil || !errors.As(err, &ke) {
			return err
		}
		if len(ke.Want) > 0 {
			return fmt.Errorf("host key for %s CHANGED (possible MITM): %w", host, err)
		}
		if !t.opts.AcceptNewHostKeys {
			return fmt.Errorf("unknown host key for %s (%s %s); connect once with `ssh` to add it to known_hosts, or set ssh.acceptNewHostKeys",
				host, key.Type(), ssh.FingerprintSHA256(key))
		}
		slog.Warn("trusting new host key", "host", host, "fingerprint", ssh.FingerprintSHA256(key))
		line := knownhosts.Line([]string{knownhosts.Normalize(host)}, key)
		if t.opts.HostKeys != nil {
			ctx, cancel := store.Ctx()
			defer cancel()
			_, err := t.opts.HostKeys.Add(ctx, []string{line})
			return err
		}
		return appendLines(t.tofuFile(), []string{line})
	}
	return wrapped, algos, nil
}

type dummyKey struct{}

func (dummyKey) Type() string                        { return "virtdock-probe" }
func (dummyKey) Marshal() []byte                     { return []byte("virtdock-probe") }
func (dummyKey) Verify([]byte, *ssh.Signature) error { return errors.New("probe") }

func (t *sshTransport) DialLibvirt(ctx context.Context) (net.Conn, error) {
	c, err := t.conn(ctx)
	if err != nil {
		return nil, err
	}
	sockets := []string{DefaultSocket, ModularQEMUSocket}
	if t.spec.Socket != "" {
		sockets = []string{t.spec.Socket}
	}
	var errs []error
	if !t.useHelper.Load() {
		for _, s := range sockets {
			nc, err := c.DialContext(ctx, "unix", s)
			if err == nil {
				return nc, nil
			}
			errs = append(errs, fmt.Errorf("%s: %w", s, err))
		}
	}
	// Tunnel through a helper process, as libvirt's own qemu+ssh transport
	// does. virt-ssh-helper picks the right daemon (monolithic or modular);
	// nc is the fallback for hosts with libvirt older than 9.x.
	nc, err := newSessionConn(c, helperCommand(sockets))
	if err != nil {
		// Probe the sockets again next time in case the host changed.
		t.useHelper.Store(false)
		errs = append(errs, fmt.Errorf("helper: %w", err))
		return nil, fmt.Errorf("cannot reach libvirt socket: %w", errors.Join(errs...))
	}
	if t.useHelper.CompareAndSwap(false, true) {
		slog.Info("libvirt socket forwarding not permitted by the host (sshd or SELinux policy), connecting through virt-ssh-helper instead", "host", t.ep.Host, "detail", errors.Join(errs...))
	}
	return nc, nil
}

// helperCommand runs virt-ssh-helper when installed, and otherwise
// connects nc to the first libvirt socket that exists on the host.
func helperCommand(sockets []string) string {
	var b strings.Builder
	b.WriteString("if command -v virt-ssh-helper >/dev/null 2>&1; then exec virt-ssh-helper qemu:///system; fi\n")
	for _, s := range sockets {
		fmt.Fprintf(&b, "[ -S %[1]s ] && exec nc -U %[1]s\n", shellQuote(s))
	}
	b.WriteString("echo 'no libvirt socket found' >&2; exit 1")
	return b.String()
}

func (t *sshTransport) Exec(ctx context.Context, cmd string) ([]byte, error) {
	c, err := t.conn(ctx)
	if err != nil {
		return nil, err
	}
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	var stdout, stderr bytes.Buffer
	s.Stdout, s.Stderr = &stdout, &stderr
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		return nil, ctx.Err()
	case err := <-done:
		if err != nil {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
}

func (t *sshTransport) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := t.conn(ctx)
	if err != nil {
		return nil, err
	}
	return c.DialContext(ctx, network, addr)
}

func (t *sshTransport) Shell(ctx context.Context, cmd string, cols, rows int) (Shell, error) {
	c, err := t.conn(ctx)
	if err != nil {
		return nil, err
	}
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
	if err := s.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		s.Close()
		return nil, err
	}
	stdin, err := s.StdinPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	stdout, err := s.StdoutPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	if cmd == "" {
		err = s.Shell()
	} else {
		err = s.Start(cmd)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return &sshShell{s: s, in: stdin, out: stdout}, nil
}

func (t *sshTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil {
		t.client.Close()
		t.client = nil
	}
	closeAll(t.jumps)
	t.jumps = nil
	return nil
}

type sshShell struct {
	s   *ssh.Session
	in  io.WriteCloser
	out io.Reader
}

func (s *sshShell) Read(p []byte) (int, error)  { return s.out.Read(p) }
func (s *sshShell) Write(p []byte) (int, error) { return s.in.Write(p) }
func (s *sshShell) Close() error                { return s.s.Close() }
func (s *sshShell) Resize(cols, rows int) error { return s.s.WindowChange(rows, cols) }

// sessionConn adapts an ssh session's stdin/stdout to net.Conn.
type sessionConn struct {
	s   *ssh.Session
	in  io.WriteCloser
	out io.Reader
}

func newSessionConn(c *ssh.Client, cmd string) (net.Conn, error) {
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	in, err := s.StdinPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	out, err := s.StdoutPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	if err := s.Start(cmd); err != nil {
		s.Close()
		return nil, err
	}
	return &sessionConn{s: s, in: in, out: out}, nil
}

func (c *sessionConn) Read(p []byte) (int, error)       { return c.out.Read(p) }
func (c *sessionConn) Write(p []byte) (int, error)      { return c.in.Write(p) }
func (c *sessionConn) Close() error                     { c.in.Close(); return c.s.Close() }
func (c *sessionConn) LocalAddr() net.Addr              { return pipeAddr{} }
func (c *sessionConn) RemoteAddr() net.Addr             { return pipeAddr{} }
func (c *sessionConn) SetDeadline(time.Time) error      { return nil }
func (c *sessionConn) SetReadDeadline(time.Time) error  { return nil }
func (c *sessionConn) SetWriteDeadline(time.Time) error { return nil }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "ssh-session" }
func (pipeAddr) String() string  { return "ssh-session" }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
