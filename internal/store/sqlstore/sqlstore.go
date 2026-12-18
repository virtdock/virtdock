// Package sqlstore implements store.Store on SQL databases: sqlite (the
// default, a file in the data directory) and postgres (for several
// virtdock instances, e.g. replicas in Kubernetes). Both share the schema
// and queries; a dialect holds what differs. MariaDB/MySQL fit the same
// mould (another dialect) when they're added.
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/store"
)

// dialect is what differs between SQL databases.
type dialect struct {
	name string
	// dollar: placeholders are $1, $2… instead of ?.
	dollar bool
	// migrations are the schema versions, oldest first; each is run in one
	// transaction and the schema version is its index + 1.
	migrations [][]string
	// lock takes a lock on name for the rest of the transaction, across
	// processes. nil: the database serialises writers itself (sqlite).
	lock func(ctx context.Context, tx *sql.Tx, name string) error
	// upsertDoc and upsertSample insert or replace a row; written with ?.
	upsertDoc, upsertSample string
}

// DB is a store.Store on a SQL database.
type DB struct {
	db *sql.DB
	d  *dialect

	seqMu sync.Mutex
	seq   int64
}

var _ store.Store = (*DB)(nil)

func open(ctx context.Context, d *dialect, db *sql.DB) (*DB, error) {
	s := &DB{db: db, d: d}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connecting to the %s database: %w", d.name, err)
	}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrate brings the schema up to date. Instances starting at the same
// time take turns (the lock), so each version runs once.
func (s *DB) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if s.d.lock != nil {
		if err := s.d.lock(ctx, tx, "schema"); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS virtdock_schema (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("creating the schema table: %w", err)
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM virtdock_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `INSERT INTO virtdock_schema (version) VALUES (0)`); err != nil {
			return err
		}
	case err != nil:
		return fmt.Errorf("reading the schema version: %w", err)
	}
	if version > len(s.d.migrations) {
		return fmt.Errorf("the database has schema version %d, newer than this virtdock knows (%d): it was used by a newer virtdock", version, len(s.d.migrations))
	}
	for v := version; v < len(s.d.migrations); v++ {
		for _, stmt := range s.d.migrations[v] {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("database schema version %d: %w", v+1, err)
			}
		}
	}
	if version < len(s.d.migrations) {
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE virtdock_schema SET version = ?`), len(s.d.migrations)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// q rewrites ? placeholders for the dialect.
func (s *DB) q(query string) string {
	if !s.d.dollar {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// nextSeq orders documents by when they were first stored. It's the
// time in nanoseconds, kept increasing within this process.
func (s *DB) nextSeq() int64 {
	s.seqMu.Lock()
	defer s.seqMu.Unlock()
	s.seq = max(s.seq+1, time.Now().UnixNano())
	return s.seq
}

// querier is what *sql.DB and *sql.Tx have in common.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// docs implements store.Docs on a querier.
type docs struct {
	s *DB
	q querier
}

func (d docs) Get(ctx context.Context, coll, id string) ([]byte, error) {
	var data []byte
	err := d.q.QueryRowContext(ctx, d.s.q(`SELECT data FROM virtdock_docs WHERE coll = ? AND id = ?`), coll, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return data, err
}

func (d docs) List(ctx context.Context, coll string) ([]store.Doc, error) {
	rows, err := d.q.QueryContext(ctx, d.s.q(`SELECT id, data FROM virtdock_docs WHERE coll = ? ORDER BY seq, id`), coll)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.Doc
	for rows.Next() {
		var doc store.Doc
		if err := rows.Scan(&doc.ID, &doc.Data); err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func (d docs) Put(ctx context.Context, coll, id string, data []byte) error {
	if !json.Valid(data) {
		return fmt.Errorf("%s/%s: not valid JSON", coll, id)
	}
	_, err := d.q.ExecContext(ctx, d.s.q(d.s.d.upsertDoc), coll, id, d.s.nextSeq(), time.Now().UnixMilli(), string(data))
	return err
}

func (d docs) Delete(ctx context.Context, coll, id string) error {
	_, err := d.q.ExecContext(ctx, d.s.q(`DELETE FROM virtdock_docs WHERE coll = ? AND id = ?`), coll, id)
	return err
}

func (s *DB) Get(ctx context.Context, coll, id string) ([]byte, error) {
	return docs{s, s.db}.Get(ctx, coll, id)
}

func (s *DB) List(ctx context.Context, coll string) ([]store.Doc, error) {
	return docs{s, s.db}.List(ctx, coll)
}

func (s *DB) Put(ctx context.Context, coll, id string, data []byte) error {
	return docs{s, s.db}.Put(ctx, coll, id, data)
}

func (s *DB) Delete(ctx context.Context, coll, id string) error {
	return docs{s, s.db}.Delete(ctx, coll, id)
}

func (s *DB) Tx(ctx context.Context, coll string, fn func(store.Docs) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if s.d.lock != nil {
		if err := s.d.lock(ctx, tx, "docs:"+coll); err != nil {
			return err
		}
	}
	if err := fn(docs{s, tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *DB) Collections(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT coll FROM virtdock_docs ORDER BY coll`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// sampleData is how a sample's values are stored.
type sampleData struct {
	V map[string]float64 `json:"v"`
}

func (s *DB) WriteSamples(ctx context.Context, samples []store.Sample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, s.q(s.d.upsertSample))
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, sm := range samples {
		b, err := json.Marshal(sampleData{V: sm.Values})
		if err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, sm.Series, int64(sm.Res/time.Second), sm.T, sm.N, string(b)); err != nil {
			return fmt.Errorf("writing samples of %s: %w", sm.Series, err)
		}
	}
	return tx.Commit()
}

func (s *DB) ReadSamples(ctx context.Context, series string, res time.Duration, from, to time.Time) ([]store.Sample, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT t, n, data FROM virtdock_samples WHERE series = ? AND res = ? AND t >= ? AND t < ? ORDER BY t`),
		series, int64(res/time.Second), from.UnixMilli(), to.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.Sample
	for rows.Next() {
		sm := store.Sample{Series: series, Res: res}
		var data []byte
		if err := rows.Scan(&sm.T, &sm.N, &data); err != nil {
			return nil, err
		}
		var sd sampleData
		if err := json.Unmarshal(data, &sd); err != nil {
			continue
		}
		sm.Values = sd.V
		out = append(out, sm)
	}
	return out, rows.Err()
}

func (s *DB) PruneSamples(ctx context.Context, res time.Duration, before time.Time) (int64, error) {
	r, err := s.db.ExecContext(ctx, s.q(`DELETE FROM virtdock_samples WHERE res = ? AND t < ?`), int64(res/time.Second), before.UnixMilli())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func (s *DB) ScanSamples(ctx context.Context, fn func(store.Sample) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT series, res, t, n, data FROM virtdock_samples ORDER BY series, res, t`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sm store.Sample
		var res int64
		var data []byte
		if err := rows.Scan(&sm.Series, &res, &sm.T, &sm.N, &data); err != nil {
			return err
		}
		var sd sampleData
		if err := json.Unmarshal(data, &sd); err != nil {
			continue
		}
		sm.Res, sm.Values = time.Duration(res)*time.Second, sd.V
		if err := fn(sm); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *DB) Driver() string                 { return s.d.name }
func (s *DB) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *DB) Close() error                   { return s.db.Close() }
