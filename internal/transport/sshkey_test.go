package transport

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/virtdock/virtdock/internal/store/storetest"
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

// A node that set itself up is trusted also when knownHostsFiles point
// elsewhere, such as a read-only Kubernetes Secret.
func TestTrustedHostKeysAreReadWithKnownHostsFiles(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(secret, []byte("other.lan ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	opts := SSHOptions{DataDir: dir}
	opts.KnownHostsFiles = []string{secret}
	pubLine, err := EnsureOwnKey(t.TempDir()) // any ed25519 key will do as a host key
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TrustHostKeys(opts, "192.168.1.50", "22", []string{pubLine}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(secret); strings.Contains(string(b), "192.168.1.50") {
		t.Fatal("wrote to the configured file")
	}
	tr := &sshTransport{opts: opts}
	cb, _, err := tr.hostKeyCallback("192.168.1.50:22")
	if err != nil {
		t.Fatal(err)
	}
	pk, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(pubLine))
	if err := cb("192.168.1.50:22", &net.TCPAddr{IP: net.ParseIP("192.168.1.50"), Port: 22}, pk); err != nil {
		t.Fatalf("enrolled host not trusted: %v", err)
	}
}

// Instances sharing a database end up with one key: the first one's file
// goes into the database, a new instance (empty data dir) gets it written
// out, and one with a different file is overruled (its file kept as .old).
func TestSyncOwnKey(t *testing.T) {
	ctx := context.Background()
	db := storetest.New(t)
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	orig, err := EnsureOwnKey(a) // an existing install
	if err != nil {
		t.Fatal(err)
	}
	pubA, err := SyncOwnKey(ctx, db, a)
	if err != nil || pubA != orig {
		t.Fatalf("existing key must be kept: %q vs %q (%v)", pubA, orig, err)
	}
	pubB, err := SyncOwnKey(ctx, db, b)
	if err != nil || pubB != pubA {
		t.Fatalf("new instance got another key: %v", err)
	}
	if fi, err := os.Stat(OwnKeyFile(b)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file not written: %v", err)
	}
	other, _ := EnsureOwnKey(c)
	pubC, err := SyncOwnKey(ctx, db, c)
	if err != nil || pubC != pubA || pubC == other {
		t.Fatalf("the database's key must win: %v", err)
	}
	if _, err := os.Stat(OwnKeyFile(c) + ".old"); err != nil {
		t.Fatal("the overruled key file must be kept")
	}
}
