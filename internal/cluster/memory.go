package cluster

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// Hub is an in-memory backend shared by the instances of one process.
// virtdock uses it with a single instance (no database to share); tests
// join several to simulate a cluster without servers.
type Hub struct {
	now func() time.Time

	mu     sync.Mutex
	leases map[string]Lease
	subs   map[*subscriber]struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{now: time.Now, leases: map[string]Lease{}, subs: map[*subscriber]struct{}{}}
}

// Backend returns a handle for one instance. Each handle has its own
// subscriptions and can be closed on its own, like a connection.
func (h *Hub) Backend() Backend { return &memory{hub: h} }

// NewMemory is a backend for a single virtdock: nothing is shared.
func NewMemory() Backend { return NewHub().Backend() }

type memory struct {
	hub *Hub

	mu     sync.Mutex
	closed bool
	subs   []*subscriber
}

func (m *memory) Name() string { return "memory" }
func (m *memory) Shared() bool { return false }

func (m *memory) Publish(_ context.Context, msg Message) error {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return ErrClosed
	}
	msg.Data = slices.Clone(msg.Data) // the sender may reuse its buffer
	h := m.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		s.push(msg)
	}
	return nil
}

func (m *memory) Subscribe(fn func(Message)) func() {
	s := newSubscriber(fn)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		s.stop()
		return func() {}
	}
	m.subs = append(m.subs, s)
	m.mu.Unlock()
	m.hub.mu.Lock()
	m.hub.subs[s] = struct{}{}
	m.hub.mu.Unlock()
	return func() { m.unsubscribe(s) }
}

func (m *memory) unsubscribe(s *subscriber) {
	m.hub.mu.Lock()
	delete(m.hub.subs, s)
	m.hub.mu.Unlock()
	s.stop()
}

func (m *memory) Acquire(_ context.Context, name, holder, value string, ttl time.Duration) (bool, error) {
	h := m.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if cur, ok := h.leases[name]; ok && cur.Holder != holder && cur.Expires.After(now) {
		return false, nil
	}
	h.leases[name] = Lease{Name: name, Holder: holder, Value: value, Expires: now.Add(ttl)}
	return true, nil
}

func (m *memory) Release(_ context.Context, name, holder string) error {
	h := m.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if cur, ok := h.leases[name]; ok && cur.Holder == holder {
		delete(h.leases, name)
	}
	return nil
}

func (m *memory) List(_ context.Context, prefix string) ([]Lease, error) {
	h := m.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	var out []Lease
	for name, l := range h.leases {
		switch {
		case !l.Expires.After(now):
			delete(h.leases, name)
		case strings.HasPrefix(name, prefix):
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b Lease) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Close stops this handle's subscriptions. The hub and its leases stay,
// as a database would.
func (m *memory) Close() error {
	m.mu.Lock()
	subs := m.subs
	m.subs, m.closed = nil, true
	m.mu.Unlock()
	for _, s := range subs {
		m.unsubscribe(s)
	}
	return nil
}
