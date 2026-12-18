package sqlstore_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/sqlstore"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func TestSQLite(t *testing.T) {
	storetest.Conformance(t, func(t *testing.T) store.Store { return storetest.New(t) })
}

func TestSQLiteMemory(t *testing.T) {
	storetest.Conformance(t, func(t *testing.T) store.Store {
		st, err := sqlstore.OpenSQLite(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	})
}

func TestSQLiteFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "virtdock.db")
	storetest.Open(t, path)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("database file mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestSQLiteReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "virtdock.db")
	st, err := sqlstore.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(ctx, "c", "x", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	st2 := storetest.Open(t, path) // schema already there: no migration error
	if b, err := st2.Get(ctx, "c", "x"); err != nil || string(b) != `{"a":1}` {
		t.Fatalf("after reopen: %s, %v", b, err)
	}
}

func TestNewerSchemaRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "virtdock.db")
	st, err := sqlstore.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE virtdock_schema SET version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := sqlstore.OpenSQLite(ctx, path); err == nil {
		t.Fatal("opened a database with a newer schema")
	}
}

// TestPostgres runs against a real server when VIRTDOCK_TEST_POSTGRES is
// a connection URL (e.g. postgres://postgres:pw@localhost:5432/postgres).
// Each subtest gets its own schema.
func TestPostgres(t *testing.T) {
	url := os.Getenv("VIRTDOCK_TEST_POSTGRES")
	if url == "" {
		t.Skip("set VIRTDOCK_TEST_POSTGRES to a postgres URL to run")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close() }()
	n := 0
	storetest.Conformance(t, func(t *testing.T) store.Store {
		n++
		schema := fmt.Sprintf("virtdock_test_%d_%d", os.Getpid(), n)
		if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE") })
		sep := "?"
		if containsQuery(url) {
			sep = "&"
		}
		st, err := sqlstore.OpenPostgres(ctx, url+sep+"search_path="+schema)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	})
}

func containsQuery(u string) bool {
	for _, c := range u {
		if c == '?' {
			return true
		}
	}
	return false
}
