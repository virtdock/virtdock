package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/store/storetest"
	"github.com/virtdock/virtdock/internal/transport"
)

func setupServer(t *testing.T) (*Server, *http.ServeMux) {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	bus := events.New(10)
	mgr := node.NewManager(cfg, bus, storetest.New(t))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	pub, err := transport.EnsureOwnKey(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: cfg, nodes: mgr, bus: bus, sshKey: pub, version: "0.0.17"}
	mux := http.NewServeMux()
	s.nodeSetupRoutes(mux)
	return s, mux
}

func TestNodeSetupEnroll(t *testing.T) {
	s, mux := setupServer(t)
	admin := &auth.User{Role: auth.RoleAdmin}
	w := call(mux, "POST", "/api/node-setup/tokens", "", admin)
	var tok struct {
		Token     string    `json:"token"`
		Expires   time.Time `json:"expires"`
		PublicKey string    `json:"publicKey"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &tok) != nil || len(tok.Token) < 32 || tok.PublicKey != s.sshKey {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	if w := call(mux, "GET", "/api/node-setup/key?token=nope", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("key with a wrong code: %d", w.Code)
	}
	if w := call(mux, "GET", "/api/node-setup/key?token="+tok.Token, "", nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != s.sshKey {
		t.Fatalf("key: %d %s", w.Code, w.Body)
	}

	hostKey := strings.TrimSuffix(s.sshKey, " virtdock") + " root@hv3"
	body := `{"token":"` + tok.Token + `","name":"hv3","address":"192.0.2.10","port":22,"user":"virtdock","hostKeys":["` + hostKey + `"],"os":"Debian GNU/Linux 13"}`
	if w := call(mux, "POST", "/api/node-setup/enroll", strings.Replace(body, tok.Token, "nope", 1), nil); w.Code != http.StatusForbidden {
		t.Fatalf("enroll with a wrong code: %d", w.Code)
	}
	w = call(mux, "POST", "/api/node-setup/enroll", body, nil)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"uri":"ssh://virtdock@192.0.2.10"`) {
		t.Fatalf("enroll: %d %s", w.Code, w.Body)
	}
	if n, err := s.nodes.Get("hv3"); err != nil || n.Summary().Description != "Debian GNU/Linux 13" {
		t.Fatalf("node not added: %v", err)
	}
	kh, _ := os.ReadFile(filepath.Join(s.cfg.DataDir, "known_hosts"))
	if !strings.HasPrefix(string(kh), "192.0.2.10 ssh-ed25519 ") {
		t.Fatalf("known_hosts: %q", kh)
	}
	if w := call(mux, "POST", "/api/node-setup/enroll", body, nil); w.Code != http.StatusForbidden {
		t.Fatalf("a code works once: %d", w.Code)
	}
}

func TestNodeSetupEnrollRejects(t *testing.T) {
	_, mux := setupServer(t)
	w := call(mux, "POST", "/api/node-setup/tokens", "", &auth.User{Role: auth.RoleAdmin})
	var tok struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &tok)
	for _, b := range []string{
		`{"token":"T","name":"x","address":"a b; rm -rf /","hostKeys":["x"]}`,
		`{"token":"T","name":"x","address":"192.0.2.11","user":"root;id","hostKeys":["x"]}`,
		`{"token":"T","name":"x","address":"192.0.2.11","hostKeys":["not a key"]}`,
	} {
		if w := call(mux, "POST", "/api/node-setup/enroll", strings.Replace(b, "T", tok.Token, 1), nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", b, w.Code, w.Body)
		}
	}
}

// writeSelfSigned puts a certificate where a self-signed virtdock keeps
// it, and returns its curl pin.
func writeSelfSigned(t *testing.T, dataDir string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataDir, "tls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	spki, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	sum := sha256.Sum256(spki)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

func TestNodeSetupScriptAndBinary(t *testing.T) {
	s, mux := setupServer(t)
	r := httptest.NewRequest("GET", "/api/node-setup/script", nil)
	r.Host = "virtdock.lan:8080"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "VIRTDOCK='http://virtdock.lan:8080'") || strings.Contains(w.Body.String(), "%!") || strings.Contains(w.Body.String(), "--pin") {
		t.Fatalf("script:\n%s", w.Body)
	}
	s.cfg.TLS.SelfSigned = true
	pin := writeSelfSigned(t, s.cfg.DataDir)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "curl -fsSL -k --pinnedpubkey '"+pin+"'") || !strings.Contains(w.Body.String(), "--pin '"+pin+"'") {
		t.Fatalf("self-signed script:\n%s", w.Body)
	}
	w = call(mux, "POST", "/api/node-setup/tokens", "", &auth.User{Role: auth.RoleAdmin})
	if !strings.Contains(w.Body.String(), `"pin":"`+strings.ReplaceAll(pin, "+", `\u002b`)) && !strings.Contains(w.Body.String(), `"pin":"`+pin) {
		t.Fatalf("tokens without the pin: %s", w.Body)
	}
	r.Host = "evil'$(id)"
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("a Host header that would break the script: %d", w.Code)
	}

	// No copy next to virtdock: it downloads the release's, checked
	// against SHA256SUMS, once.
	bin := []byte("\x7fELF fake virtdock-node")
	sum := sha256.Sum256(bin)
	sums := hex.EncodeToString(sum[:]) + "  virtdock-node_linux_arm64\n" + strings.Repeat("0", 64) + "  virtdock-node_linux_amd64\n"
	hits := 0
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/download/v0.0.17/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/download/v0.0.17/virtdock-node_linux_arm64", "/download/v0.0.17/virtdock-node_linux_amd64":
			_, _ = w.Write(bin)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	old := nodeCLIReleases
	nodeCLIReleases = gh.URL
	defer func() { nodeCLIReleases = old }()
	for range 2 {
		w = call(mux, "GET", "/api/node-setup/bin/virtdock-node_linux_arm64", "", nil)
		if w.Code != http.StatusOK || w.Body.String() != string(bin) {
			t.Fatalf("binary: %d %s", w.Code, w.Body)
		}
	}
	if hits != 2 {
		t.Errorf("downloaded %d files, want SHA256SUMS and the binary once", hits)
	}
	if w := call(mux, "GET", "/api/node-setup/bin/virtdock-node_linux_amd64", "", nil); w.Code != http.StatusBadGateway {
		t.Fatalf("a binary that doesn't match its checksum: %d", w.Code)
	}
	if w := call(mux, "GET", "/api/node-setup/bin/..%2f..%2fetc%2fpasswd", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("other files: %d", w.Code)
	}
	s.version = "v0.0.17-3-gabc-dirty"
	if w := call(mux, "GET", "/api/node-setup/bin/virtdock-node_linux_arm64", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("a development build: %d", w.Code)
	}
}
