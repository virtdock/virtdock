package node

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/virtdock/virtdock/internal/hv"
)

// Finished jobs are kept in <dataDir>/jobs.json, so the task history
// survives a restart.
func (m *Manager) jobsPath() string { return filepath.Join(m.cfg.DataDir, "jobs.json") }

// loadJobs reads the task history. Jobs still running when virtdock stopped
// are marked as interrupted.
func (m *Manager) loadJobs() {
	b, err := os.ReadFile(m.jobsPath())
	if err != nil {
		return
	}
	var jobs []*Job
	if err := json.Unmarshal(b, &jobs); err != nil {
		slog.Warn("task history unreadable, starting a new one", "file", m.jobsPath(), "err", err)
		return
	}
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

// saveJobs writes the finished jobs; errors are only logged, the history
// is a convenience.
func (m *Manager) saveJobs() {
	m.jobsSave.Lock()
	defer m.jobsSave.Unlock()
	m.jobsMu.Lock()
	var done []Job
	for _, j := range m.jobs {
		if j.Status != "running" {
			done = append(done, *j)
		}
	}
	m.jobsMu.Unlock()
	b, err := json.MarshalIndent(done, "", " ")
	if err == nil {
		err = os.MkdirAll(m.cfg.DataDir, 0o700)
	}
	if err == nil {
		tmp := m.jobsPath() + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, m.jobsPath())
		}
	}
	if err != nil {
		slog.Warn("saving the task history failed", "err", err)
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
