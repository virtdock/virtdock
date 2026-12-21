package node

import (
	"fmt"
	"log/slog"
	"math"
	"sort"

	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store"
)

// Jobs are kept in the database (collection jobs): running ones, so every
// instance lists them and the leader notices when the instance running
// one dies (reapJobs), and finished ones, so the task history survives a
// restart. Progress is only sent to the other instances, not stored.

// loadJobs reads the jobs. Running jobs of instances that are gone (an
// older virtdock, or one that crashed) are marked as interrupted.
func (m *Manager) loadJobs() {
	recs, err := m.readJobs()
	if err != nil {
		slog.Warn("task history unreadable, starting a new one", "err", err)
		return
	}
	var dead []jobRecord
	m.jobsMu.Lock()
	jobs := make([]*Job, 0, len(recs))
	for _, r := range recs {
		if r.Status == "running" && !m.cl.Alive(r.Instance) {
			r.Status, r.Error = "failed", "interrupted: virtdock stopped while it ran"
			if r.Finished.IsZero() {
				r.Finished = r.Started
			}
			dead = append(dead, r)
		}
		j := r.Job
		j.owner, j.instance, j.cancel = r.Owner, r.Instance, nil
		jobs = append(jobs, &j)
	}
	m.jobs = append(jobs, m.jobs...)
	m.trimJobsLocked()
	m.jobsMu.Unlock()
	for _, r := range dead {
		m.saveJob(r, false)
	}
}

// reloadJobs merges the stored jobs into the list after messages may
// have been lost. Jobs running here are left alone.
func (m *Manager) reloadJobs() {
	recs, err := m.readJobs()
	if err != nil {
		slog.Warn("reloading the task list failed", "err", err)
		return
	}
	for _, r := range recs {
		m.applyJob(r)
	}
}

// readJobs returns the stored jobs, oldest first.
func (m *Manager) readJobs() ([]jobRecord, error) {
	ctx, cancel := store.Ctx()
	defer cancel()
	recs, err := store.ListJSON[jobRecord](ctx, m.db, store.Jobs, func(id string, err error) {
		slog.Warn("skipping a task that doesn't decode", "job", id, "err", err)
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(recs, func(i, k int) bool { return recs[i].Started.Before(recs[k].Started) })
	return recs, nil
}

// saveJob stores a job; trim also drops the oldest finished ones beyond
// maxJobs. Errors are only logged: the history is a convenience.
func (m *Manager) saveJob(r jobRecord, trim bool) {
	ctx, cancel := store.Ctx()
	defer cancel()
	err := m.db.Tx(ctx, store.Jobs, func(tx store.Docs) error {
		if err := store.PutJSON(ctx, tx, store.Jobs, r.ID, r); err != nil {
			return err
		}
		if !trim {
			return nil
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
		slog.Warn("saving the task history failed", "job", r.ID, "err", err)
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
