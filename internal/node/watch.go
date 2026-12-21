package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/notifications"
)

const (
	// journalEvery is how often each node's libvirt journal is read.
	journalEvery = 30 * time.Second
	// echoWindow: a journal error this soon after a user's action on the
	// same thing failed (and showed them the error) isn't a notification.
	echoWindow = 60 * time.Second
	// unreachableAfter is how long a node must be unreachable before it's
	// a notification.
	unreachableAfter = 3 * time.Minute
	// plannedDowntime: after virtdock reboots or powers off a node, that
	// long without it isn't a notification.
	plannedDowntime = 15 * time.Minute
)

// libvirtUnits are the libvirt daemons whose errors are read: the
// per-driver daemons (Fedora, RHEL) and the single libvirtd (Debian, Ubuntu).
var libvirtUnits = []string{"virtqemud", "virtstoraged", "virtnetworkd", "libvirtd"}

// hooks connects the nodes to the notification list. One per manager,
// shared by its nodes; every method is safe to call with no list set.
type hooks struct {
	mu      sync.Mutex
	notes   *notifications.Store
	maint   func(node string) bool
	actions []failedAction
	// autostart: start VMs that failed to autostart (bootstart.go);
	// elsewhere names the other node a VM runs on.
	autostart bool
	elsewhere func(node, uuid string) string
}

func (h *hooks) retryAutostart() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.autostart
}

func (h *hooks) runningElsewhere(node, uuid string) string {
	h.mu.Lock()
	f := h.elsewhere
	h.mu.Unlock()
	if f == nil {
		return ""
	}
	return f(node, uuid)
}

type failedAction struct {
	node, what string
	at         time.Time
}

func (h *hooks) store() *notifications.Store {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.notes
}

func (h *hooks) raise(in notifications.Input) (notifications.Notification, bool) {
	s := h.store()
	if s == nil {
		return notifications.Notification{}, false
	}
	return s.Raise(in), true
}

// recordFailed remembers a user's action that failed in front of them.
func (h *hooks) recordFailed(node, what string, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	keep := h.actions[:0]
	for _, a := range h.actions {
		if at.Sub(a.at) <= echoWindow {
			keep = append(keep, a)
		}
	}
	h.actions = append(keep, failedAction{node, what, at})
}

// echo tells whether a problem with name on node at time at is what a
// user just saw fail.
func (h *hooks) echo(node, name string, at time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	word := regexp.MustCompile(`(^|[^\w.-])` + regexp.QuoteMeta(name) + `($|[^\w.-])`)
	for _, a := range h.actions {
		if a.node == node && !at.Before(a.at.Add(-echoWindow)) && at.Sub(a.at) <= echoWindow && word.MatchString(a.what) {
			return true
		}
	}
	return false
}

func (h *hooks) inMaintenance(node string) bool {
	h.mu.Lock()
	f := h.maint
	h.mu.Unlock()
	return f != nil && f(node)
}

// SetNotifications gives the manager the list to report problems to.
// Call before Start.
func (m *Manager) SetNotifications(s *notifications.Store) {
	m.hooks.mu.Lock()
	m.hooks.notes = s
	m.hooks.mu.Unlock()
}

// SetMaintenanceCheck tells the manager how to ask whether a node is being
// maintained (rebooted on purpose) right now.
func (m *Manager) SetMaintenanceCheck(f func(node string) bool) {
	m.hooks.mu.Lock()
	m.hooks.maint = f
	m.hooks.mu.Unlock()
}

// RecordFailedAction notes that a user's action on a node failed and they
// were shown why, so the same error in the node's journal isn't reported
// again.
func (m *Manager) RecordFailedAction(node, what string) {
	now := time.Now()
	m.hooks.recordFailed(node, what, now)
	m.cl.Send(topicFailed, failedNote{Node: node, What: what, At: now}) // the owner reads the journal
}

// notifyBackground reports a problem from work nobody is watching (after a
// migration, at startup).
func (m *Manager) notifyBackground(node string, subj notifications.Subject, title, msg string) {
	m.hooks.raise(notifications.Input{Kind: "virtdock", Severity: notifications.Warning, Node: node, Subject: subj, Title: title, Message: msg})
}

// journalCmd reads the libvirt daemons' errors after cursor, or, without
// one, from this boot but no further back than a day. Without -q, so
// journalctl says when it can't read the system journal.
func journalCmd(cursor string) string {
	cmd := "journalctl --no-pager -o json -p err -n 2000"
	for _, u := range libvirtUnits {
		cmd += " -u " + u
	}
	if cursor == "" {
		return cmd + ` -b --since "-24h"`
	}
	return cmd + " --after-cursor=" + shellQuote(cursor)
}

// parseJournal reads journalctl's JSON lines (oldest first) and the cursor
// of the last one.
func parseJournal(out []byte) ([]notifications.JournalLine, string) {
	var lines []notifications.JournalLine
	cursor := ""
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var raw map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &raw) != nil {
			continue
		}
		l := notifications.JournalLine{Unit: jstr(raw["_SYSTEMD_UNIT"]), Message: jstr(raw["MESSAGE"])}
		if us, err := strconv.ParseInt(jstr(raw["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
			l.Time = time.UnixMicro(us)
		}
		lines = append(lines, l)
		if c := jstr(raw["__CURSOR"]); c != "" {
			cursor = c
		}
	}
	return lines, cursor
}

// noJournalAccess tells whether journalctl said it can't read the system
// journal (the SSH user isn't in systemd-journal or adm).
func noJournalAccess(text string) bool {
	return strings.Contains(text, "insufficient permissions") || strings.Contains(text, "not seeing messages from other users")
}

// watchJournal reads the node's libvirt errors now and every journalEvery
// until ctx ends.
func (n *Node) watchJournal(ctx context.Context) {
	if n.hooks == nil || n.hooks.store() == nil || !n.capabilities().Exec {
		return
	}
	if n.boot.resume() {
		go n.bootLoop(ctx) // what a lost connection interrupted
	}
	tk := time.NewTicker(journalEvery)
	defer tk.Stop()
	for {
		n.readJournal(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

// readJournal reads the libvirt errors since last time and reports the
// ones that need attention.
func (n *Node) readJournal(ctx context.Context) {
	s := n.hooks.store()
	if s == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	out, err := n.t.Exec(cctx, journalCmd(s.Cursor(n.cfg.ID)))
	cancel()
	text := string(out)
	if err != nil {
		text += " " + err.Error()
	}
	if noJournalAccess(text) {
		if !n.journalWarned {
			n.journalWarned = true
			n.hooks.raise(notifications.Input{
				Kind: "journal-access", Severity: notifications.Warning, Node: n.cfg.ID, Subject: notifications.Subject{Type: "node", Name: n.cfg.ID},
				Title:   "virtdock can't read the libvirt log on " + n.Name(),
				Message: "So it can't tell you when VMs or pools fail to start there. Add the SSH user to the systemd-journal group on the node (sudo usermod -aG systemd-journal <user>).",
			})
		}
		return
	}
	if err != nil && len(out) == 0 {
		return
	}
	lines, cursor := parseJournal(out)
	now := time.Now()
	for _, in := range notifications.Classify(n.cfg.ID, lines) {
		if n.hooks.echo(n.cfg.ID, in.Subject.Name, in.At) {
			continue
		}
		nt, _ := n.hooks.raise(in)
		if in.Kind == "vm-autostart" || in.Kind == "pool-autostart" {
			n.retryAfterBoot(ctx, in, nt.ID, now)
		}
	}
	if cursor != "" {
		s.SetCursor(n.cfg.ID, cursor)
	}
}

// expectDowntime marks the node as going away on purpose for a while,
// here and on its owner.
func (n *Node) expectDowntime(d time.Duration) {
	n.setPlannedDowntime(d)
	n.signal(nodeSignal{Kind: "downtime", For: d})
}

func (n *Node) setPlannedDowntime(d time.Duration) {
	n.mu.Lock()
	n.plannedUntil = time.Now().Add(d)
	n.mu.Unlock()
}

// checkUnreachable reports a node that has been unreachable for
// unreachableAfter, once per outage, unless it went down on purpose.
func (n *Node) checkUnreachable(now time.Time, cause error) {
	n.mu.Lock()
	if n.errSince.IsZero() {
		n.errSince = now
	}
	due := n.unreachID == "" && now.Sub(n.errSince) >= unreachableAfter && now.After(n.plannedUntil)
	n.mu.Unlock()
	if !due || n.hooks == nil || n.hooks.inMaintenance(n.cfg.ID) {
		return
	}
	msg := "The connection failed"
	if cause != nil {
		msg = cause.Error()
	}
	nt, ok := n.hooks.raise(notifications.Input{
		Kind: "node-unreachable", Severity: notifications.Error, Node: n.cfg.ID, Subject: notifications.Subject{Type: "node", Name: n.cfg.ID},
		Title: "Can't reach " + n.Name(), Message: msg, At: n.errSince,
	})
	if ok {
		n.mu.Lock()
		n.unreachID, n.unreachMsg = nt.ID, msg
		n.mu.Unlock()
	}
}

// reachable ends an outage: a notification about it says when the node
// came back.
func (n *Node) reachable(now time.Time) {
	n.mu.Lock()
	id, msg := n.unreachID, n.unreachMsg
	n.errSince, n.unreachID, n.unreachMsg = time.Time{}, "", ""
	n.mu.Unlock()
	if id != "" && n.hooks != nil {
		if s := n.hooks.store(); s != nil {
			s.Update(id, fmt.Sprintf("%s (back since %s)", msg, now.Format("15:04")))
		}
	}
}

// notifyCrash reports a VM whose QEMU process ended unexpectedly.
func (n *Node) notifyCrash(vm string) {
	if n.hooks == nil {
		return
	}
	n.hooks.raise(notifications.Input{
		Kind: "vm-crashed", Severity: notifications.Error, Node: n.cfg.ID, Subject: notifications.Subject{Type: "vm", Name: vm},
		Title: "VM " + vm + " crashed", Message: "Its QEMU process ended unexpectedly. The node's Logs tab (libvirt, qemu) says why.",
	})
}
