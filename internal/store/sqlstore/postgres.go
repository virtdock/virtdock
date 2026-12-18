package sqlstore

import (
	"context"
	"database/sql"
	"fmt"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/virtdock/virtdock/internal/store"
)

var postgres = &dialect{
	name:   "postgres",
	dollar: true,
	migrations: [][]string{{
		`CREATE TABLE virtdock_docs (
			coll    TEXT   NOT NULL,
			id      TEXT   NOT NULL,
			seq     BIGINT NOT NULL,
			updated BIGINT NOT NULL,
			data    JSONB  NOT NULL,
			PRIMARY KEY (coll, id)
		)`,
		`CREATE INDEX virtdock_docs_seq ON virtdock_docs (coll, seq)`,
		`CREATE TABLE virtdock_samples (
			series TEXT    NOT NULL,
			res    INTEGER NOT NULL,
			t      BIGINT  NOT NULL,
			n      INTEGER NOT NULL,
			data   JSONB   NOT NULL,
			PRIMARY KEY (series, res, t)
		)`,
		`CREATE INDEX virtdock_samples_age ON virtdock_samples (res, t)`,
	}},
	// Advisory locks are released when the transaction ends. The key is a
	// hash of the name, namespaced so other applications sharing the
	// database don't collide with virtdock's.
	lock: func(ctx context.Context, tx *sql.Tx, name string) error {
		_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "virtdock:"+name)
		if err != nil {
			return fmt.Errorf("postgres lock %s: %w", name, err)
		}
		return nil
	},
	upsertDoc: `INSERT INTO virtdock_docs (coll, id, seq, updated, data) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (coll, id) DO UPDATE SET updated = excluded.updated, data = excluded.data`,
	upsertSample: `INSERT INTO virtdock_samples (series, res, t, n, data) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (series, res, t) DO UPDATE SET n = excluded.n, data = excluded.data`,
}

func init() {
	store.Register("postgres", func(ctx context.Context, url string) (store.Store, error) { return OpenPostgres(ctx, url) })
}

// OpenPostgres connects to postgres. url is a postgres:// URL or a
// key=value connection string, as libpq takes them; the usual PG*
// environment variables (PGPASSWORD…) fill in what it leaves out.
func OpenPostgres(ctx context.Context, url string) (*DB, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(4)
	return open(ctx, postgres, db)
}
