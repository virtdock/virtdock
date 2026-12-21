package transport

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/store"
)

// topicHostKeys: another instance trusted new host keys.
const topicHostKeys = "hostkeys"

// HostKeys is virtdock's own known_hosts, the host keys it trusted itself
// (on first use, with ssh.acceptNewHostKeys, or reported by a node that
// set itself up), shared through the database by every instance. The file
// known_hosts in the data directory is this instance's copy, which the
// SSH client reads.
type HostKeys struct {
	st    store.Store
	file  string
	peers *cluster.Cluster

	mu sync.Mutex // one writer of the file at a time
}

type hostKeyDoc struct {
	Line string `json:"line"`
}

// NewHostKeys keeps the host keys in st, and the copy in dataDir.
func NewHostKeys(st store.Store, dataDir string) *HostKeys {
	return &HostKeys{st: st, file: filepath.Join(dataDir, "known_hosts")}
}

// Connect makes keys trusted by one instance trusted by all of c. Call
// before c starts.
func (h *HostKeys) Connect(c *cluster.Cluster) {
	h.peers = c
	reload := func(cluster.Message) {
		go func() {
			ctx, cancel := store.Ctx()
			defer cancel()
			if err := h.Sync(ctx); err != nil {
				slog.Warn("updating known_hosts from the database failed", "err", err)
			}
		}()
	}
	c.Handle(topicHostKeys, reload)
	c.Handle(cluster.TopicResync, reload)
}

// Sync makes the database and the file agree: lines only in the file
// (from an older virtdock, or one without a database) are added to the
// database, then the file is rewritten from it.
func (h *HostKeys) Sync(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	local, err := readLines(h.file)
	if err != nil {
		return err
	}
	var lines []string
	err = h.st.Tx(ctx, store.HostKeys, func(tx store.Docs) error {
		docs, err := tx.List(ctx, store.HostKeys)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, d := range docs {
			var doc hostKeyDoc
			if err := json.Unmarshal(d.Data, &doc); err == nil && doc.Line != "" {
				have[doc.Line] = true
				lines = append(lines, doc.Line)
			}
		}
		for _, l := range local {
			if !have[l] {
				if err := store.PutJSON(ctx, tx, store.HostKeys, lineID(l), hostKeyDoc{Line: l}); err != nil {
					return err
				}
				have[l] = true
				lines = append(lines, l)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if slices.Equal(lines, local) {
		return nil
	}
	return writeLines(h.file, lines)
}

// Add trusts known_hosts lines, on every instance. It returns how many
// were new.
func (h *HostKeys) Add(ctx context.Context, lines []string) (int, error) {
	h.mu.Lock()
	var added []string
	err := h.st.Tx(ctx, store.HostKeys, func(tx store.Docs) error {
		added = added[:0]
		for _, l := range lines {
			l = strings.TrimSpace(l)
			id := lineID(l)
			if _, err := tx.Get(ctx, store.HostKeys, id); err == nil {
				continue
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err := store.PutJSON(ctx, tx, store.HostKeys, id, hostKeyDoc{Line: l}); err != nil {
				return err
			}
			added = append(added, l)
		}
		return nil
	})
	if err == nil && len(added) > 0 {
		err = appendLines(h.file, added)
	}
	h.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if len(added) > 0 && h.peers != nil {
		h.peers.Send(topicHostKeys, nil)
	}
	return len(added), nil
}

func lineID(line string) string {
	sum := sha256.Sum256([]byte(line))
	return hex.EncodeToString(sum[:12])
}

// readLines returns the non-empty lines of a known_hosts file (none if
// it doesn't exist).
func readLines(path string) ([]string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- virtdock's own known_hosts
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			out = append(out, l)
		}
	}
	return out, sc.Err()
}

// writeLines replaces the file atomically.
func writeLines(path string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func appendLines(path string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- virtdock's own known_hosts
	if err != nil {
		return err
	}
	_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
