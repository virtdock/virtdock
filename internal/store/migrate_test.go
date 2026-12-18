package store_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// A data directory as virtdock left it before it had a database.
func legacyDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"users.json": `{"users":[{"id":"local:roger","login":"roger","role":"admin","epoch":42},
			{"id":"github:7","login":"eve","role":"viewer","epoch":1}]}`,
		"nodes.json":         `[{"id":"virt2","name":"virt2","uri":"qemu+ssh://virt2/system"},{"id":"virt1","name":"virt1","uri":"qemu+ssh://virt1/system"}]`,
		"jobs.json":          `[{"id":"job-3","kind":"migrate","title":"Migrate a","status":"done","started":"2026-12-01T10:00:00Z"}]`,
		"placement.json":     `[{"id":"ab12","name":"db pair","vms":["db1","db2"],"strict":true}]`,
		"notifications.json": `{"items":[{"id":"n1","kind":"vm-crashed","title":"VM x crashed","state":"open","count":2}],"cursors":{"virt1":"s=abc"}}`,
		"session.key":        "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff\n",
		"ssh/id_ed25519":     "-----BEGIN OPENSSH PRIVATE KEY-----\nxyz\n-----END OPENSSH PRIVATE KEY-----\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestImportDataDir(t *testing.T) {
	ctx := context.Background()
	dir := legacyDir(t)
	db := storetest.New(t)
	if !store.HasLegacyData(dir) {
		t.Fatal("legacy data not detected")
	}
	rep, err := store.ImportDataDir(ctx, db, dir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{store.Users: 2, store.Nodes: 2, store.Jobs: 1, store.Placement: 1, store.Notifications: 1, store.Cursors: 1, store.Secrets: 2}
	for c, n := range want {
		if rep.Counts[c] != n {
			t.Errorf("%s: imported %d, want %d (%s)", c, rep.Counts[c], n, rep)
		}
	}
	// Records come through unchanged, nodes in their order.
	type user struct {
		Login string `json:"login"`
		Epoch int    `json:"epoch"`
	}
	if u, err := store.GetJSON[user](ctx, db, store.Users, "local:roger"); err != nil || u.Epoch != 42 {
		t.Errorf("user: %+v %v", u, err)
	}
	nodes, _ := db.List(ctx, store.Nodes)
	if len(nodes) != 2 || nodes[0].ID != "virt2" {
		t.Errorf("node order: %+v", nodes)
	}
	if c, err := store.GetJSON[map[string]string](ctx, db, store.Cursors, "virt1"); err != nil || c["cursor"] != "s=abc" {
		t.Errorf("cursor: %v %v", c, err)
	}
	if k, err := store.GetJSON[map[string]string](ctx, db, store.Secrets, store.SecretSession); err != nil || len(k["key"]) != 64 {
		t.Errorf("session key: %v %v", k, err)
	}
	// Files renamed, except the SSH key ssh still reads.
	if _, err := os.Stat(filepath.Join(dir, "users.json.imported")); err != nil {
		t.Error("users.json not renamed")
	}
	if _, err := os.Stat(filepath.Join(dir, "ssh", "id_ed25519")); err != nil {
		t.Error("the SSH key file must stay")
	}
	if store.HasLegacyData(dir) {
		t.Error("still legacy data after the import")
	}
	// Once only.
	if err := os.WriteFile(filepath.Join(dir, "nodes.json"), []byte(`[{"id":"late"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.ImportDataDir(ctx, db, dir, false, true); err != nil || !rep.Skipped {
		t.Fatalf("second import: %+v %v", rep, err)
	}
	if _, err := db.Get(ctx, store.Nodes, "late"); err == nil {
		t.Error("a second import ran")
	}
	// Unless forced.
	if _, err := store.ImportDataDir(ctx, db, dir, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(ctx, store.Nodes, "late"); err != nil {
		t.Error("forced import didn't run")
	}
}

func TestImportBrokenFileImportsNothing(t *testing.T) {
	ctx := context.Background()
	dir := legacyDir(t)
	if err := os.WriteFile(filepath.Join(dir, "placement.json"), []byte(`[{"name":"no id"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	db := storetest.New(t)
	if _, err := store.ImportDataDir(ctx, db, dir, false, true); err == nil {
		t.Fatal("a broken file was accepted")
	}
	if colls, _ := db.Collections(ctx); len(colls) != 0 {
		t.Fatalf("partial import: %v", colls)
	}
	if _, err := os.Stat(filepath.Join(dir, "users.json")); err != nil {
		t.Fatal("files renamed after a failed import")
	}
}

func TestGuessDriverAndRedact(t *testing.T) {
	for url, want := range map[string]string{
		"/var/lib/virtdock/virtdock.db":    "sqlite",
		"postgres://u:p@h/db":              "postgres",
		"postgresql://h/db":                "postgres",
		"mysql://h/db":                     "mariadb",
		"mongodb+srv://cluster.example/db": "mongodb",
	} {
		if got := store.GuessDriver(url); got != want {
			t.Errorf("GuessDriver(%q) = %q, want %q", url, got, want)
		}
	}
	if got := store.Redact("postgres://virtdock:s3cret@db:5432/v?sslmode=require"); got != "postgres://virtdock:***@db:5432/v?sslmode=require" {
		t.Errorf("Redact = %q", got)
	}
	if _, err := store.Open(context.Background(), "mongodb", "mongodb://x"); err == nil {
		t.Error("planned driver opened")
	}
}
