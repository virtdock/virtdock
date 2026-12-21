package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/transport"
)

// Setting up a node with one command. An admin asks for a setup command
// (POST /api/node-setup/tokens); it holds a one-time code. On the new
// machine, the command downloads a small script from virtdock, which
// downloads virtdock-node and runs it. virtdock-node installs libvirt and
// the virtdock user, fetches virtdock's public key with the code, and at
// the end reports the node's address and host keys with it, so virtdock
// trusts the host and adds the node by itself.
//
// The script, the binary, the key and the report are reachable without
// signing in (the machine has no session); the key and the report need a
// valid code.

const setupTokenTTL = time.Hour

// setupTokens are the one-time codes of setup commands.
type setupTokens struct {
	mu sync.Mutex
	m  map[string]time.Time // code → expiry
}

func (t *setupTokens) issue(now time.Time) (string, time.Time) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	code := hex.EncodeToString(b)
	exp := now.Add(setupTokenTTL)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]time.Time{}
	}
	for c, e := range t.m {
		if now.After(e) {
			delete(t.m, c)
		}
	}
	t.m[code] = exp
	return code, exp
}

// valid reports whether code is a current code; use spends it.
func (t *setupTokens) valid(code string, now time.Time, use bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for c, e := range t.m {
		if subtle.ConstantTimeCompare([]byte(c), []byte(code)) == 1 && now.Before(e) {
			if use {
				delete(t.m, c)
			}
			return true
		}
	}
	return false
}

// WithSSHKey gives the server virtdock's own public key, which setup
// commands install on new nodes.
func WithSSHKey(pub string) Option { return func(s *Server) { s.sshKey = pub } }

func (s *Server) nodeSetupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ssh-key", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"publicKey": s.sshKey})
	})
	mux.HandleFunc("POST /api/node-setup/tokens", func(w http.ResponseWriter, r *http.Request) {
		if s.sshKey == "" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "virtdock has no SSH key of its own (see the log at startup)"})
			return
		}
		code, exp := s.setup.issue(time.Now())
		writeJSON(w, http.StatusCreated, map[string]any{
			"token": code, "expires": exp, "publicKey": s.sshKey,
			"baseURL": strings.TrimRight(s.cfg.BaseURL, "/"), "selfSigned": s.cfg.TLS.SelfSigned,
			"pin": s.certPin(),
		})
	})
	mux.HandleFunc("GET /api/node-setup/script", s.setupScript)
	mux.HandleFunc("GET /api/node-setup/bin/{file}", s.setupBinary)
	mux.HandleFunc("GET /api/node-setup/key", func(w http.ResponseWriter, r *http.Request) {
		if !s.setup.valid(r.URL.Query().Get("token"), time.Now(), false) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "this setup command has expired or was used already; get a new one in virtdock (Nodes → Add node)"})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintln(w, s.sshKey)
	})
	mux.HandleFunc("POST /api/node-setup/enroll", s.enrollNode)
}

// isNodeSetupPublic: the paths a machine being set up uses without a
// session.
func isNodeSetupPublic(path string) bool {
	return path == "/api/node-setup/script" || path == "/api/node-setup/key" ||
		path == "/api/node-setup/enroll" || strings.HasPrefix(path, "/api/node-setup/bin/")
}

// origin is how the machine reaches virtdock: the configured baseURL, or
// the address the request came to.
func (s *Server) origin(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return strings.TrimRight(s.cfg.BaseURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if s.cfg.TrustProxy {
		if p := r.Header.Get("X-Forwarded-Proto"); p == "http" || p == "https" {
			scheme = p
		}
	}
	return scheme + "://" + r.Host
}

// setupScript downloads virtdock-node for the machine's CPU and runs it.
// It is piped into `sudo sh -s -- <options>`.
func (s *Server) setupScript(w http.ResponseWriter, r *http.Request) {
	base := s.origin(r)
	if !safeURL.MatchString(base) {
		http.Error(w, "unusable address "+base, http.StatusBadRequest)
		return
	}
	// A self-signed virtdock: the downloads and virtdock-node trust only
	// its certificate's key (curl --pinnedpubkey; wget can't pin).
	curlK, pinned, cliK := "", "", ""
	if s.cfg.TLS.SelfSigned {
		pin := s.certPin()
		if pin == "" {
			http.Error(w, "virtdock's self-signed certificate can't be read", http.StatusInternalServerError)
			return
		}
		curlK, pinned, cliK = " -k --pinnedpubkey '"+pin+"'", "yes", " --pin '"+pin+"'"
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, setupScriptTmpl, base, curlK, pinned, cliK)
}

// certPin is the self-signed certificate's public key, as curl's
// --pinnedpubkey takes it: sha256//<base64>. Empty for other certificates,
// which are checked the usual way.
func (s *Server) certPin() string {
	if !s.cfg.TLS.SelfSigned {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "tls", "cert.pem"))
	if err != nil {
		return ""
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return ""
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// safeURL keeps the address put into the script to characters that need
// no quoting in it.
var safeURL = regexp.MustCompile(`^https?://[A-Za-z0-9.:\[\]-]+(/[A-Za-z0-9._~/-]*)?$`)

const setupScriptTmpl = `#!/bin/sh
# Sets this machine up as a virtdock node: downloads virtdock-node from
# virtdock and runs it. See virtdock-node --help.
set -eu
VIRTDOCK='%[1]s'
pinned='%[3]s'
case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) echo "virtdock-node: unsupported CPU $(uname -m)" >&2; exit 1 ;;
esac
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
url="$VIRTDOCK/api/node-setup/bin/virtdock-node_linux_$arch"
echo "Downloading virtdock-node ($arch) from $VIRTDOCK..."
if command -v curl >/dev/null 2>&1; then
	curl -fsSL%[2]s -o "$dir/virtdock-node" "$url"
elif [ -n "$pinned" ]; then
	echo "virtdock-node: needs curl (virtdock's certificate is self-signed)" >&2; exit 1
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$dir/virtdock-node" "$url"
else
	echo "virtdock-node: needs curl or wget" >&2; exit 1
fi
chmod 0755 "$dir/virtdock-node"
# The script itself arrives on standard input: questions go to the terminal.
if [ -r /dev/tty ] && (: </dev/tty) 2>/dev/null; then
	"$dir/virtdock-node" setup --virtdock "$VIRTDOCK"%[4]s "$@" </dev/tty
else
	"$dir/virtdock-node" setup --virtdock "$VIRTDOCK"%[4]s --yes "$@"
fi
`

// setupBinary serves virtdock-node: a copy next to virtdock (packages,
// container, make node-cli), else the one of this virtdock version from
// the GitHub release, which virtdock downloads, checks against the
// release's SHA256SUMS and keeps in <dataDir>/node-cli. (Not a redirect:
// a node pinned to a self-signed virtdock can't follow it, and nodes need
// no internet access this way.)
func (s *Server) setupBinary(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if file != "virtdock-node_linux_amd64" && file != "virtdock-node_linux_arm64" {
		http.NotFound(w, r)
		return
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	dirs = append(dirs, "/usr/lib/virtdock", "bin")
	for _, d := range dirs {
		p := filepath.Join(d, file)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			serveBinary(w, r, p)
			return
		}
	}
	tag := "v" + strings.TrimPrefix(s.version, "v")
	if !releaseVersion.MatchString(tag) {
		http.Error(w, "this virtdock ("+s.version+") is no release, so there's no virtdock-node to download for it: run make node-cli, which puts it in bin/", http.StatusNotFound)
		return
	}
	cache := filepath.Join(s.cfg.DataDir, "node-cli", tag, file)
	if _, err := os.Stat(cache); err != nil {
		nodeCLIFetch.Lock()
		err := fetchNodeCLI(r.Context(), nodeCLIReleases+"/download/"+tag, file, cache)
		nodeCLIFetch.Unlock()
		if err != nil {
			slog.Warn("node setup: downloading virtdock-node", "err", err)
			http.Error(w, "virtdock couldn't download virtdock-node "+tag+" from GitHub ("+err.Error()+"). Put "+file+" next to the virtdock binary, or in /usr/lib/virtdock", http.StatusBadGateway)
			return
		}
	}
	serveBinary(w, r, cache)
}

func serveBinary(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, path)
}

var (
	// nodeCLIReleases is where releases are downloaded from (tests change it).
	nodeCLIReleases = "https://github.com/virtdock/virtdock/releases"
	nodeCLIFetch    sync.Mutex
	releaseVersion  = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-(rc|alpha|beta)\.?[0-9]+)?$`) // not git describe's v1.2.3-4-gabc
)

// fetchNodeCLI downloads a release file and its line of SHA256SUMS, and
// keeps the file only when they match.
func fetchNodeCLI(ctx context.Context, base, file, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return nil // another request got it meanwhile
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	get := func(name string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/"+name, nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", name, resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	sums, err := get("SHA256SUMS", 1<<20)
	if err != nil {
		return err
	}
	want := ""
	for l := range strings.SplitSeq(string(sums), "\n") {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == file {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("%s isn't in the release's SHA256SUMS", file)
	}
	bin, err := get(file, 128<<20)
	if err != nil {
		return err
	}
	if got := sha256.Sum256(bin); hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("%s doesn't match its checksum", file)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, bin, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// enrollRequest is what virtdock-node reports when it's done.
type enrollRequest struct {
	Token    string   `json:"token"`
	Name     string   `json:"name"`
	Address  string   `json:"address"`
	Port     int      `json:"port"`
	User     string   `json:"user"`
	HostKeys []string `json:"hostKeys"`
	OS       string   `json:"os,omitempty"`
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
var unixUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// enrollNode trusts a node's host keys and adds it.
func (s *Server) enrollNode(w http.ResponseWriter, r *http.Request) {
	var req enrollRequest
	if !decode(w, r, &req) {
		return
	}
	if !s.setup.valid(req.Token, time.Now(), false) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this setup command has expired or was used already; add the node in virtdock by hand (Nodes → Add node)"})
		return
	}
	addr := req.Address
	if addr == "" {
		addr, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	if ip := net.ParseIP(addr); ip == nil && !hostName.MatchString(addr) {
		writeError(w, fmt.Errorf("bad address %q", addr))
		return
	}
	if req.User == "" {
		req.User = "virtdock"
	}
	if !unixUser.MatchString(req.User) || req.Port < 0 || req.Port > 65535 {
		writeError(w, errors.New("bad user or port"))
		return
	}
	port := ""
	if req.Port != 0 && req.Port != 22 {
		port = fmt.Sprint(req.Port)
	}
	opts := transport.SSHOptions{SSHConfig: s.cfg.SSH, DataDir: s.cfg.DataDir, HostKeys: s.hostKeys}
	if _, err := transport.TrustHostKeys(opts, addr, port, req.HostKeys); err != nil {
		writeError(w, err)
		return
	}
	host := addr
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	uri := "ssh://" + req.User + "@" + host
	if port != "" {
		uri += ":" + port
	}
	name := req.Name
	if !hostName.MatchString(name) {
		name = addr
	}
	sum, err := s.nodes.Add(config.NodeConfig{Name: name, URI: uri, Description: req.OS})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the host keys are trusted now, but adding the node failed: " + err.Error() + ". Add it by hand with the address " + uri})
		return
	}
	s.setup.valid(req.Token, time.Now(), true)
	s.bus.Log("info", sum.ID, "virtdock", fmt.Sprintf("node %s added by its setup command (%s)", name, uri))
	slog.Info("node enrolled", "name", name, "uri", uri)
	writeJSON(w, http.StatusCreated, map[string]string{"id": sum.ID, "name": name, "uri": uri, "url": s.origin(r) + "/nodes/" + sum.ID})
}
