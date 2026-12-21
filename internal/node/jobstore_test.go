package node

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func TestDescribeMigration(t *testing.T) {
	phase, d := describeMigration(hv.MigrateProgress{DiskDone: 1 << 30, DiskTotal: 4 << 30, Speed: 100 << 20})
	if phase != "disks" || d != "Copying disks: 1.0 GiB of 4.0 GiB at 100.0 MiB/s" {
		t.Errorf("disks: %s %q", phase, d)
	}
	phase, d = describeMigration(hv.MigrateProgress{MemPass: 1, MemRemaining: 2 << 30})
	if phase != "memory" || d != "Copying memory: 2.0 GiB left" {
		t.Errorf("memory: %s %q", phase, d)
	}
	_, d = describeMigration(hv.MigrateProgress{MemPass: 5, MemRemaining: 300 << 20, Speed: 100 << 20, DirtyRate: 95 << 20})
	if !strings.Contains(d, "pass 5") || !strings.Contains(d, "almost as fast") {
		t.Errorf("busy guest: %q", d)
	}
}

// waitSaved waits until the task history in the database has the job,
// finished.
func waitSaved(t *testing.T, m *Manager, id string) {
	t.Helper()
	waitFor(t, "job "+id+" to be saved", 5*time.Second, func() bool {
		r, err := store.GetJSON[jobRecord](context.Background(), m.db, store.Jobs, id)
		return err == nil && r.Status != "running"
	})
}

func TestJobHistoryPersists(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := storetest.New(t)
	m := NewManager(cfg, events.New(10), db)
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := m.RunJob("test", "Quick job", JobUser{Name: "alice"}, "", func(context.Context, *JobCtl) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job to finish", 5*time.Second, func() bool { return m.Jobs()[0].Status == "done" })
	waitFor(t, "the finished job to be saved", 5*time.Second, func() bool {
		r, err := store.GetJSON[jobRecord](ctx, db, store.Jobs, j.ID)
		return err == nil && r.Status == "done"
	})

	// A job recorded as running (an older virtdock saved those).
	running := Job{ID: "job-7", Kind: "migrate", Title: "Migrate x", Status: "running", Started: time.Now()}
	if err := store.PutJSON(ctx, db, store.Jobs, running.ID, running); err != nil {
		t.Fatal(err)
	}

	m2 := NewManager(cfg, events.New(10), db)
	if err := m2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	jobs := m2.Jobs()
	if len(jobs) != 2 || jobs[1].ID != j.ID || jobs[1].User != "alice" || jobs[1].Status != "done" {
		t.Fatalf("history after restart: %+v", jobs)
	}
	if jobs[0].Status != "failed" || !strings.Contains(jobs[0].Error, "interrupted") {
		t.Errorf("running job after restart: %+v", jobs[0])
	}
	next, err := m2.RunJob("test", "Next", JobUser{}, "", func(context.Context, *JobCtl) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == j.ID || next.ID == running.ID || !strings.HasPrefix(next.ID, "job-") {
		t.Errorf("new job id %s collides with the history", next.ID)
	}
	waitSaved(t, m2, next.ID)
}

func TestJobHistoryKeepsTheNewest(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	m := NewManager(cfg, events.New(10), storetest.New(t))
	for i := range maxJobs + 5 {
		m.saveJob(jobRecord{Job: Job{ID: fmt.Sprintf("job-%d", i+1), Status: "done"}}, true)
	}
	docs, err := m.db.List(context.Background(), store.Jobs)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != maxJobs || docs[0].ID != "job-6" {
		t.Fatalf("kept %d jobs, oldest %s", len(docs), docs[0].ID)
	}
}

func TestMigrationReportsProgress(t *testing.T) {
	if testing.Short() {
		t.Skip("the mock migration takes a few seconds")
	}
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.PollInterval = config.Duration{Duration: 200 * time.Millisecond}
	cfg.Nodes = []config.NodeConfig{
		{ID: "a", Name: "a", URI: "mock://progress-a"},
		{ID: "b", Name: "b", URI: "mock://progress-b"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := events.New(100)
	m := NewManager(cfg, bus, storetest.New(t))
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := m.Get("a")
	waitFor(t, "node a online with VMs", 10*time.Second, func() bool {
		return a.Summary().Status == StatusOnline && len(a.Domains()) > 0
	})
	var vm string
	for _, d := range a.Domains() {
		if d.State == "running" {
			vm = d.Name
		}
	}
	if vm == "" {
		t.Skip("no running mock VM")
	}

	var mu sync.Mutex
	phases := map[string]bool{}
	sub, unsub := bus.Subscribe()
	defer unsub()
	go func() {
		for ev := range sub {
			if j, ok := ev.Data.(Job); ok && j.Kind == "migrate" {
				mu.Lock()
				phases[j.Phase] = true
				mu.Unlock()
			}
		}
	}()
	job, err := m.Migrate("a", vm, MigrateRequest{Target: "b", Live: true, Persistent: true}, JobUser{})
	if err != nil {
		t.Fatal(err)
	}
	if job.Domain != vm || job.Target != "b" || job.Phase != "preparing" {
		t.Errorf("new job: %+v", job)
	}
	waitFor(t, "migration to finish", 15*time.Second, func() bool {
		for _, j := range m.Jobs() {
			if j.ID == job.ID {
				return j.Status != "running"
			}
		}
		return false
	})
	waitSaved(t, m, job.ID)
	mu.Lock()
	defer mu.Unlock()
	if !phases["memory"] || !phases["finishing"] {
		t.Errorf("phases seen: %v", phases)
	}
}
