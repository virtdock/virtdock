// Package events is an in-process pub/sub bus plus a ring buffer of recent
// activity log entries (virtdock actions, connection changes, libvirt
// lifecycle events). The HTTP layer streams it to browsers via SSE.
package events

import (
	"sync"
	"time"
)

type Entry struct {
	ID      uint64    `json:"id,omitempty"`
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // debug, info, warn, error
	Node    string    `json:"node,omitempty"`
	Source  string    `json:"source"`
	Message string    `json:"message"`
}

type Message struct {
	Topic string
	Data  any
}

type Bus struct {
	mu   sync.Mutex
	ring []Entry
	size int
	next uint64
	subs map[chan Message]struct{}
}

func New(size int) *Bus {
	return &Bus{size: size, subs: map[chan Message]struct{}{}}
}

// Log records an activity entry and publishes it on the "log" topic.
func (b *Bus) Log(level, node, source, msg string) {
	b.mu.Lock()
	b.next++
	e := Entry{ID: b.next, Time: time.Now(), Level: level, Node: node, Source: source, Message: msg}
	b.ring = append(b.ring, e)
	if len(b.ring) > b.size {
		b.ring = b.ring[len(b.ring)-b.size:]
	}
	b.mu.Unlock()
	b.Publish("log", e)
}

// Recent returns up to n entries, newest first.
func (b *Bus) Recent(n int) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.ring) {
		n = len(b.ring)
	}
	out := make([]Entry, 0, n)
	for i := len(b.ring) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, b.ring[i])
	}
	return out
}

// Publish delivers a message to all subscribers. Slow subscribers miss
// messages rather than blocking publishers.
func (b *Bus) Publish(topic string, data any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- Message{Topic: topic, Data: data}:
		default:
		}
	}
}

func (b *Bus) Subscribe() (<-chan Message, func()) {
	ch := make(chan Message, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}
