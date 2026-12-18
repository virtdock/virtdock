package node

import (
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store"
)

// Finished jobs are kept in the database (collection jobs), so the task
// history survives a restart. Running jobs are not: they belong to the
// virtdock instance that runs them.

// loadJobs reads the task history. Jobs recorded as running (by an older
// virtdock) are marked as interrupted.
func (m *Manager) loadJobs() {
	ctx, cancel := store.Ctx()
	defer cancel()
	jobs, err := store.ListJSON[*Job](ctx, m.db, store.Jobs, func(id string, err error) {
		slog.Warn("skipping a task that doesn't decode", "job", id, "err", err)
	})
	if err != nil {
		slog.Warn("task history unreadable, starting a new one", "err", err)
		return
	}
	sort.SliceStable(jobs, func(i, k int) bool { return jobs[i].Started.Before(jobs[k].Started) })
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	for _, j := range jobs {
		if j.Status == "running" {
			j.Status, j.Error = "failed", "interrupted: virtdock stopped while it ran"
			if j.Finished.IsZero() {
				j.Finished = j.Started
			}
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(j.ID, "job-")); err == nil && n > m.jobSeq {
			m.jobSeq = n
		}
	}
	if len(jobs) > maxJobs {
		jobs = jobs[len(jobs)-maxJobs:]
	}
	m.jobs = append(jobs, m.jobs...)
}

// saveJob records a finished job and drops the oldest ones beyond
// maxJobs; errors are only logged, the history is a convenience.
func (m *Manager) saveJob(j Job) {
	ctx, cancel := store.Ctx()
	defer cancel()
	err := m.db.Tx(ctx, store.Jobs, func(tx store.Docs) error {
		if err := store.PutJSON(ctx, tx, store.Jobs, j.ID, j); err != nil {
			return err
		}
		docs, err := tx.List(ctx, store.Jobs)
		if err != nil {
			return err
		}
		for i := 0; i < len(docs)-maxJobs; i++ {
			if err := tx.Delete(ctx, store.Jobs, docs[i].ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("saving the task history failed", "job", j.ID, "err", err)
	}
}

// describeMigration turns libvirt's job statistics into a phase and a line
// a person can follow.
func describeMigration(p hv.MigrateProgress) (phase, detail string) {
	rate := ""
	if p.Speed > 0 {
		rate = fmt.Sprintf(" at %s/s", humanBytes(p.Speed))
	}
	if p.DiskTotal > 0 && p.DiskDone < p.DiskTotal {
		return "disks", fmt.Sprintf("Copying disks: %s of %s%s", humanBytes(p.DiskDone), humanBytes(p.DiskTotal), rate)
	}
	if p.MemPass > 1 {
		d := fmt.Sprintf("Copying memory, pass %d (what the VM changed meanwhile): %s left%s", p.MemPass, humanBytes(p.MemRemaining), rate)
		// A guest that changes memory about as fast as it's sent never
		// finishes; say so, it's the usual reason a migration "hangs".
		if p.Speed > 0 && p.DirtyRate*10 >= p.Speed*9 {
			d += "; the VM changes memory almost as fast as it can be sent"
		}
		return "memory", d
	}
	return "memory", fmt.Sprintf("Copying memory: %s left%s", humanBytes(p.MemRemaining), rate)
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}
