package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func TestUpdateNode(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Nodes = []config.NodeConfig{{ID: "fixed", Name: "fixed", URI: "mock://fixed"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(cfg, events.New(100), storetest.New(t))
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Add(config.NodeConfig{Name: "virt2", URI: "mock://virt2"}); err != nil {
		t.Fatal(err)
	}
	n, _ := m.Get("virt2")
	waitFor(t, "online", 10*time.Second, func() bool { return n.Summary().Status == StatusOnline })

	// Rename in place: same node, same ID, still connected.
	off := false
	sum, err := m.Update("virt2", config.NodeConfig{Name: " Rack 2 ", Description: "the big one", URI: "mock://virt2", AutostartRetry: &off})
	if err != nil {
		t.Fatal(err)
	}
	if sum.ID != "virt2" || sum.Name != "Rack 2" || sum.Description != "the big one" || sum.Status != StatusOnline {
		t.Fatalf("%+v", sum)
	}
	if same, _ := m.Get("virt2"); same != n || n.autostartRetryOn() {
		t.Error("a rename replaced the node, or the autostart setting didn't change")
	}
	if saved, err := store.GetJSON[config.NodeConfig](ctx, m.db, store.Nodes, "virt2"); err != nil || saved.Name != "Rack 2" {
		t.Errorf("not saved: %+v %v", saved, err)
	}

	if _, err := m.Update("virt2", config.NodeConfig{Name: "FIXED", URI: "mock://virt2"}); err == nil {
		t.Error("two nodes with one name")
	}
	if _, err := m.Update("fixed", config.NodeConfig{Name: "x", URI: "mock://fixed"}); err == nil {
		t.Error("changed a node from the config file")
	}
	if _, err := m.Update("nope", config.NodeConfig{Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown node: %v", err)
	}

	// A new address reconnects, keeping the ID and the metric history.
	waitFor(t, "history", 10*time.Second, func() bool { return len(n.History(0)) > 0 })
	hist := len(n.History(0))
	if _, err := m.Update("virt2", config.NodeConfig{Name: "Rack 2", URI: "mock://other"}); err != nil {
		t.Fatal(err)
	}
	n2, _ := m.Get("virt2")
	if n2 == n || n2.Config().URI != "mock://other" || len(n2.History(0)) < hist {
		t.Fatalf("reconnect: same=%v uri=%s history %d < %d", n2 == n, n2.Config().URI, len(n2.History(0)), hist)
	}
	waitFor(t, "online again", 10*time.Second, func() bool { return n2.Summary().Status == StatusOnline })
	if l := m.List(); len(l) != 2 || l[1].ID != "virt2" {
		t.Errorf("order changed: %+v", l)
	}

	// Not while a migration on it runs.
	m.jobsMu.Lock()
	m.jobs = append(m.jobs, &Job{ID: "j1", Title: "Migrate web: fixed → Rack 2", Node: "fixed", Target: "virt2", Status: "running"})
	m.jobsMu.Unlock()
	if _, err := m.Update("virt2", config.NodeConfig{Name: "Rack 2", URI: "mock://third"}); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "Migrate web") {
		t.Errorf("reconnect during a migration: %v", err)
	}
	if _, err := m.Update("virt2", config.NodeConfig{Name: "Rack two", URI: "mock://other"}); err != nil {
		t.Errorf("a rename during a migration: %v", err)
	}
}
