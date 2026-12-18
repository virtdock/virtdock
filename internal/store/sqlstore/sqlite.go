package sqlstore

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/virtdock/virtdock/internal/store"
	_ "modernc.org/sqlite" // pure Go: virtdock is built with CGO_ENABLED=0
)

var sqlite = &dialect{
	name: "sqlite",
	migrations: [][]string{{
		`CREATE TABLE virtdock_docs (
			coll    TEXT    NOT NULL,
			id      TEXT    NOT NULL,
			seq     INTEGER NOT NULL,
			updated INTEGER NOT NULL,
			data    TEXT    NOT NULL,
			PRIMARY KEY (coll, id)
		)`,
		`CREATE INDEX virtdock_docs_seq ON virtdock_docs (coll, seq)`,
		`CREATE TABLE virtdock_samples (
			series TEXT    NOT NULL,
			res    INTEGER NOT NULL,
			t      INTEGER NOT NULL,
			n      INTEGER NOT NULL,
			data   TEXT    NOT NULL,
			PRIMARY KEY (series, res, t)
		)`,
		`CREATE INDEX virtdock_samples_age ON virtdock_samples (res, t)`,
	}},
	upsertDoc: `INSERT INTO virtdock_docs (coll, id, seq, updated, data) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (coll, id) DO UPDATE SET updated = excluded.updated, data = excluded.data`,
	upsertSample: `INSERT INTO virtdock_samples (series, res, t, n, data) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (series, res, t) DO UPDATE SET n = excluded.n, data = excluded.data`,
}

func init() {
	store.Register("sqlite", func(ctx context.Context, url string) (store.Store, error) { return OpenSQLite(ctx, url) })
}

// OpenSQLite opens (creating it if needed) a sqlite database file. path
// may be a plain path, sqlite://path, or ":memory:" for a database that
// lives as long as the Store (tests).
func OpenSQLite(ctx context.Context, path string) (*DB, error) {
	for _, p := range []string{"sqlite://", "sqlite3://", "file://", "file:"} {
		path = strings.TrimPrefix(path, p)
	}
	if path == "" {
		return nil, fmt.Errorf("sqlite: no database file given")
	}
	// Writers wait for each other instead of failing with "database is
	// locked"; WAL lets readers in other processes (virtdock migrate, a
	// backup) work alongside; transactions take the write lock up front.
	params := "?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_txlock=immediate"
	dsn := "file::memory:" + params
	if path != ":memory:" {
		if i := strings.IndexByte(path, '?'); i >= 0 {
			path = path[:i] // our parameters, not the caller's
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		// The database holds secrets (session key, SSH key): readable by
		// virtdock only, like the JSON files were.
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) // #nosec G304 -- the configured database file
		if err != nil {
			return nil, fmt.Errorf("sqlite: %w", err)
		}
		_ = f.Close()
		dsn = "file:" + path + params + "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: sqlite has one writer anyway, and this way there is
	// never a "database is locked" between virtdock's own goroutines (and
	// an in-memory database is the same database for every query).
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return open(ctx, sqlite, db)
}
