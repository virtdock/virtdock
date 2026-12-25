// Package pgcluster is the cluster backend on Postgres, so instances that
// share a Postgres database need nothing else to work together.
//
//   - Messages travel with LISTEN/NOTIFY on the channel "virtdock". A
//     notification carries at most 8000 bytes, so bigger messages are
//     compressed, and if that isn't enough stored in virtdock_messages
//     with only their row ID in the notification.
//   - Leases are rows in virtdock_leases; the database's clock decides
//     when they expire, so the instances' clocks don't have to agree.
package pgcluster

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/virtdock/virtdock/internal/cluster"
)

const (
	channel = "virtdock"
	// maxPayload is what fits in a notification (8000 bytes), with room
	// to spare.
	maxPayload = 7900
	// maxMessage bounds a message once unpacked, far above any real one,
	// so a corrupt or hostile row can't use up the memory.
	maxMessage = 64 << 20
)

var errTooBig = fmt.Errorf("message is larger than %d MiB", maxMessage>>20)

// Payload kinds: the first byte of a notification.
const (
	kindPlain = 'p' // the encoded message as is
	kindGzip  = 'z' // gzip, then base64 (payloads must be text)
	kindRef   = 'r' // a row ID in virtdock_messages
)

// sweepEvery is how often old messages and leases are deleted.
const sweepEvery = time.Minute

var schema = []string{
	`CREATE TABLE IF NOT EXISTS virtdock_leases (
		name    TEXT PRIMARY KEY,
		holder  TEXT NOT NULL,
		value   TEXT NOT NULL DEFAULT '',
		expires TIMESTAMPTZ NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS virtdock_messages (
		id   BIGSERIAL PRIMARY KEY,
		at   TIMESTAMPTZ NOT NULL DEFAULT now(),
		body BYTEA NOT NULL
	)`,
}

// Backend is a cluster.Backend on Postgres.
type Backend struct {
	pool   *pgxpool.Pool
	fanout cluster.Fanout

	cancel context.CancelFunc
	done   chan struct{}

	sweepMu   sync.Mutex
	lastSweep time.Time
}

var _ cluster.Backend = (*Backend)(nil)

// Open connects to the database at url (as the store's postgres driver
// takes it), creates the tables it needs and starts listening.
func Open(ctx context.Context, url string) (*Backend, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := createSchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	b := &Backend{pool: pool, done: make(chan struct{})}
	// The first LISTEN is set up before Open returns, so nothing sent
	// after it is missed.
	conn, err := b.listen(ctx)
	if err != nil {
		pool.Close()
		return nil, err
	}
	// Receiving lasts until Close, not until ctx (which only bounds Open).
	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.cancel = cancel
	go b.receive(lctx, conn) // #nosec G118 -- runs until Close (b.cancel), past Open's ctx on purpose
	return b, nil
}

func createSchema(ctx context.Context, pool *pgxpool.Pool) error {
	// Instances starting together would race on CREATE TABLE IF NOT
	// EXISTS; they take turns.
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('virtdock:cluster-schema'))`); err != nil {
			return err
		}
		for _, stmt := range schema {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("creating the cluster tables: %w", err)
			}
		}
		return nil
	})
}

func (b *Backend) Name() string { return "postgres" }
func (b *Backend) Shared() bool { return true }

// listen opens the connection that receives notifications. It's not from
// the pool: it's busy waiting for the rest of its life.
func (b *Backend) listen(ctx context.Context) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, b.pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		_ = conn.Close(ctx)
		return nil, err
	}
	return conn, nil
}

// receive delivers notifications until ctx ends, reconnecting when the
// connection drops (and then telling everyone to resync).
func (b *Backend) receive(ctx context.Context, conn *pgx.Conn) {
	defer close(b.done)
	backoff := time.Second
	for {
		for conn != nil {
			n, err := conn.WaitForNotification(ctx)
			if err != nil {
				_ = conn.Close(context.Background())
				conn = nil
				if ctx.Err() != nil {
					return
				}
				slog.Warn("cluster: lost the postgres connection for messages; reconnecting", "err", err)
				break
			}
			backoff = time.Second
			m, err := b.decode(ctx, n.Payload)
			if err != nil {
				slog.Warn("cluster: dropping a message", "err", err)
				continue
			}
			b.fanout.Deliver(m)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 30*time.Second)
		c, err := b.listen(ctx)
		if err != nil {
			slog.Warn("cluster: reconnecting to postgres failed", "err", err)
			continue
		}
		conn = c
		b.fanout.Deliver(cluster.Message{Topic: cluster.TopicResync})
	}
}

// Publish sends m as a notification on the channel.
func (b *Backend) Publish(ctx context.Context, m cluster.Message) error {
	payload, err := b.encode(ctx, m)
	if err != nil {
		return err
	}
	_, err = b.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, channel, payload)
	return err
}

func (b *Backend) encode(ctx context.Context, m cluster.Message) (string, error) {
	raw := cluster.Encode(m)
	if len(raw) > maxMessage {
		return "", errTooBig // the receivers would drop it
	}
	if len(raw)+1 <= maxPayload && utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) {
		return string(kindPlain) + string(raw), nil
	}
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	if enc := base64.StdEncoding.EncodedLen(zb.Len()); enc+1 <= maxPayload {
		return string(kindGzip) + base64.StdEncoding.EncodeToString(zb.Bytes()), nil
	}
	var id int64
	if err := b.pool.QueryRow(ctx, `INSERT INTO virtdock_messages (body) VALUES ($1) RETURNING id`, zb.Bytes()).Scan(&id); err != nil {
		return "", err
	}
	b.sweep(ctx)
	return string(kindRef) + strconv.FormatInt(id, 10), nil
}

func (b *Backend) decode(ctx context.Context, payload string) (cluster.Message, error) {
	if payload == "" {
		return cluster.Message{}, errors.New("empty notification")
	}
	body := payload[1:]
	switch payload[0] {
	case kindPlain:
		return cluster.Decode([]byte(body))
	case kindGzip:
		z, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return cluster.Message{}, err
		}
		return gunzip(z)
	case kindRef:
		id, err := strconv.ParseInt(body, 10, 64)
		if err != nil {
			return cluster.Message{}, err
		}
		var z []byte
		qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := b.pool.QueryRow(qctx, `SELECT body FROM virtdock_messages WHERE id = $1`, id).Scan(&z); err != nil {
			return cluster.Message{}, fmt.Errorf("reading message %d: %w", id, err)
		}
		return gunzip(z)
	}
	return cluster.Message{}, fmt.Errorf("unknown notification kind %q", payload[0])
}

func gunzip(z []byte) (cluster.Message, error) {
	zr, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return cluster.Message{}, err
	}
	// One byte more than allowed tells "too big" from "just fits".
	raw, err := io.ReadAll(io.LimitReader(zr, maxMessage+1))
	if err != nil {
		return cluster.Message{}, err
	}
	if len(raw) > maxMessage {
		return cluster.Message{}, errTooBig
	}
	return cluster.Decode(raw)
}

func (b *Backend) Subscribe(fn func(cluster.Message)) func() { return b.fanout.Subscribe(fn) }

// Acquire inserts the lease, or takes it over if it's the holder's or has
// expired; RETURNING says whether the row is now holder's.
func (b *Backend) Acquire(ctx context.Context, name, holder, value string, ttl time.Duration) (bool, error) {
	rows, err := b.pool.Query(ctx, `
		INSERT INTO virtdock_leases (name, holder, value, expires)
		VALUES ($1, $2, $3, now() + $4 * interval '1 millisecond')
		ON CONFLICT (name) DO UPDATE
			SET holder = excluded.holder, value = excluded.value, expires = excluded.expires
			WHERE virtdock_leases.holder = excluded.holder OR virtdock_leases.expires <= now()
		RETURNING holder`, name, holder, value, ttl.Milliseconds())
	if err != nil {
		return false, err
	}
	defer rows.Close()
	got := rows.Next()
	return got, rows.Err()
}

func (b *Backend) Release(ctx context.Context, name, holder string) error {
	_, err := b.pool.Exec(ctx, `DELETE FROM virtdock_leases WHERE name = $1 AND holder = $2`, name, holder)
	return err
}

func (b *Backend) List(ctx context.Context, prefix string) ([]cluster.Lease, error) {
	b.sweep(ctx)
	rows, err := b.pool.Query(ctx, `
		SELECT name, holder, value, expires FROM virtdock_leases
		WHERE starts_with(name, $1) AND expires > now() ORDER BY name`, prefix)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (cluster.Lease, error) {
		var l cluster.Lease
		err := r.Scan(&l.Name, &l.Holder, &l.Value, &l.Expires)
		return l, err
	})
}

// sweep deletes messages everyone has read by now and leases that expired
// long ago (instances that stopped), at most once a minute.
func (b *Backend) sweep(ctx context.Context) {
	b.sweepMu.Lock()
	if time.Since(b.lastSweep) < sweepEvery {
		b.sweepMu.Unlock()
		return
	}
	b.lastSweep = time.Now()
	b.sweepMu.Unlock()
	for _, q := range []string{
		`DELETE FROM virtdock_messages WHERE at < now() - interval '5 minutes'`,
		`DELETE FROM virtdock_leases WHERE expires < now() - interval '1 hour'`,
	} {
		if _, err := b.pool.Exec(ctx, q); err != nil {
			slog.Debug("cluster: sweeping old rows failed", "err", err)
		}
	}
}

// Close stops listening and closes the connections.
func (b *Backend) Close() error {
	b.cancel()
	<-b.done
	b.fanout.Close()
	b.pool.Close()
	return nil
}
