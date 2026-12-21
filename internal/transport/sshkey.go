package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/virtdock/virtdock/internal/store"
)

// OwnKeyFile is virtdock's own SSH key, in its data directory. virtdock
// creates it on first start and always offers it when it logs in to a
// node, so a node set up with virtdock-node needs no other key.
func OwnKeyFile(dataDir string) string { return filepath.Join(dataDir, "ssh", "id_ed25519") }

// SyncOwnKey makes virtdock's own key the same for every instance sharing
// st: the database copy wins and is written to OwnKeyFile(dataDir) (ssh
// reads it from there). Without one in the database, the key file is
// stored there, or a new key is made. It returns the public key as an
// authorized_keys line.
func SyncOwnKey(ctx context.Context, st store.Store, dataDir string) (string, error) {
	path := OwnKeyFile(dataDir)
	type secret struct {
		PrivateKey string `json:"privateKey"`
	}
	var key []byte
	err := st.Tx(ctx, store.Secrets, func(tx store.Docs) error {
		sec, err := store.GetJSON[secret](ctx, tx, store.Secrets, store.SecretSSH)
		switch {
		case err == nil:
			key = []byte(sec.PrivateKey)
			if _, err := ssh.ParsePrivateKey(key); err != nil {
				return fmt.Errorf("the SSH key in the database: %w", err)
			}
			return nil
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		b, err := os.ReadFile(path) // #nosec G304 -- fixed file in the configured data directory
		switch {
		case errors.Is(err, os.ErrNotExist):
			if b, err = newKeyPEM(); err != nil {
				return err
			}
		case err != nil:
			return err
		}
		key = b
		return store.PutJSON(ctx, tx, store.Secrets, store.SecretSSH, secret{PrivateKey: string(b)})
	})
	if err != nil {
		return "", err
	}
	have, err := os.ReadFile(path) // #nosec G304 -- fixed file in the configured data directory
	if err != nil || !bytes.Equal(have, key) {
		if err == nil {
			// Keep the other key: nodes may still trust it.
			slog.Warn("virtdock's SSH key in the data directory differs from the database's; using the database's", "kept", path+".old")
			if err := os.Rename(path, path+".old"); err != nil {
				return "", err
			}
		}
		if err := writeKey(path, key); err != nil {
			return "", err
		}
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " virtdock", nil
}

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
	b, err := newKeyPEM()
	if err != nil {
		return nil, err
	}
	return b, writeKey(path, b)
}

func newKeyPEM() ([]byte, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "virtdock")
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(block), nil
}

func writeKey(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// TrustHostKeys records a node's host keys, as reported by virtdock-node,
// in the file virtdock trusts new host keys in: known_hosts in the data
// directory, or the first of ssh.knownHostsFiles when those are set.
func TrustHostKeys(opts SSHOptions, host, port string, keys []string) (int, error) {
	// virtdock's own known_hosts, which it always reads: configured
	// knownHostsFiles may be read-only (a Kubernetes Secret).
	file := filepath.Join(opts.DataDir, "known_hosts")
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
	if opts.HostKeys != nil {
		ctx, cancel := store.Ctx()
		defer cancel()
		return opts.HostKeys.Add(ctx, lines)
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
