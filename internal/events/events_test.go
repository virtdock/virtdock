package events_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/events"
)

// pair returns two buses connected through a cluster of two instances.
func pair(t *testing.T) (a, b *events.Bus) {
	t.Helper()
	hub := cluster.NewHub()
	var cs []*cluster.Cluster
	for _, id := range []string{"a", "b"} {
		c := cluster.New(hub.Backend(), cluster.Member{ID: id}, 300*time.Millisecond)
		bus := events.New(10)
		bus.Connect(c)
		if err := c.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Stop(context.Background()) })
		cs = append(cs, c)
		if a == nil {
			a = bus
		} else {
			b = bus
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for cs[0].Alone() || cs[1].Alone() {
		if time.Now().After(deadline) {
			t.Fatal("the instances don't see each other")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return a, b
}

func next(t *testing.T, ch <-chan events.Message) events.Message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return events.Message{}
	}
}

func TestPublishReachesOtherInstances(t *testing.T) {
	a, b := pair(t)
	ch, cancel := b.Subscribe()
	defer cancel()

	a.PublishLocal("node", map[string]string{"id": "kvm1"}) // b must not get this
	a.Publish("placement", map[string]int{"n": 1})
	m := next(t, ch)
	if m.Topic != "placement" || string(m.JSON) != `{"n":1}` {
		t.Fatalf("b got %s %s", m.Topic, m.JSON)
	}
}

func TestLogEntriesGetLocalIDs(t *testing.T) {
	a, b := pair(t)
	ch, cancel := b.Subscribe()
	defer cancel()
	b.Log("info", "", "virtdock", "b's own")
	a.Log("info", "kvm1", "virtdock", "from a")
	a.Log("warn", "kvm1", "virtdock", "from a again")
	var ids []uint64
	for range 3 {
		m := next(t, ch)
		var e events.Entry
		if err := json.Unmarshal(m.JSON, &e); err != nil || m.Topic != "log" {
			t.Fatalf("got %s %s", m.Topic, m.JSON)
		}
		ids = append(ids, e.ID)
	}
	if ids[0] != 1 || ids[1] != 2 || ids[2] != 3 {
		t.Errorf("IDs on b = %v, want 1 2 3 (b's own numbering)", ids)
	}
	recent := b.Recent(10)
	if len(recent) != 3 || recent[0].Message != "from a again" || recent[0].Node != "kvm1" {
		t.Errorf("b.Recent = %+v", recent)
	}
}

func TestSingleBusEncodesOnce(t *testing.T) {
	bus := events.New(10)
	ch, cancel := bus.Subscribe()
	defer cancel()
	bus.Publish("job", struct{ ID string }{"job-1"})
	if m := next(t, ch); string(m.JSON) != `{"ID":"job-1"}` {
		t.Errorf("JSON = %s", m.JSON)
	}
}
