package node

import (
	"context"
	"log/slog"
	"time"

	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/virt"
)

// pendingEvery is how often a running VM's saved definition is compared
// with the running VM again when nothing reported a change (e.g. an edit
// with virsh while the event connection was down).
const pendingEvery = 5 * time.Minute

type pendingCheck struct {
	at      time.Time
	pending bool
}

// ConfigChanged notes that a VM's saved definition may have changed, so the
// next poll compares it with the running VM again, and polls right away.
func (n *Node) ConfigChanged(domain string) {
	n.markRecheck(domain)
	n.pollNow()
	n.signal(nodeSignal{Kind: "recheck", VM: domain})
}

// markRecheck makes the next poll compare the domain's definitions.
func (n *Node) markRecheck(domain string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.recheck == nil {
		n.recheck = map[string]bool{}
	}
	n.recheck[domain] = true
}

func liveState(s string) bool {
	return s == "running" || s == "paused" || s == "blocked" || s == "pmsuspended"
}

// checkPending sets PendingRestart on running, persistent VMs whose saved
// definition differs from what runs (virt.NeedsRestart). Results are cached
// per VM and only recomputed after a change, a restart or pendingEvery.
// Called from the poll loop without n.mu held.
func (n *Node) checkPending(ctx context.Context, drv hv.Driver, doms []hv.Domain) {
	ext, err := hv.Ext(drv)
	if err != nil {
		return
	}
	n.mu.Lock()
	prev, marks := n.pending, n.recheck
	n.recheck = nil
	n.mu.Unlock()

	now := time.Now()
	next := make(map[string]pendingCheck, len(doms))
	for i := range doms {
		d := &doms[i]
		if !d.Persistent || !liveState(d.State) {
			continue // a stopped VM starts with its saved definition anyway
		}
		c, seen := prev[d.UUID]
		if !seen || marks[d.Name] || now.Sub(c.at) >= pendingEvery {
			if p, err := compareDefinitions(ctx, ext, d.Name); err == nil {
				c = pendingCheck{at: now, pending: p}
			} else {
				slog.Debug("pending restart check", "node", n.cfg.ID, "vm", d.Name, "err", err)
				if !seen {
					continue // try again on the next poll
				}
			}
		}
		next[d.UUID] = c
		d.PendingRestart = c.pending
	}
	n.mu.Lock()
	n.pending = next
	n.mu.Unlock()
}

func compareDefinitions(ctx context.Context, x hv.ExtDriver, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := x.DomainXML(ctx, name, false)
	if err != nil {
		return false, err
	}
	live, err := virt.ParseDomain(raw)
	if err != nil {
		return false, err
	}
	if raw, err = x.DomainXML(ctx, name, true); err != nil {
		return false, err
	}
	saved, err := virt.ParseDomain(raw)
	if err != nil {
		return false, err
	}
	return virt.NeedsRestart(live, saved), nil
}
