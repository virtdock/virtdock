package node

import (
	"context"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	end := time.Now().Add(d)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestMigrateShutOffVMWithDisks(t *testing.T) {
	if testing.Short() {
		t.Skip("the mock migration takes a few seconds")
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.PollInterval = config.Duration{Duration: 200 * time.Millisecond}
	cfg.Nodes = []config.NodeConfig{
		{ID: "a", Name: "a", URI: "mock://coldmove-a"},
		{ID: "b", Name: "b", URI: "mock://coldmove-b"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(cfg, events.New(100), storetest.New(t))
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := m.Get("a")
	b, _ := m.Get("b")
	waitFor(t, "both nodes online", 10*time.Second, func() bool {
		return a.Summary().Status == StatusOnline && b.Summary().Status == StatusOnline && len(a.Domains()) > 0
	})

	// Pick a VM on a, turn it off and give it autostart.
	vm := a.Domains()[0].Name
	drv, err := a.driver()
	if err != nil {
		t.Fatal(err)
	}
	if cur, _ := a.Domain(vm); cur.State != "shutoff" {
		if err := drv.DomainAction(ctx, vm, "forceoff"); err != nil {
			t.Fatal(err)
		}
	}
	ext, _ := hv.Ext(drv)
	if err := ext.SetAutostart(ctx, vm, true); err != nil {
		t.Fatal(err)
	}
	a.Refresh()
	waitFor(t, "source cache to show the VM off with autostart", 5*time.Second, func() bool {
		d, ok := a.Domain(vm)
		return ok && d.State == "shutoff" && d.Autostart
	})

	// Without a node target, a cold copy is refused.
	if _, err := m.Migrate("a", vm, MigrateRequest{DestURI: "mock://coldmove-b", CopyStorage: "all", Persistent: true}, JobUser{}); err == nil {
		t.Error("cold copy to a destination URI: expected an error")
	}

	job, err := m.Migrate("a", vm, MigrateRequest{Target: "b", CopyStorage: "all", Live: true, Persistent: true, UndefineSource: true}, JobUser{})
	if err != nil {
		t.Fatal(err)
	}
	if job.Title != "Move "+vm+" with its disks: a → b" {
		t.Errorf("title %q", job.Title)
	}
	waitFor(t, "the job to finish", 15*time.Second, func() bool {
		for _, j := range m.Jobs() {
			if j.ID == job.ID {
				if j.Status == "failed" {
					t.Fatalf("job failed: %s", j.Error)
				}
				return j.Status == "done"
			}
		}
		return false
	})
	waitFor(t, "the VM to show up shut off on b, with autostart", 5*time.Second, func() bool {
		d, ok := b.Domain(vm)
		return ok && d.State == "shutoff" && d.Autostart
	})
	if _, ok := a.Domain(vm); ok {
		t.Error("the VM is still on a")
	}
}
