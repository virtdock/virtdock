package cluster_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
)

// ttl is short so the tests see expiries and rounds quickly.
const ttl = 300 * time.Millisecond

// start runs an instance on hub until the test ends.
func start(t *testing.T, hub *cluster.Hub, id string, setup func(c *cluster.Cluster)) *cluster.Cluster {
	t.Helper()
	b := hub.Backend()
	c := cluster.New(b, cluster.Member{ID: id, URL: "http://" + id}, ttl)
	if setup != nil {
		setup(c)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Stop(context.Background())
		_ = b.Close()
	})
	return c
}

// eventually polls cond until it holds or 5 s pass.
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

func TestSingleInstanceLeadsAtOnce(t *testing.T) {
	var led atomic.Bool
	c := start(t, cluster.NewHub(), "a", func(c *cluster.Cluster) {
		c.OnLeader(func(ctx context.Context) { led.Store(true); <-ctx.Done() })
	})
	if !c.IsLeader() || !c.Alone() {
		t.Fatalf("IsLeader %v, Alone %v right after Start; want both", c.IsLeader(), c.Alone())
	}
	eventually(t, "the leader's work runs", led.Load)
	if m, ok := c.Leader(); !ok || m.ID != "a" {
		t.Errorf("Leader() = %+v, %v", m, ok)
	}
}

func TestLeaderFailover(t *testing.T) {
	hub := cluster.NewHub()
	var mu sync.Mutex
	running := map[string]bool{} // instances whose leader work runs now
	overlap := false
	work := func(id string) func(c *cluster.Cluster) {
		return func(c *cluster.Cluster) {
			c.OnLeader(func(ctx context.Context) {
				mu.Lock()
				if len(running) > 0 {
					overlap = true
				}
				running[id] = true
				mu.Unlock()
				<-ctx.Done()
				mu.Lock()
				delete(running, id)
				mu.Unlock()
			})
		}
	}
	cs := map[string]*cluster.Cluster{}
	for _, id := range []string{"a", "b", "c"} {
		cs[id] = start(t, hub, id, work(id))
	}
	leaders := func() []string {
		var out []string
		for id, c := range cs {
			if c.IsLeader() {
				out = append(out, id)
			}
		}
		return out
	}
	if l := leaders(); len(l) != 1 {
		t.Fatalf("leaders = %v, want one", l)
	}
	first := leaders()[0]
	for _, c := range cs {
		eventually(t, "everyone knows the leader", func() bool { m, ok := c.Leader(); return ok && m.ID == first })
	}

	cs[first].Stop(context.Background())
	delete(cs, first)
	eventually(t, "another instance leads", func() bool { return len(leaders()) == 1 })
	second := leaders()[0]
	eventually(t, "the new leader's work runs", func() bool { mu.Lock(); defer mu.Unlock(); return running[second] })
	for _, c := range cs {
		eventually(t, "everyone knows the new leader", func() bool { m, ok := c.Leader(); return ok && m.ID == second })
	}
	mu.Lock()
	defer mu.Unlock()
	if overlap {
		t.Error("two instances ran the leader's work at the same time")
	}
}

func TestDrainHandsLeadershipOver(t *testing.T) {
	hub := cluster.NewHub()
	a := start(t, hub, "a", nil)
	b := start(t, hub, "b", nil)
	leader, other := a, b
	if b.IsLeader() {
		leader, other = b, a
	}
	leader.Drain(context.Background())
	if leader.IsLeader() {
		t.Fatal("a draining instance still leads")
	}
	eventually(t, "the other instance leads", other.IsLeader)
	// Still registered: its tasks belong to a live instance.
	if !other.Alive(leader.ID()) {
		t.Error("a draining instance isn't listed as alive")
	}
}

func TestSendReachesOthersOnly(t *testing.T) {
	hub := cluster.NewHub()
	got := map[string]chan string{"a": make(chan string, 10), "b": make(chan string, 10)}
	handler := func(id string) func(c *cluster.Cluster) {
		return func(c *cluster.Cluster) {
			c.Handle("greet", func(m cluster.Message) { got[id] <- m.From + ":" + string(m.Data) })
		}
	}
	a := start(t, hub, "a", handler("a"))
	start(t, hub, "b", handler("b"))
	eventually(t, "a sees b", func() bool { return !a.Alone() })
	a.Send("greet", "hi")
	select {
	case s := <-got["b"]:
		if s != `a:"hi"` {
			t.Errorf("b got %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("b didn't get the message")
	}
	select {
	case s := <-got["a"]:
		t.Errorf("the sender heard itself: %q", s)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestShardSpreadsKeysAndMovesThem(t *testing.T) {
	hub := cluster.NewHub()
	keys := make([]string, 30)
	for i := range keys {
		keys[i] = fmt.Sprintf("node%d", i)
	}
	type inst struct {
		c *cluster.Cluster
		s *cluster.Shard
	}
	var mu sync.Mutex
	owners := map[string]map[string]bool{} // key -> instances that think they own it
	insts := map[string]*inst{}
	for _, id := range []string{"a", "b", "c"} {
		in := &inst{}
		in.c = start(t, hub, id, func(c *cluster.Cluster) {
			in.s = c.NewShard("node/", func(key string, owned bool) {
				mu.Lock()
				defer mu.Unlock()
				if owners[key] == nil {
					owners[key] = map[string]bool{}
				}
				if owned {
					owners[key][id] = true
				} else {
					delete(owners[key], id)
				}
			})
		})
		insts[id] = in
	}
	for _, in := range insts {
		for _, k := range keys {
			in.s.Add(context.Background(), k)
		}
	}
	settled := func(ids ...string) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			for _, k := range keys {
				if len(owners[k]) > 1 {
					t.Fatalf("%s is owned by %v at once", k, owners[k])
				}
				if len(owners[k]) != 1 {
					return false
				}
			}
			for _, id := range ids {
				n := 0
				for _, k := range keys {
					if owners[k][id] {
						n++
					}
				}
				if n == 0 {
					return false
				}
			}
			return true
		}
	}
	eventually(t, "every key has one owner, every instance some", settled("a", "b", "c"))

	insts["b"].c.Drain(context.Background())
	eventually(t, "b's keys moved to a and c", func() bool {
		if !settled("a", "c")() {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		for _, k := range keys {
			if owners[k]["b"] {
				return false
			}
		}
		return true
	})
	for _, k := range keys {
		if insts["b"].s.Owns(k) {
			t.Errorf("draining b still owns %s", k)
		}
	}
}

func TestOwnerIsStable(t *testing.T) {
	// Adding an instance moves only the keys it takes over.
	hub := cluster.NewHub()
	a := start(t, hub, "a", nil)
	b := start(t, hub, "b", nil)
	eventually(t, "a sees b", func() bool { return len(a.Members()) == 2 })
	before := map[string]string{}
	for i := range 200 {
		k := fmt.Sprint(i)
		before[k] = a.Owner(k)
		if b.Owner(k) != before[k] {
			t.Fatalf("a and b disagree on %s's owner", k)
		}
	}
	start(t, hub, "c", nil)
	eventually(t, "a sees c", func() bool { return len(a.Members()) == 3 })
	moved := 0
	for k, was := range before {
		now := a.Owner(k)
		if now != was {
			moved++
			if now != "c" {
				t.Fatalf("%s moved from %s to %s, not to the new instance", k, was, now)
			}
		}
	}
	if moved < 30 || moved > 110 {
		t.Errorf("%d of 200 keys moved to the third instance, want about a third", moved)
	}
}
