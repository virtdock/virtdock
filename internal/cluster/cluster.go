// Package cluster lets several virtdock instances work as one: pods of a
// Kubernetes Deployment, or virtdock installed on a few Linux hosts that
// share a Postgres database. A single virtdock uses it too, with the
// in-memory backend, so there is one code path.
//
// It has two small building blocks, each with a backend per technology:
//
//   - A Broker carries Messages from one instance to all of them (itself
//     included). Delivery is best effort: a message sent while an instance
//     is disconnected is lost, so after a reconnect the backend delivers
//     TopicResync and everyone reloads what they cache.
//   - Leases are named, expiring claims ("leader", "node/kvm1"). Holding one
//     means "this is mine for now"; an instance that dies simply stops
//     renewing, and someone else takes over when it expires.
//
// Backends: memory (one process, also used by tests to simulate several
// instances), postgres (LISTEN/NOTIFY and a table) and valkey (pub/sub and
// keys with an expiry).
//
// On top of them, Cluster (instance.go) keeps the list of live instances,
// elects one leader for work that must run once (plugins, cleanup), and
// Shard (shard.go) spreads keys such as nodes over the instances.
package cluster

import (
	"context"
	"errors"
	"time"
)

// Message is something one instance tells all of them.
type Message struct {
	Topic string // what it is about, e.g. "node.state"
	From  string // ID of the sending instance
	Data  []byte // usually JSON
}

// TopicResync is delivered locally, never sent, when an instance may have
// missed messages (its broker connection dropped and came back). Whoever
// caches shared state reloads it from the database.
const TopicResync = "cluster.resync"

// Broker delivers messages to every instance.
type Broker interface {
	// Publish sends m to every subscribed instance, the sender included.
	Publish(ctx context.Context, m Message) error
	// Subscribe calls fn for each message, one at a time and in the order
	// they arrived, until stop is called or the broker is closed. fn must
	// not block for long: it holds up the messages behind it.
	Subscribe(fn func(Message)) (stop func())
}

// Lease is a named claim held by one instance until it expires.
type Lease struct {
	Name    string
	Holder  string    // instance ID
	Value   string    // what the holder wants others to know, e.g. its URL
	Expires time.Time // as the backend's clock sees it
}

// Leases is a set of named, expiring claims shared by all instances.
type Leases interface {
	// Acquire takes the lease for holder, or extends it if holder already
	// has it, for ttl. It returns false, without error, while someone else
	// holds it.
	Acquire(ctx context.Context, name, holder, value string, ttl time.Duration) (bool, error)
	// Release gives the lease up if holder has it.
	Release(ctx context.Context, name, holder string) error
	// List returns the leases whose names start with prefix and that
	// haven't expired, sorted by name.
	List(ctx context.Context, prefix string) ([]Lease, error)
}

// Backend is one technology's Broker and Leases.
type Backend interface {
	Broker
	Leases
	// Name is the driver's name: memory, postgres or valkey.
	Name() string
	// Shared reports whether other processes can join (false for memory).
	Shared() bool
	Close() error
}

// ErrClosed is returned after Close.
var ErrClosed = errors.New("cluster backend is closed")
