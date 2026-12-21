package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// instance is one simulated virtdock in a cluster test.
type instance struct {
	m      *Manager
	c      *cluster.Cluster
	bus    *events.Bus
	cancel context.CancelFunc
}

// stop shuts the instance down the way main does: hand over, then leave.
func (in *instance) stop() {
	in.c.Drain(context.Background())
	in.m.Drain(time.Second, nil)
	in.cancel()
	in.c.Stop(context.Background())
}

// startInstance runs a manager as instance id of the cluster on hub, with
// the shared database db.
func startInstance(t *testing.T, hub *cluster.Hub, db store.Store, id string, nodes []config.NodeConfig) *instance {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.PollInterval = config.Duration{Duration: 200 * time.Millisecond}
	cfg.Nodes = nodes
	bus := events.New(100)
	c := cluster.New(hub.Backend(), cluster.Member{ID: id}, 300*time.Millisecond)
	bus.Connect(c)
	m := NewManager(cfg, bus, db)
	m.SetCluster(c)
	ctx, cancel := context.WithCancel(context.Background())
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	in := &instance{m: m, c: c, bus: bus, cancel: cancel}
	t.Cleanup(in.stop)
	return in
}

func mockNodes(prefix string, n int) []config.NodeConfig {
	var out []config.NodeConfig
	for i := range n {
		id := fmt.Sprintf("%s%d", prefix, i)
		out = append(out, config.NodeConfig{ID: id, Name: id, URI: "mock://" + id})
	}
	return out
}

// owners maps each node to the instances that poll it.
func owners(ins ...*instance) map[string][]string {
	out := map[string][]string{}
	for _, in := range ins {
		for _, s := range in.m.List() {
			n, err := in.m.Get(s.ID)
			if err == nil && n.isOwner() {
				out[s.ID] = append(out[s.ID], in.c.ID())
			}
		}
	}
	return out
}

func TestInstancesShareTheNodes(t *testing.T) {
	hub, db := cluster.NewHub(), storetest.New(t)
	nodes := mockNodes("share", 6)
	one := startInstance(t, hub, db, "one", nodes)
	two := startInstance(t, hub, db, "two", nodes)

	waitFor(t, "each node polled by exactly one instance, both busy", 10*time.Second, func() bool {
		o := owners(one, two)
		count := map[string]int{}
		for _, ids := range o {
			if len(ids) != 1 {
				return false
			}
			count[ids[0]]++
		}
		return len(o) == len(nodes) && count["one"] > 0 && count["two"] > 0
	})
	for _, in := range []*instance{one, two} {
		for _, nc := range nodes {
			n, _ := in.m.Get(nc.ID)
			waitFor(t, in.c.ID()+" sees "+nc.ID+" online with VMs and metrics", 10*time.Second, func() bool {
				s := n.Summary()
				return s.Status == StatusOnline && len(n.Domains()) > 0 && len(n.History(0)) >= 2
			})
		}
	}
	// A mirror's history keeps growing from the owner's polls.
	o := owners(one, two)
	var mirrored *Node
	for id, ids := range o {
		if ids[0] == "two" {
			mirrored, _ = one.m.Get(id)
		}
	}
	before := len(mirrored.History(0))
	waitFor(t, "more samples on the mirror", 5*time.Second, func() bool { return len(mirrored.History(0)) > before })
}

func TestNodeChangesReachOtherInstances(t *testing.T) {
	hub, db := cluster.NewHub(), storetest.New(t)
	one := startInstance(t, hub, db, "one", nil)
	two := startInstance(t, hub, db, "two", nil)
	waitFor(t, "the instances see each other", 5*time.Second, func() bool { return !one.c.Alone() && !two.c.Alone() })

	if _, err := one.m.Add(config.NodeConfig{ID: "added", Name: "Added", URI: "mock://added"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two has the new node", 5*time.Second, func() bool { _, err := two.m.Get("added"); return err == nil })
	waitFor(t, "two sees it online", 10*time.Second, func() bool {
		n, _ := two.m.Get("added")
		return n.Summary().Status == StatusOnline
	})

	if _, err := two.m.Update("added", config.NodeConfig{Name: "Renamed"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "one sees the new name", 5*time.Second, func() bool {
		n, err := one.m.Get("added")
		return err == nil && n.Name() == "Renamed"
	})

	if err := one.m.Remove("added"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two drops the node", 5*time.Second, func() bool { _, err := two.m.Get("added"); return err != nil })
}

func TestPlacementRulesReachOtherInstances(t *testing.T) {
	hub, db := cluster.NewHub(), storetest.New(t)
	one := startInstance(t, hub, db, "one", nil)
	two := startInstance(t, hub, db, "two", nil)
	waitFor(t, "the instances see each other", 5*time.Second, func() bool { return !one.c.Alone() })
	r, err := one.m.SavePlacementRule(PlacementRule{Name: "db", VMs: []string{"db1", "db2"}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two has the rule", 5*time.Second, func() bool {
		rs := two.m.PlacementRules()
		return len(rs) == 1 && rs[0].ID == r.ID
	})
	if err := two.m.DeletePlacementRule(r.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "one drops the rule", 5*time.Second, func() bool { return len(one.m.PlacementRules()) == 0 })
}

func TestJobsAcrossInstances(t *testing.T) {
	hub, db := cluster.NewHub(), storetest.New(t)
	one := startInstance(t, hub, db, "one", nil)
	two := startInstance(t, hub, db, "two", nil)
	waitFor(t, "the instances see each other", 5*time.Second, func() bool { return !one.c.Alone() && !two.c.Alone() })

	alice := JobUser{ID: "u-alice", Name: "alice"}
	j, err := one.m.RunJob("test", "Long job", alice, "", func(ctx context.Context, c *JobCtl) error {
		c.Report("working", "halfway", 50, 100)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	find := func(in *instance) (Job, bool) {
		for _, x := range in.m.Jobs() {
			if x.ID == j.ID {
				return x, true
			}
		}
		return Job{}, false
	}
	waitFor(t, "two lists the job with its progress", 5*time.Second, func() bool {
		x, ok := find(two)
		return ok && x.Status == "running" && x.Phase == "working" && x.Done == 50
	})
	if err := two.m.CancelJob(j.ID, "u-bob", false); !errors.Is(err, ErrNotYourJob) {
		t.Fatalf("someone else cancelled alice's job on another instance: %v", err)
	}
	if err := two.m.CancelJob(j.ID, alice.ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job is cancelled on both", 5*time.Second, func() bool {
		a, _ := find(one)
		b, _ := find(two)
		return a.Status == "failed" && a.Error == "cancelled" && b.Status == "failed" && b.Error == "cancelled"
	})
}

func TestNodesAndJobsSurviveAnInstance(t *testing.T) {
	hub, db := cluster.NewHub(), storetest.New(t)
	nodes := mockNodes("survive", 4)
	one := startInstance(t, hub, db, "one", nodes)
	two := startInstance(t, hub, db, "two", nodes)
	waitFor(t, "both own nodes", 10*time.Second, func() bool {
		count := map[string]int{}
		for _, ids := range owners(one, two) {
			count[ids[0]]++
		}
		return count["one"] > 0 && count["two"] > 0
	})
	// A job on two that won't end by itself.
	j, err := two.m.RunJob("test", "Stuck", JobUser{ID: "u"}, "", func(ctx context.Context, c *JobCtl) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "one lists two's job", 5*time.Second, func() bool {
		for _, x := range one.m.Jobs() {
			if x.ID == j.ID {
				return true
			}
		}
		return false
	})

	// two dies without finishing its job or giving anything up.
	two.cancel()
	two.c.Stop(context.Background())

	waitFor(t, "one polls every node", 10*time.Second, func() bool {
		o := owners(one)
		return len(o) == len(nodes)
	})
	if !one.c.IsLeader() {
		waitFor(t, "one leads", 5*time.Second, one.c.IsLeader)
	}
	// two gives up its nodes before its registration, so one can own
	// every node while it still counts two as alive. The reaper leaves
	// the jobs of live instances alone: wait until two is gone.
	waitFor(t, "one sees two gone", 5*time.Second, func() bool { return !one.c.Alive("two") })
	one.m.reapOnce() // what the leader's loop does every reapEvery
	var got Job
	for _, x := range one.m.Jobs() {
		if x.ID == j.ID {
			got = x
		}
	}
	if got.Status != "failed" || !strings.Contains(got.Error, "interrupted") {
		t.Fatalf("two's job after two died: %+v", got)
	}
}

func TestDrainWaitsForJobsAndRefusesNew(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	m := NewManager(cfg, events.New(10), storetest.New(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	j, err := m.RunJob("test", "Finishing", JobUser{}, "", func(ctx context.Context, c *JobCtl) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	drained := make(chan struct{})
	go func() {
		m.Drain(time.Minute, nil)
		close(drained)
	}()
	waitFor(t, "draining", time.Second, m.draining.Load)
	if _, err := m.RunJob("test", "New", JobUser{}, "", func(context.Context, *JobCtl) error { return nil }); !errors.Is(err, ErrDraining) {
		t.Fatalf("a new job while draining: %v", err)
	}
	select {
	case <-drained:
		t.Fatal("Drain returned while a job ran")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-drained
	if got := m.Jobs()[0]; got.ID != j.ID || got.Status != "done" {
		t.Errorf("job after draining: %+v", got)
	}
}
