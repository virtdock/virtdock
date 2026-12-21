package notifications

import (
	"context"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

var t0 = time.Date(2026, 12, 12, 13, 1, 28, 0, time.UTC)

func autostart(at time.Time) Input {
	return Input{Kind: "vm-autostart", Severity: Error, Node: "virt2", Subject: Subject{"vm", "alpine"},
		Title: "VM alpine didn't start at boot", Message: "Cannot access storage file", At: at}
}

func newStore(t *testing.T, now *time.Time) (*Store, store.Store) {
	t.Helper()
	db := storetest.New(t)
	return New(db, nil, func() time.Time { return *now }), db
}

func TestRaiseMergesSameIdentity(t *testing.T) {
	now := t0
	s, _ := newStore(t, &now)
	s.Raise(autostart(t0))
	n := s.Raise(autostart(t0.Add(time.Minute)))
	if l := s.List(); len(l) != 1 {
		t.Fatalf("list %+v", l)
	}
	if n.Count != 2 || !n.FirstSeen.Equal(t0) || !n.LastSeen.Equal(t0.Add(time.Minute)) || n.State != Open {
		t.Fatalf("%+v", n)
	}
}

func TestRaiseReopensDismissed(t *testing.T) {
	now := t0
	s, _ := newStore(t, &now)
	first := s.Raise(autostart(t0))
	if _, err := s.Dismiss(first.ID, "Roger"); err != nil {
		t.Fatal(err)
	}
	again := s.Raise(autostart(t0.Add(24 * time.Hour)))
	if again.ID != first.ID || again.State != Open || again.Count != 1 || again.DismissedBy != "" || !again.FirstSeen.Equal(t0.Add(24*time.Hour)) {
		t.Fatalf("%+v", again)
	}
}

func TestIdentityIgnoresNumbersForGenericKinds(t *testing.T) {
	a := Input{Kind: "libvirt", Node: "n", Message: "error 42 at 0xdeadbeef"}
	b := Input{Kind: "libvirt", Node: "n", Message: "error 43 at 0xcafebabe"}
	if ID(a) != ID(b) {
		t.Error("numbers should not matter")
	}
	c := autostart(t0)
	d := autostart(t0)
	d.Message = "something else"
	if ID(c) != ID(d) {
		t.Error("curated kinds ignore the message")
	}
}

func TestPruneDropsDismissedAfter7Days(t *testing.T) {
	now := t0
	s, _ := newStore(t, &now)
	gone := s.Raise(autostart(t0))
	if _, err := s.Dismiss(gone.ID, "Roger"); err != nil {
		t.Fatal(err)
	}
	keep := s.Raise(Input{Kind: "vm-crashed", Node: "virt2", Subject: Subject{"vm", "web"}, At: t0})
	now = t0.Add(7*24*time.Hour + time.Second)
	l := s.List()
	if len(l) != 1 || l[0].ID != keep.ID {
		t.Fatalf("list %+v", l)
	}
}

func TestPersistsAndReloads(t *testing.T) {
	now := t0
	s, db := newStore(t, &now)
	n := s.Raise(autostart(t0))
	s.SetCursor("virt2", "c1")
	r := New(db, nil, func() time.Time { return now })
	got, ok := r.Get(n.ID)
	if !ok || got.Title != n.Title || r.Cursor("virt2") != "c1" {
		t.Fatalf("reloaded %+v cursor %q", got, r.Cursor("virt2"))
	}
}

func TestPublishesOnChange(t *testing.T) {
	bus := events.New(10)
	ch, cancel := bus.Subscribe()
	defer cancel()
	s := New(nil, bus, func() time.Time { return t0 })
	n := s.Raise(autostart(t0))
	if _, err := s.Dismiss(n.ID, "Roger"); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{Open, Dismissed} {
		select {
		case m := <-ch:
			if m.Topic != "notification" || m.Data.(Notification).State != want {
				t.Fatalf("message %d: %+v", i, m)
			}
		case <-time.After(time.Second):
			t.Fatalf("message %d missing", i)
		}
	}
}

func TestListOrder(t *testing.T) {
	now := t0
	s, _ := newStore(t, &now)
	old := s.Raise(Input{Kind: "a", Subject: Subject{"vm", "1"}, At: t0})
	newer := s.Raise(Input{Kind: "b", Subject: Subject{"vm", "2"}, At: t0.Add(time.Hour)})
	done := s.Raise(Input{Kind: "c", Subject: Subject{"vm", "3"}, At: t0.Add(2 * time.Hour)})
	if _, err := s.Dismiss(done.ID, "x"); err != nil {
		t.Fatal(err)
	}
	l := s.List()
	if l[0].ID != newer.ID || l[1].ID != old.ID || l[2].ID != done.ID {
		t.Fatalf("order %v %v %v", l[0].Kind, l[1].Kind, l[2].Kind)
	}
	if s.DismissAll("y") != 2 {
		t.Fatal("dismiss all")
	}
}

func TestPruneDeletesFromDatabase(t *testing.T) {
	now := t0
	s, db := newStore(t, &now)
	n := s.Raise(autostart(t0))
	if _, err := s.Dismiss(n.ID, "Roger"); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(keepDismissed + time.Hour)
	if l := s.List(); len(l) != 0 {
		t.Fatalf("not pruned: %+v", l)
	}
	if _, err := db.Get(context.Background(), store.Notifications, n.ID); err == nil {
		t.Fatal("pruned notification is still in the database")
	}
}

func TestInstancesShareTheList(t *testing.T) {
	hub := cluster.NewHub()
	db := storetest.New(t)
	var stores []*Store
	var cs []*cluster.Cluster
	for _, id := range []string{"one", "two"} {
		c := cluster.New(hub.Backend(), cluster.Member{ID: id}, 300*time.Millisecond)
		s := New(db, nil, time.Now)
		s.Connect(c)
		if err := c.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Stop(context.Background()) })
		stores, cs = append(stores, s), append(cs, c)
	}
	for cs[0].Alone() || cs[1].Alone() {
		time.Sleep(10 * time.Millisecond)
	}
	in := Input{Kind: "vm-crashed", Node: "kvm1", Subject: Subject{Type: "vm", Name: "web"}, Title: "VM web crashed"}
	// The same problem seen by both instances counts twice, not once.
	stores[0].Raise(in)
	stores[1].Raise(in)
	n, _ := stores[1].Get(ID(in))
	if n.Count != 2 {
		t.Fatalf("count after one raise on each instance = %d, want 2", n.Count)
	}
	eventually(t, "one sees the count of two", func() bool { n, _ := stores[0].Get(ID(in)); return n.Count == 2 })

	if _, err := stores[0].Dismiss(ID(in), "alice"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "two sees it dismissed", func() bool { n, _ := stores[1].Get(ID(in)); return n.State == Dismissed })
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
