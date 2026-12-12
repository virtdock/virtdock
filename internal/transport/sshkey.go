package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/virtdock/virtdock/internal/config"
)

// OwnKeyFile is virtdock's own SSH key, in its data directory. virtdock
// creates it on first start and always offers it when it logs in to a
// node, so a node set up with virtdock-node needs no other key.
func OwnKeyFile(dataDir string) string { return filepath.Join(dataDir, "ssh", "id_ed25519") }

// EnsureOwnKey creates virtdock's own key if it doesn't exist yet and
// returns its public key as an authorized_keys line.
func EnsureOwnKey(dataDir string) (string, error) {
	path := OwnKeyFile(dataDir)
	b, err := os.ReadFile(path) // #nosec G304 -- fixed file in the configured data directory
	if errors.Is(err, os.ErrNotExist) {
		b, err = newOwnKey(path)
	}
	if err != nil {
		return "", err
	}
	signer, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " virtdock", nil
}

func newOwnKey(path string) ([]byte, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "virtdock")
	if err != nil {
		return nil, err
	}
	b := pem.EncodeToMemory(block)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return nil, err
	}
	return b, os.Rename(tmp, path)
}

// TrustHostKeys records a node's host keys, as reported by virtdock-node,
// in the file virtdock trusts new host keys in: known_hosts in the data
// directory, or the first of ssh.knownHostsFiles when those are set.
func TrustHostKeys(opts SSHOptions, host, port string, keys []string) (int, error) {
	file := filepath.Join(opts.DataDir, "known_hosts")
	if len(opts.KnownHostsFiles) > 0 {
		file = config.ExpandHome(opts.KnownHostsFiles[0])
	}
	addr := host
	if port != "" && port != "22" {
		addr = "[" + host + "]:" + port
	}
	var lines []string
	for _, k := range keys {
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k))
		if err != nil {
			return 0, fmt.Errorf("host key %q: %w", k, err)
		}
		lines = append(lines, addr+" "+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk))))
	}
	if len(lines) == 0 {
		return 0, errors.New("no host keys")
	}
	old, _ := os.ReadFile(file) // #nosec G304 -- virtdock's own known_hosts
	var add []string
	for _, l := range lines {
		if !strings.Contains(string(old), l) {
			add = append(add, l)
		}
	}
	if len(add) == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- virtdock's own known_hosts
	if err != nil {
		return 0, err
	}
	defer f.Close()
	_, err = f.WriteString(strings.Join(add, "\n") + "\n")
	return len(add), err
}
