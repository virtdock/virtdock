// Package store is virtdock's database: the state that used to live in
// JSON files in the data directory (users, nodes added in the UI, task
// history, placement rules, notifications, secrets) and the long-term
// metric history behind the graphs.
//
// The interface is deliberately small and not tied to SQL, so that other
// databases (MariaDB, MongoDB…) can be added as drivers without touching
// the rest of virtdock:
//
//   - Documents: JSON records in named collections, addressed by ID and
//     listed in the order they were first stored.
//   - Samples: metric rollups (one row per series, resolution and time
//     bucket), written with upsert semantics so several virtdock instances
//     can write the same bucket without conflicts.
//
// Drivers live in internal/store/sqlstore (sqlite, postgres). Open picks
// one from the config.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is returned by Get for a missing document.
var ErrNotFound = errors.New("not found in the database")

// Collections virtdock uses.
const (
	Users         = "users"           // auth: users who signed in, with role and epoch
	Nodes         = "nodes"           // nodes added in the UI
	Jobs          = "jobs"            // finished tasks
	Placement     = "placement"       // placement rules
	Notifications = "notifications"   // the bell
	Cursors       = "journal_cursors" // per node: journal position read up to
	Secrets       = "secrets"         // session key, virtdock's SSH key
	HostKeys      = "host_keys"       // known_hosts lines virtdock trusted itself
	Plugins       = "plugins"         // runtime plugins: installed version, enabled
	// Each runtime plugin's own data (the storage API) is in a collection
	// of its own, plugin_data/<id>; see plugin.DataCollection.
	Meta = "meta" // bookkeeping, e.g. the legacy import
)

// Doc is one stored document.
type Doc struct {
	ID   string
	Data []byte // JSON
}

// Docs reads and writes documents.
type Docs interface {
	// Get returns a document's JSON, or ErrNotFound.
	Get(ctx context.Context, coll, id string) ([]byte, error)
	// List returns every document of a collection, in the order they were
	// first stored (replacing one keeps its place).
	List(ctx context.Context, coll string) ([]Doc, error)
	// Put stores a document, replacing one with the same ID.
	Put(ctx context.Context, coll, id string, data []byte) error
	// Delete removes a document; a missing one is not an error.
	Delete(ctx context.Context, coll, id string) error
}

// Sample is a metric rollup: the average of N measurements of a series
// within [T, T+Res).
type Sample struct {
	Series string             // e.g. "node/pve1", "vm/<uuid>"
	Res    time.Duration      // bucket size: Minute or Hour
	T      int64              // bucket start, unix milliseconds
	N      int                // measurements averaged
	Values map[string]float64 // metric name → average
}

// Resolutions of stored samples.
const (
	Minute = time.Minute
	Hour   = time.Hour
)

// Samples is the metric history.
type Samples interface {
	// WriteSamples stores samples, replacing any with the same series,
	// resolution and bucket.
	WriteSamples(ctx context.Context, s []Sample) error
	// ReadSamples returns a series' samples of one resolution with
	// from <= T < to, oldest first.
	ReadSamples(ctx context.Context, series string, res time.Duration, from, to time.Time) ([]Sample, error)
	// PruneSamples deletes samples of one resolution older than before.
	PruneSamples(ctx context.Context, res time.Duration, before time.Time) (int64, error)
}

// Store is a database.
type Store interface {
	Docs
	Samples
	// Tx runs fn in a transaction. Transactions on the same collection
	// never overlap, also across virtdock instances sharing the database,
	// so fn can check and change several documents (e.g. "the last admin")
	// safely. fn must use the Docs it gets, not the Store: on sqlite the
	// Store waits for the transaction to end.
	Tx(ctx context.Context, coll string, fn func(Docs) error) error
	// Collections names the collections that have documents.
	Collections(ctx context.Context) ([]string, error)
	// ScanSamples calls fn for every stored sample (for copying a
	// database).
	ScanSamples(ctx context.Context, fn func(Sample) error) error
	// Driver is the driver's name, e.g. "sqlite".
	Driver() string
	// Ping checks the connection (for health checks).
	Ping(ctx context.Context) error
	Close() error
}

// GetJSON reads a document into a T.
func GetJSON[T any](ctx context.Context, d Docs, coll, id string) (T, error) {
	var v T
	b, err := d.Get(ctx, coll, id)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("%s/%s: %w", coll, id, err)
	}
	return v, nil
}

// PutJSON stores v as a document.
func PutJSON(ctx context.Context, d Docs, coll, id string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return d.Put(ctx, coll, id, b)
}

// ListJSON reads a whole collection, in stored order. A document that
// doesn't decode is reported through bad (if set) and skipped, so one
// broken record doesn't lose the others.
func ListJSON[T any](ctx context.Context, d Docs, coll string, bad func(id string, err error)) ([]T, error) {
	docs, err := d.List(ctx, coll)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(docs))
	for _, doc := range docs {
		var v T
		if err := json.Unmarshal(doc.Data, &v); err != nil {
			if bad != nil {
				bad(doc.ID, err)
			}
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// Timeout is how long one store call from a request or background loop
// may take.
const Timeout = 10 * time.Second

// Ctx returns a context for a store call made where no context is at hand.
func Ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), Timeout)
}
