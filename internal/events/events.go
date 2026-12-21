// Package events is the bus that live updates travel on to the browsers
// (over SSE, see api.handleEvents), plus a ring buffer of recent activity
// log entries (virtdock actions, connection changes, libvirt lifecycle
// events).
//
// With several virtdock instances, a browser is connected to one of them
// but must see what happens on all of them. So there are two ways to
// publish:
//
//   - Publish: for this instance's browsers and, through the cluster
//     (Connect), every other instance's. Activity log entries, "this
//     changed, reload it" pings (placement, plugins, a domain).
//   - PublishLocal: for this instance's browsers only. Used for state each
//     instance keeps and announces itself, such as node summaries and
//     jobs: the owning instance tells the others with its own cluster
//     message, they update their copy and announce that locally.
package events

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
)

type Entry struct {
	ID      uint64    `json:"id,omitempty"`
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // debug, info, warn, error
	Node    string    `json:"node,omitempty"`
	Source  string    `json:"source"`
	Message string    `json:"message"`
}

// Message is one event for the browsers.
type Message struct {
	Topic string
	Data  any
	// JSON is Data encoded once for every subscriber (nil if encoding
	// failed: then subscribers encode Data themselves).
	JSON []byte
}

// topicEvents is the cluster topic events from other instances arrive on.
const topicEvents = "events"

// envelope is an event on its way to the other instances.
type envelope struct {
	Topic string          `json:"topic"`
	Data  json.RawMessage `json:"data"`
}

type Bus struct {
	mu    sync.Mutex
	ring  []Entry
	size  int
	next  uint64
	subs  map[chan Message]struct{}
	peers *cluster.Cluster // nil: a bus of this process only
}

func New(size int) *Bus {
	return &Bus{size: size, subs: map[chan Message]struct{}{}}
}

// Connect makes Publish reach the browsers of every instance in c, and
// delivers theirs here. Call before c starts.
func (b *Bus) Connect(c *cluster.Cluster) {
	b.mu.Lock()
	b.peers = c
	b.mu.Unlock()
	c.Handle(topicEvents, func(m cluster.Message) {
		var env envelope
		if err := json.Unmarshal(m.Data, &env); err != nil {
			slog.Warn("events: dropping an event from another instance", "from", m.From, "err", err)
			return
		}
		if env.Topic == "log" {
			var e Entry
			if err := json.Unmarshal(env.Data, &e); err != nil {
				return
			}
			b.log(e) // gets an ID of this instance's ring
			return
		}
		b.deliver(Message{Topic: env.Topic, Data: env.Data, JSON: env.Data})
	})
}

// Log records an activity entry and publishes it on the "log" topic, to
// every instance.
func (b *Bus) Log(level, node, source, msg string) {
	e := b.log(Entry{Time: time.Now(), Level: level, Node: node, Source: source, Message: msg})
	b.forward("log", e)
}

// log adds e to the ring with the next ID and tells this instance's
// subscribers. IDs are this instance's own: the UI keys on them.
func (b *Bus) log(e Entry) Entry {
	b.mu.Lock()
	b.next++
	e.ID = b.next
	b.ring = append(b.ring, e)
	if len(b.ring) > b.size {
		b.ring = b.ring[len(b.ring)-b.size:]
	}
	b.mu.Unlock()
	b.PublishLocal("log", e)
	return e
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

// Publish delivers a message to this instance's subscribers and every
// other instance's. Slow subscribers miss messages rather than blocking
// publishers.
func (b *Bus) Publish(topic string, data any) {
	b.PublishLocal(topic, data)
	b.forward(topic, data)
}

// forward sends an event to the other instances.
func (b *Bus) forward(topic string, data any) {
	b.mu.Lock()
	peers := b.peers
	b.mu.Unlock()
	if peers == nil || peers.Alone() {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		slog.Error("events: encoding an event failed", "topic", topic, "err", err)
		return
	}
	peers.Send(topicEvents, envelope{Topic: topic, Data: raw})
}

// PublishLocal delivers a message to this instance's subscribers only.
func (b *Bus) PublishLocal(topic string, data any) {
	b.mu.Lock()
	n := len(b.subs)
	b.mu.Unlock()
	if n == 0 {
		return // nobody to encode it for
	}
	m := Message{Topic: topic, Data: data}
	if raw, err := json.Marshal(data); err == nil {
		m.JSON = raw
	}
	b.deliver(m)
}

func (b *Bus) deliver(m Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- m:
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
