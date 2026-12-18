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
}

// Store is the list. It's kept in memory and every change is written to
// the database (one document per notification; journal cursors in their
// own collection).
type Store struct {
	db  store.Store
	bus *events.Bus
	now func() time.Time

	mu      sync.Mutex
	items   map[string]*Notification
	cursors map[string]string
}

type cursor struct {
	Cursor string `json:"cursor"`
}

// New loads the list from st. bus may be nil; st too, for a list kept
// only in memory.
func New(st store.Store, bus *events.Bus, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	s := &Store{db: st, bus: bus, now: now, items: map[string]*Notification{}, cursors: map[string]string{}}
	if st == nil {
		return s
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	items, err := store.ListJSON[*Notification](ctx, st, store.Notifications, func(id string, err error) {
		slog.Warn("skipping a notification that doesn't decode", "id", id, "err", err)
	})
	if err != nil {
		slog.Warn("notifications unreadable, starting a new list", "err", err)
	}
	for _, n := range items {
		if n != nil && n.ID != "" {
			s.items[n.ID] = n
		}
	}
	docs, err := st.List(ctx, store.Cursors)
	if err != nil {
		slog.Warn("journal cursors unreadable, reading journals from now on", "err", err)
	}
	for _, d := range docs {
		var c cursor
		if json.Unmarshal(d.Data, &c) == nil {
			s.cursors[d.ID] = c.Cursor
		}
	}
	return s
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
	id := ID(in)
	s.mu.Lock()
	n, ok := s.items[id]
	switch {
	case !ok:
		n = &Notification{ID: id, FirstSeen: in.At, Count: 0, State: Open}
		s.items[id] = n
	case n.State == Dismissed:
		n.State, n.DismissedBy, n.DismissedAt = Open, "", time.Time{}
		n.FirstSeen, n.Count = in.At, 0
	}
	n.Kind, n.Severity, n.Node, n.Subject, n.Title, n.Message = in.Kind, in.Severity, in.Node, in.Subject, in.Title, in.Message
	n.LastSeen = in.At
	n.Count++
	out := *n
	s.saveLocked(append(s.pruneLocked(), id)...)
	s.mu.Unlock()
	s.publish(out)
	return out
}

// Update changes an open notification's message without counting a new
// occurrence (e.g. "back since …" on an unreachable node). No-op otherwise.
func (s *Store) Update(id, message string) {
	s.mu.Lock()
	n, ok := s.items[id]
	if !ok || n.State != Open || n.Message == message {
		s.mu.Unlock()
		return
	}
	n.Message = message
	out := *n
	s.saveLocked(id)
	s.mu.Unlock()
	s.publish(out)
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
	s.mu.Lock()
	n, ok := s.items[id]
	if !ok {
		s.mu.Unlock()
		return Notification{}, ErrNotFound
	}
	if n.State == Dismissed {
		out := *n
		s.mu.Unlock()
		return out, nil
	}
	n.State, n.DismissedBy, n.DismissedAt = Dismissed, by, s.now()
	out := *n
	s.saveLocked(id)
	s.mu.Unlock()
	s.publish(out)
	return out, nil
}

// DismissAll closes every open notification and returns how many.
func (s *Store) DismissAll(by string) int {
	s.mu.Lock()
	var changed []Notification
	now := s.now()
	for _, n := range s.items {
		if n.State == Open {
			n.State, n.DismissedBy, n.DismissedAt = Dismissed, by, now
			changed = append(changed, *n)
		}
	}
	ids := make([]string, len(changed))
	for i, n := range changed {
		ids[i] = n.ID
	}
	s.saveLocked(ids...)
	s.mu.Unlock()
	for _, n := range changed {
		s.publish(n)
	}
	return len(changed)
}

// List returns open notifications first, then dismissed ones; each newest
// first.
func (s *Store) List() []Notification {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveLocked(s.pruneLocked()...)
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

// Cursor returns the journal position read up to on a node.
func (s *Store) Cursor(node string) string {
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

// saveLocked writes the notifications with these IDs to the database, or
// deletes them there if they're gone. Errors are logged: the list in
// memory stays right, and the next change of a notification saves it.
func (s *Store) saveLocked(ids ...string) {
	if s.db == nil || len(ids) == 0 {
		return
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	err := s.db.Tx(ctx, store.Notifications, func(tx store.Docs) error {
		for _, id := range ids {
			n, ok := s.items[id]
			var err error
			if ok {
				err = store.PutJSON(ctx, tx, store.Notifications, id, n)
			} else {
				err = tx.Delete(ctx, store.Notifications, id)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("saving notifications failed", "err", err)
	}
}

func (s *Store) publish(n Notification) {
	if s.bus != nil {
		s.bus.Publish("notification", n)
	}
}
