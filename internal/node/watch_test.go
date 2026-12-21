package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/notifications"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
	"github.com/virtdock/virtdock/internal/transport"
)

// execFake is a transport whose Exec answers from a function.
type execFake struct {
	transport.Transport
	exec func(cmd string) ([]byte, error)
}

func (f execFake) Exec(_ context.Context, cmd string) ([]byte, error) { return f.exec(cmd) }
func (f execFake) Kind() string                                       { return "ssh" }

func journalJSON(at time.Time, cursor, msg string) string {
	return fmt.Sprintf(`{"__CURSOR":%q,"__REALTIME_TIMESTAMP":"%d","_SYSTEMD_UNIT":"virtqemud.service","MESSAGE":%q}`, cursor, at.UnixMicro(), msg)
}

// watchedNode is a node reached over SSH whose journal is out().
func watchedNode(t *testing.T, out func(cmd string) ([]byte, error)) (*Node, *notifications.Store) {
	t.Helper()
	s := notifications.New(nil, nil, time.Now)
	h := &hooks{notes: s}
	n := &Node{cfg: config.NodeConfig{ID: "virt2", Name: "virt2"}, t: execFake{exec: out}, bus: events.New(10), hooks: h}
	return n, s
}

const virt2Cause = "Cannot access storage file '/mnt/nas/alpine.qcow2' (as uid:107, gid:107): No such file or directory"

func virt2Boot(at time.Time) []byte {
	return []byte(journalJSON(at, "c1", virt2Cause) + "\n" +
		journalJSON(at, "c2", "internal error: Failed to autostart VM 'alpine': "+virt2Cause) + "\n")
}

func TestJournalCmd(t *testing.T) {
	first := journalCmd("")
	for _, want := range []string{"-b", `--since "-24h"`, "-p err", "-o json", "-u virtqemud -u virtstoraged -u virtnetworkd -u libvirtd"} {
		if !strings.Contains(first, want) {
			t.Errorf("first read %q lacks %q", first, want)
		}
	}
	if strings.Contains(first, " -q") {
		t.Error("-q hides journalctl's no-access warning")
	}
	next := journalCmd("s=abc;i=1")
	if !strings.Contains(next, "--after-cursor='s=abc;i=1'") || strings.Contains(next, " -b") {
		t.Errorf("after cursor: %q", next)
	}
}

func TestParseJournal(t *testing.T) {
	at := time.UnixMicro(1797077590455000)
	lines, cursor := parseJournal(append(virt2Boot(at), []byte("-- No entries --\n")...))
	if len(lines) != 2 || cursor != "c2" || !lines[0].Time.Equal(at) || lines[1].Unit != "virtqemud.service" {
		t.Fatalf("lines %+v cursor %q", lines, cursor)
	}
}

func TestWatchRaisesAndSavesCursor(t *testing.T) {
	var cmds []string
	n, s := watchedNode(t, func(cmd string) ([]byte, error) {
		cmds = append(cmds, cmd)
		if len(cmds) == 1 {
			return virt2Boot(time.Now()), nil
		}
		return nil, nil
	})
	n.readJournal(context.Background())
	l := s.List()
	if len(l) != 1 || l[0].Kind != "vm-autostart" || l[0].Title != "VM alpine didn't start at boot" || l[0].Node != "virt2" {
		t.Fatalf("list %+v", l)
	}
	if s.Cursor("virt2") != "c2" {
		t.Fatalf("cursor %q", s.Cursor("virt2"))
	}
	n.readJournal(context.Background())
	if !strings.Contains(cmds[1], "--after-cursor='c2'") {
		t.Fatalf("second read: %q", cmds[1])
	}
	if l := s.List(); len(l) != 1 || l[0].Count != 1 {
		t.Fatalf("read twice: %+v", l)
	}
}

func TestWatchSuppressesUserEcho(t *testing.T) {
	at := time.Now()
	n, s := watchedNode(t, func(string) ([]byte, error) { return virt2Boot(at.Add(30 * time.Second)), nil })
	n.hooks.recordFailed("virt2", "start alpine", at)
	n.readJournal(context.Background())
	if l := s.List(); len(l) != 0 {
		t.Fatalf("echo reported: %+v", l)
	}
	n2, s2 := watchedNode(t, func(string) ([]byte, error) { return virt2Boot(at.Add(61 * time.Second)), nil })
	n2.hooks.recordFailed("virt2", "start alpine", at)
	n2.readJournal(context.Background())
	if l := s2.List(); len(l) != 1 {
		t.Fatalf("after the window: %+v", l)
	}
	if n.hooks.echo("virt2", "alp", at) {
		t.Error("partial names must not match")
	}
}

func TestWatchNoAccessWarnsOnce(t *testing.T) {
	n, s := watchedNode(t, func(string) ([]byte, error) {
		return nil, errors.New("exit status 1: No journal files were opened due to insufficient permissions.")
	})
	for range 3 {
		n.readJournal(context.Background())
	}
	l := s.List()
	if len(l) != 1 || l[0].Kind != "journal-access" || l[0].Count != 1 || !strings.Contains(l[0].Message, "systemd-journal") {
		t.Fatalf("list %+v", l)
	}
}

func TestUnreachableAfter3Minutes(t *testing.T) {
	n, s := watchedNode(t, nil)
	t0 := time.Now()
	cause := errors.New("dial tcp: connection refused")
	n.checkUnreachable(t0, cause)
	n.checkUnreachable(t0.Add(2*time.Minute+59*time.Second), cause)
	if l := s.List(); len(l) != 0 {
		t.Fatalf("too early: %+v", l)
	}
	n.checkUnreachable(t0.Add(3*time.Minute), cause)
	n.checkUnreachable(t0.Add(5*time.Minute), cause)
	l := s.List()
	if len(l) != 1 || l[0].Kind != "node-unreachable" || l[0].Title != "Can't reach virt2" || l[0].Count != 1 || l[0].Message != cause.Error() {
		t.Fatalf("list %+v", l)
	}
	back := t0.Add(6 * time.Minute)
	n.reachable(back)
	if l := s.List(); !strings.Contains(l[0].Message, "(back since "+back.Format("15:04")+")") || l[0].State != notifications.Open {
		t.Fatalf("after reconnect: %+v", l[0])
	}
}

func TestPlannedRebootNoUnreachable(t *testing.T) {
	n, s := watchedNode(t, nil)
	t0 := time.Now()
	n.expectDowntime(plannedDowntime)
	for m := 0; m <= 10; m++ {
		n.checkUnreachable(t0.Add(time.Duration(m)*time.Minute), errors.New("down"))
	}
	if l := s.List(); len(l) != 0 {
		t.Fatalf("planned reboot reported: %+v", l)
	}
	n2, s2 := watchedNode(t, nil)
	n2.hooks.maint = func(string) bool { return true }
	n2.checkUnreachable(t0, errors.New("down"))
	n2.checkUnreachable(t0.Add(4*time.Minute), errors.New("down"))
	if l := s2.List(); len(l) != 0 {
		t.Fatalf("maintenance reported: %+v", l)
	}
}

func TestCrashRaises(t *testing.T) {
	n, s := watchedNode(t, nil)
	n.notifyCrash("web-01")
	l := s.List()
	if len(l) != 1 || l[0].Kind != "vm-crashed" || l[0].Title != "VM web-01 crashed" || l[0].Subject.Name != "web-01" || l[0].Severity != notifications.Error {
		t.Fatalf("list %+v", l)
	}
}

func TestFailedJobRaises(t *testing.T) {
	m := NewManager(&config.Config{DataDir: t.TempDir()}, events.New(10), storetest.New(t))
	m.ctx = context.Background()
	s := notifications.New(nil, nil, time.Now)
	m.SetNotifications(s)
	done := make(chan struct{})
	j, err := m.startJob("test", "Copy disk", JobUser{}, "virt2", nil, func(context.Context, *JobCtl) error {
		defer close(done)
		return errors.New("boom")
	})
	if err != nil {
		t.Fatal(err)
	}
	<-done
	waitFor(t, "notification", 2*time.Second, func() bool { return len(s.List()) == 1 })
	// The job saves the task history after raising the notification; wait
	// for it, or closing the database races with the write.
	waitFor(t, "history saved", 2*time.Second, func() bool {
		r, err := store.GetJSON[jobRecord](context.Background(), m.db, store.Jobs, j.ID)
		return err == nil && r.Status == "failed"
	})
	l := s.List()
	if l[0].Kind != "task-failed" || l[0].Title != `Task "Copy disk" failed` || l[0].Message != "boom" || l[0].Subject.Name != j.ID {
		t.Fatalf("%+v", l[0])
	}
}
