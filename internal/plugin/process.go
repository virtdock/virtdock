package plugin

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// process runs and supervises a plugin's backend: it restarts it with
// backoff when it exits, and keeps the last lines it printed.
type process struct {
	id      string
	cmdPath string
	args    []string
	dir     string
	env     []string
	addr    string // 127.0.0.1:port the plugin listens on
	secret  string // sent with every proxied request
	onState func(status, detail string)

	cancel context.CancelFunc
	done   chan struct{}

	mu   sync.Mutex
	logs []string
}

const keepLogLines = 300

// freeAddr picks a free loopback port for a plugin to listen on.
func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String(), nil
}

func (p *process) start() {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan struct{})
	go p.supervise(ctx)
}

// stop ends the process (SIGTERM, then SIGKILL after 5s) and waits for it.
func (p *process) stop() {
	if p.cancel == nil {
		return
	}
	p.cancel()
	<-p.done
}

func (p *process) supervise(ctx context.Context) {
	defer close(p.done)
	backoff := time.Second
	for {
		started := time.Now()
		p.onState("starting", "")
		err := p.runOnce(ctx)
		if ctx.Err() != nil {
			p.onState("stopped", "")
			return
		}
		detail := "exited"
		if err != nil {
			detail = err.Error()
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		p.onState("crashed", fmt.Sprintf("%s; restarting in %s", detail, backoff))
		slog.Warn("plugin exited", "plugin", p.id, "err", detail, "restartIn", backoff)
		select {
		case <-ctx.Done():
			p.onState("stopped", "")
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (p *process) runOnce(ctx context.Context) error {
	cmd := exec.Command(p.cmdPath, p.args...) // #nosec G204 -- the plugin's own executable, installed by an admin
	cmd.Dir = p.dir
	cmd.Env = p.env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); p.capture(stdout) }()

	exited := make(chan error, 1)
	go func() { wg.Wait(); exited <- cmd.Wait() }()

	ready := make(chan bool, 1)
	go func() { ready <- p.waitReady(ctx, 20*time.Second) }()

	for {
		select {
		case ok := <-ready:
			ready = nil
			if ok {
				p.onState("running", "")
			} else {
				p.onState("starting", "the plugin doesn't answer on /healthz yet")
			}
		case err := <-exited:
			return err
		case <-ctx.Done():
			_ = cmd.Process.Signal(syscall.SIGTERM)
			var err error
			select {
			case err = <-exited:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				err = <-exited
			}
			if err != nil {
				slog.Debug("plugin stopped", "plugin", p.id, "err", err)
			}
			return ctx.Err()
		}
	}
}

func (p *process) waitReady(ctx context.Context, limit time.Duration) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+p.addr+"/healthz", nil)
		req.Header.Set(SecretHeader, p.secret)
		if resp, err := c.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return false
}

func (p *process) capture(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		slog.Info("plugin: "+line, "plugin", p.id)
		p.mu.Lock()
		p.logs = append(p.logs, time.Now().Format(time.TimeOnly)+" "+line)
		if len(p.logs) > keepLogLines {
			p.logs = p.logs[len(p.logs)-keepLogLines:]
		}
		p.mu.Unlock()
	}
}

func (p *process) lines() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.logs...)
}

// baseEnv is what a plugin inherits from virtdock's environment: enough to
// run, but no secrets such as OAuth client secrets.
func baseEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "TZ", "LANG", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
