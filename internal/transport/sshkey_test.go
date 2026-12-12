package transport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestEnsureOwnKey(t *testing.T) {
	dir := t.TempDir()
	pub, err := EnsureOwnKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pub, "ssh-ed25519 ") || !strings.HasSuffix(pub, " virtdock") {
		t.Fatalf("public key %q", pub)
	}
	st, err := os.Stat(OwnKeyFile(dir))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", st, err)
	}
	again, err := EnsureOwnKey(dir)
	if err != nil || again != pub {
		t.Fatal("the key must be kept, not made anew")
	}
}

func TestTrustHostKeys(t *testing.T) {
	dir := t.TempDir()
	pub, _ := EnsureOwnKey(t.TempDir()) // any valid key will do
	n, err := TrustHostKeys(SSHOptions{DataDir: dir}, "192.168.1.50", "22", []string{pub})
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if n, _ := TrustHostKeys(SSHOptions{DataDir: dir}, "192.168.1.50", "22", []string{pub}); n != 0 {
		t.Fatal("added twice")
	}
	if _, err := TrustHostKeys(SSHOptions{DataDir: dir}, "hv", "2222", []string{pub}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "known_hosts"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "192.168.1.50 ssh-ed25519 ") || !strings.HasPrefix(lines[1], "[hv]:2222 ssh-ed25519 ") {
		t.Fatalf("known_hosts:\n%s", b)
	}
	for _, l := range lines {
		if _, _, _, _, _, err := ssh.ParseKnownHosts([]byte(l)); err != nil {
			t.Fatalf("not a known_hosts line %q: %v", l, err)
		}
	}
	if _, err := TrustHostKeys(SSHOptions{DataDir: dir}, "x", "22", []string{"garbage"}); err == nil {
		t.Fatal("garbage accepted")
	}
}
