package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// legacyImport is the Meta document that records the data directory
// import, so it runs once.
const legacyImport = "legacy-import"

// LegacyFile is a state file of virtdock before it had a database.
type LegacyFile struct {
	Name string // relative to the data directory
	Coll string // collection its records go to
	// Rename: after the import the file is renamed to <name>.imported, so
	// it's clear it's no longer read (and kept as a backup).
	Rename bool
}

// LegacyFiles are the files ImportDataDir reads.
var LegacyFiles = []LegacyFile{
	{"users.json", Users, true},
	{"nodes.json", Nodes, true},
	{"jobs.json", Jobs, true},
	{"placement.json", Placement, true},
	{"notifications.json", Notifications, true}, // and Cursors
	{"session.key", Secrets, true},
	// The SSH key file stays: ssh reads it from there (see
	// transport.SyncOwnKey); the database copy is what other instances
	// and a database copy get.
	{filepath.Join("ssh", "id_ed25519"), Secrets, false},
}

// Secret document IDs.
const (
	SecretSession = "session" // {"key": "<hex>"}: signs session cookies
	SecretSSH     = "ssh"     // {"privateKey": "<PEM>"}: virtdock's own SSH key
	// {"key": "<token>"}: the generated setup token, while there is no
	// admin, so every instance asks for the same one.
	SecretSetupToken = "setup-token"
)

// ImportReport says what ImportDataDir did.
type ImportReport struct {
	Skipped bool           // already imported earlier (or nothing to import)
	Counts  map[string]int // collection → documents imported
	Files   []string       // files read
	At      time.Time
}

func (r ImportReport) String() string {
	if r.Skipped {
		return "nothing to import"
	}
	keys := make([]string, 0, len(r.Counts))
	for k := range r.Counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %d", k, r.Counts[k]))
	}
	return strings.Join(parts, ", ")
}

// HasLegacyData reports whether dir has state files from before the
// database that haven't been imported.
func HasLegacyData(dir string) bool {
	for _, f := range LegacyFiles {
		if !f.Rename {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, f.Name)); err == nil {
			return true
		}
	}
	return false
}

// ImportDataDir copies the JSON state files of an older virtdock in dir
// into st, all in one transaction. It does nothing if st records an
// earlier import, unless force is set. With rename, the files are renamed
// to <name>.imported afterwards. Documents with the same ID already in
// st are replaced.
func ImportDataDir(ctx context.Context, st Store, dir string, force, rename bool) (ImportReport, error) {
	rep := ImportReport{Counts: map[string]int{}, At: time.Now().UTC()}
	if !force {
		if _, err := st.Get(ctx, Meta, legacyImport); err == nil {
			rep.Skipped = true
			return rep, nil
		} else if !errors.Is(err, ErrNotFound) {
			return rep, err
		}
	}
	type rec struct {
		coll, id string
		data     []byte
	}
	var recs []rec
	add := func(coll, id string, data []byte) {
		recs = append(recs, rec{coll, id, data})
		rep.Counts[coll]++
	}
	read := func(name string) ([]byte, bool, error) {
		b, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- fixed names in the data directory
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		rep.Files = append(rep.Files, name)
		return b, true, nil
	}
	// A list of objects with an "id".
	list := func(coll string, raw []json.RawMessage, name string) error {
		for i, r := range raw {
			var head struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(r, &head); err != nil || head.ID == "" {
				return fmt.Errorf("%s: entry %d has no id", name, i+1)
			}
			add(coll, head.ID, r)
		}
		return nil
	}

	for _, f := range LegacyFiles {
		b, ok, err := read(f.Name)
		if err != nil {
			return rep, err
		}
		if !ok || len(strings.TrimSpace(string(b))) == 0 {
			continue
		}
		switch f.Name {
		case "users.json":
			var file struct {
				Users []json.RawMessage `json:"users"`
			}
			if err := json.Unmarshal(b, &file); err != nil {
				return rep, fmt.Errorf("%s: %w", f.Name, err)
			}
			if err := list(f.Coll, file.Users, f.Name); err != nil {
				return rep, err
			}
		case "notifications.json":
			var file struct {
				Items   []json.RawMessage `json:"items"`
				Cursors map[string]string `json:"cursors"`
			}
			if err := json.Unmarshal(b, &file); err != nil {
				return rep, fmt.Errorf("%s: %w", f.Name, err)
			}
			if err := list(f.Coll, file.Items, f.Name); err != nil {
				return rep, err
			}
			for node, c := range file.Cursors {
				data, _ := json.Marshal(map[string]string{"cursor": c})
				add(Cursors, node, data)
			}
		case "session.key":
			data, _ := json.Marshal(map[string]string{"key": strings.TrimSpace(string(b))})
			add(Secrets, SecretSession, data)
		case filepath.Join("ssh", "id_ed25519"):
			data, _ := json.Marshal(map[string]string{"privateKey": string(b)})
			add(Secrets, SecretSSH, data)
		default: // nodes, jobs, placement: a JSON list
			var raw []json.RawMessage
			if err := json.Unmarshal(b, &raw); err != nil {
				return rep, fmt.Errorf("%s: %w", f.Name, err)
			}
			if err := list(f.Coll, raw, f.Name); err != nil {
				return rep, err
			}
		}
	}
	if len(recs) == 0 && !force {
		rep.Skipped = true
	}
	err := st.Tx(ctx, Meta, func(tx Docs) error {
		for _, r := range recs {
			if err := tx.Put(ctx, r.coll, r.id, r.data); err != nil {
				return fmt.Errorf("%s/%s: %w", r.coll, r.id, err)
			}
		}
		return PutJSON(ctx, tx, Meta, legacyImport, map[string]any{"at": rep.At, "dir": dir, "counts": rep.Counts})
	})
	if err != nil {
		return rep, fmt.Errorf("importing %s: %w", dir, err)
	}
	if rename {
		for _, f := range LegacyFiles {
			p := filepath.Join(dir, f.Name)
			if _, err := os.Stat(p); f.Rename && err == nil {
				if err := os.Rename(p, p+".imported"); err != nil {
					return rep, fmt.Errorf("imported, but renaming %s failed: %w", p, err)
				}
			}
		}
	}
	return rep, nil
}

// CopyReport says what Copy did.
type CopyReport struct {
	Docs    map[string]int // collection → documents
	Samples int
}

// Copy copies every document and sample from src to dst (e.g. from
// sqlite to postgres). dst must have no documents, unless overwrite is
// set; documents with the same ID are then replaced.
func Copy(ctx context.Context, src, dst Store, overwrite bool) (CopyReport, error) {
	rep := CopyReport{Docs: map[string]int{}}
	if !overwrite {
		have, err := dst.Collections(ctx)
		if err != nil {
			return rep, err
		}
		if len(have) > 0 {
			return rep, fmt.Errorf("the target database already has data (%s); use --overwrite to copy over it", strings.Join(have, ", "))
		}
	}
	colls, err := src.Collections(ctx)
	if err != nil {
		return rep, err
	}
	for _, c := range colls {
		docs, err := src.List(ctx, c)
		if err != nil {
			return rep, fmt.Errorf("reading %s: %w", c, err)
		}
		err = dst.Tx(ctx, c, func(tx Docs) error {
			for _, d := range docs {
				if err := tx.Put(ctx, c, d.ID, d.Data); err != nil {
					return fmt.Errorf("%s/%s: %w", c, d.ID, err)
				}
			}
			return nil
		})
		if err != nil {
			return rep, err
		}
		rep.Docs[c] = len(docs)
	}
	var batch []Sample
	flush := func() error {
		if err := dst.WriteSamples(ctx, batch); err != nil {
			return err
		}
		rep.Samples += len(batch)
		batch = batch[:0]
		return nil
	}
	// src and dst are different databases (on sqlite src holds its only
	// connection while scanning), so writing while reading is fine.
	err = src.ScanSamples(ctx, func(s Sample) error {
		batch = append(batch, s)
		if len(batch) >= 1000 {
			return flush()
		}
		return nil
	})
	if err != nil {
		return rep, fmt.Errorf("copying samples: %w", err)
	}
	return rep, flush()
}
