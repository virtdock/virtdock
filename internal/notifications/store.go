// Package notifications keeps the problems that need someone's attention:
// a VM that didn't start at boot, a crashed VM, a failed task, a node that
// can't be reached. virtdock finds them itself (see internal/node) and shows
// them in the bell; plugins read them through the API. Dismissing one is
// shared by everyone, and it opens again if the problem happens again.
package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/store"
)

// Severities.
const (
	Warning = "warning"
	Error   = "error"
)

// States.
const (
	Open      = "open"
	Dismissed = "dismissed"
)

const (
	keepDismissed = 7 * 24 * time.Hour
	maxItems      = 500
	maxMessage    = 4000
)

// ErrNotFound: no notification with that ID.
var ErrNotFound = errors.New("no such notification")

// Subject is what a notification is about.
type Subject struct {
	Type string `json:"type"` // vm, pool, network, task, node
	Name string `json:"name"`
}

// Input is a problem as found, before it's merged into the list.
type Input struct {
	Kind     string
	Severity string
	Node     string
	Subject  Subject
	Title    string
	Message  string
	At       time.Time
}

// Notification is one entry in the bell.
type Notification struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Severity    string    `json:"severity"`
	Node        string    `json:"node,omitempty"`
	Subject     Subject   `json:"subject"`
	Title       string    `json:"title"`
	Message     string    `json:"message,omitempty"`
	FirstSeen   time.Time `json:"firstSeen"`
	LastSeen    time.Time `json:"lastSeen"`
	Count       int       `json:"count"`
	State       string    `json:"state"`
	DismissedBy string    `json:"dismissedBy,omitempty"`
	DismissedAt time.Time `json:"dismissedAt,omitzero"`
	// Rev counts the changes, so an instance never takes an older
	// version from another over a newer one it has.
	Rev int64 `json:"rev,omitempty"`
}

// Store is the list. It's kept in memory and every change is written to
// the database (one document per notification; journal cursors in their
// own collection). Changes are read, merged and written in one database
// transaction, so instances that share the database don't overwrite each
// other's; then they're sent to the other instances (Connect), which
// update their copy.
type Store struct {
	db    store.Store
	bus   *events.Bus
	now   func() time.Time
	peers *cluster.Cluster

	mu      sync.Mutex
	items   map[string]*Notification
	cursors map[string]string
}

type cursor struct {
	Cursor string `json:"cursor"`
}

// topicChanged carries a Notification another instance changed.
const topicChanged = "notification"

// New loads the list from st. bus may be nil; st too, for a list kept
// only in memory.
func New(st store.Store, bus *events.Bus, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	s := &Store{db: st, bus: bus, now: now, items: map[string]*Notification{}, cursors: map[string]string{}}
	s.reload()
	return s
}

// Connect keeps this list in step with the other instances in c. Call
// before c starts.
func (s *Store) Connect(c *cluster.Cluster) {
	s.peers = c
	c.Handle(topicChanged, func(m cluster.Message) {
		var n Notification
		if err := json.Unmarshal(m.Data, &n); err != nil || n.ID == "" {
			return
		}
		s.mu.Lock()
		cur, ok := s.items[n.ID]
		newer := !ok || n.Rev > cur.Rev
		if newer {
			s.items[n.ID] = &n
		}
		s.mu.Unlock()
		if newer && s.bus != nil {
			s.bus.PublishLocal("notification", n)
		}
	})
	c.Handle(cluster.TopicResync, func(cluster.Message) { go s.reload() })
}

// reload replaces the list in memory with the database's.
func (s *Store) reload() {
	if s.db == nil {
		return
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	items, err := store.ListJSON[*Notification](ctx, s.db, store.Notifications, func(id string, err error) {
		slog.Warn("skipping a notification that doesn't decode", "id", id, "err", err)
	})
	if err != nil {
		slog.Warn("notifications unreadable", "err", err)
		return
	}
	docs, err := s.db.List(ctx, store.Cursors)
	if err != nil {
		slog.Warn("journal cursors unreadable, reading journals from now on", "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = map[string]*Notification{}
	for _, n := range items {
		if n != nil && n.ID != "" {
			s.items[n.ID] = n
		}
	}
	for _, d := range docs {
		var c cursor
		if json.Unmarshal(d.Data, &c) == nil {
			s.cursors[d.ID] = c.Cursor
		}
	}
}

var numbersRe = regexp.MustCompile(`[0-9a-fA-F]{4,}|\d+`)

// identity is what makes two occurrences the same problem.
func identity(in Input) string {
	key := strings.Join([]string{in.Kind, in.Node, in.Subject.Type, in.Subject.Name}, "|")
	if in.Kind == "libvirt" { // uncurated messages: the text itself, minus numbers
		key += "|" + numbersRe.ReplaceAllString(in.Message, "#")
	}
	return key
}

// ID returns the ID a notification for in has.
func ID(in Input) string {
	sum := sha256.Sum256([]byte(identity(in)))
	return hex.EncodeToString(sum[:6])
}

// Raise records an occurrence: a new notification, one more of an open
// one, or a dismissed one opening again.
func (s *Store) Raise(in Input) Notification {
	if in.At.IsZero() {
		in.At = s.now()
	}
	if in.Severity == "" {
		in.Severity = Warning
	}
	if len(in.Message) > maxMessage {
		in.Message = in.Message[:maxMessage] + "…"
	}
	out, _ := s.change(ID(in), func(n *Notification) *Notification {
		switch {
		case n == nil:
			n = &Notification{ID: ID(in), FirstSeen: in.At, Count: 0, State: Open}
		case n.State == Dismissed:
			n.State, n.DismissedBy, n.DismissedAt = Open, "", time.Time{}
			n.FirstSeen, n.Count = in.At, 0
		}
		n.Kind, n.Severity, n.Node, n.Subject, n.Title, n.Message = in.Kind, in.Severity, in.Node, in.Subject, in.Title, in.Message
		n.LastSeen = in.At
		n.Count++
		return n
	})
	s.prune()
	return out
}

// Update changes an open notification's message without counting a new
// occurrence (e.g. "back since …" on an unreachable node). No-op otherwise.
func (s *Store) Update(id, message string) {
	s.change(id, func(n *Notification) *Notification {
		if n == nil || n.State != Open || n.Message == message {
			return nil
		}
		n.Message = message
		return n
	})
}

// change applies fn to the current notification id (nil if there's
// none) and stores what it returns; nil means no change. With a database
// it reads and writes there in one transaction, so concurrent changes by
// other instances aren't lost. It reports the result and whether it
// changed.
func (s *Store) change(id string, fn func(n *Notification) *Notification) (Notification, bool) {
	out, changed := s.changeLocked(id, fn)
	if changed {
		s.publish(out) // not under s.mu: it may wait on the network
	}
	return out, changed
}

func (s *Store) changeLocked(id string, fn func(n *Notification) *Notification) (Notification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next *Notification
	if s.db == nil {
		var cur *Notification
		if n, ok := s.items[id]; ok {
			c := *n
			cur = &c
		}
		if next = fn(cur); next != nil {
			next.Rev++
		}
	} else {
		ctx, cancel := store.Ctx()
		defer cancel()
		err := s.db.Tx(ctx, store.Notifications, func(tx store.Docs) error {
			cur, err := store.GetJSON[*Notification](ctx, tx, store.Notifications, id)
			if errors.Is(err, store.ErrNotFound) {
				cur, err = nil, nil
			}
			if err != nil {
				return err
			}
			if next = fn(cur); next == nil {
				return nil
			}
			next.Rev++
			return store.PutJSON(ctx, tx, store.Notifications, id, next)
		})
		if err != nil {
			// The list in memory stays right; the next change saves it.
			slog.Warn("saving a notification failed", "id", id, "err", err)
			if next == nil {
				return Notification{}, false
			}
		}
	}
	if next == nil {
		if n, ok := s.items[id]; ok {
			return *n, false
		}
		return Notification{}, false
	}
	s.items[id] = next
	return *next, true
}

// Get returns a notification by ID.
func (s *Store) Get(id string) (Notification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.items[id]
	if !ok {
		return Notification{}, false
	}
	return *n, true
}

// Dismiss closes a notification for everyone.
func (s *Store) Dismiss(id, by string) (Notification, error) {
	found := false
	out, _ := s.change(id, func(n *Notification) *Notification {
		if n == nil {
			return nil
		}
		found = true
		if n.State == Dismissed {
			return nil
		}
		n.State, n.DismissedBy, n.DismissedAt = Dismissed, by, s.now()
		return n
	})
	if !found {
		return Notification{}, ErrNotFound
	}
	return out, nil
}

// DismissAll closes every open notification and returns how many.
func (s *Store) DismissAll(by string) int {
	s.mu.Lock()
	var open []string
	for id, n := range s.items {
		if n.State == Open {
			open = append(open, id)
		}
	}
	s.mu.Unlock()
	slices.Sort(open)
	count := 0
	for _, id := range open {
		if _, err := s.Dismiss(id, by); err == nil {
			count++
		}
	}
	return count
}

// List returns open notifications first, then dismissed ones; each newest
// first.
func (s *Store) List() []Notification {
	s.prune()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Notification, 0, len(s.items))
	for _, n := range s.items {
		out = append(out, *n)
	}
	slices.SortFunc(out, func(a, b Notification) int {
		if (a.State == Open) != (b.State == Open) {
			if a.State == Open {
				return -1
			}
			return 1
		}
		return b.LastSeen.Compare(a.LastSeen)
	})
	return out
}

// Cursor returns the journal position read up to on a node. It's read
// from the database: the node may have been followed by another instance
// until now.
func (s *Store) Cursor(node string) string {
	if s.db != nil {
		ctx, cancel := store.Ctx()
		defer cancel()
		if c, err := store.GetJSON[cursor](ctx, s.db, store.Cursors, node); err == nil {
			s.mu.Lock()
			s.cursors[node] = c.Cursor
			s.mu.Unlock()
			return c.Cursor
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[node]
}

// SetCursor saves the journal position read up to on a node.
func (s *Store) SetCursor(node, c string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursors[node] == c {
		return
	}
	s.cursors[node] = c
	if s.db == nil {
		return
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	if err := store.PutJSON(ctx, s.db, store.Cursors, node, cursor{Cursor: c}); err != nil {
		slog.Warn("saving the journal cursor failed", "node", node, "err", err)
	}
}

// pruneLocked drops dismissed notifications older than a week, and the
// oldest dismissed ones beyond the cap. It returns the IDs it dropped.
func (s *Store) pruneLocked() []string {
	now := s.now()
	var gone []string
	for id, n := range s.items {
		if n.State == Dismissed && now.Sub(n.DismissedAt) > keepDismissed {
			delete(s.items, id)
			gone = append(gone, id)
		}
	}
	if len(s.items) <= maxItems {
		return gone
	}
	var old []*Notification
	for _, n := range s.items {
		if n.State == Dismissed {
			old = append(old, n)
		}
	}
	slices.SortFunc(old, func(a, b *Notification) int { return a.DismissedAt.Compare(b.DismissedAt) })
	for _, n := range old {
		if len(s.items) <= maxItems {
			break
		}
		delete(s.items, n.ID)
		gone = append(gone, n.ID)
	}
	return gone
}

// prune drops old dismissed notifications (pruneLocked), here and in
// the database. Every instance prunes by the same rule, so each removes
// them from its own list.
func (s *Store) prune() {
	s.mu.Lock()
	gone := s.pruneLocked()
	s.mu.Unlock()
	if s.db == nil || len(gone) == 0 {
		return
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	err := s.db.Tx(ctx, store.Notifications, func(tx store.Docs) error {
		for _, id := range gone {
			if err := tx.Delete(ctx, store.Notifications, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("deleting old notifications failed", "err", err)
	}
}

// publish tells this instance's browsers and the other instances.
func (s *Store) publish(n Notification) {
	if s.bus != nil {
		s.bus.PublishLocal("notification", n)
	}
	if s.peers != nil {
		s.peers.Send(topicChanged, n)
	}
}
