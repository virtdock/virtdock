package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/hv"
)

// xmlDriver answers DomainXML from two documents and counts the calls; the
// embedded nil interfaces make every other method panic.
type xmlDriver struct {
	hv.Driver
	hv.ExtDriver
	live, saved string
	calls       int
}

func (d *xmlDriver) DomainXML(_ context.Context, _ string, inactive bool) (string, error) {
	d.calls++
	if inactive {
		return d.saved, nil
	}
	return d.live, nil
}

const pendingXML = `<domain type='kvm'><name>vm</name><memory unit='GiB'>2</memory><vcpu>2</vcpu>
<os><type arch='x86_64' machine='pc-q35-11.1'>hvm</type></os></domain>`

func TestCheckPending(t *testing.T) {
	ctx := context.Background()
	drv := &xmlDriver{live: pendingXML, saved: pendingXML}
	n := &Node{}
	doms := func(state string) []hv.Domain {
		return []hv.Domain{{Name: "vm", UUID: "u1", State: state, Persistent: true}}
	}

	d := doms("running")
	n.checkPending(ctx, drv, d)
	if d[0].PendingRestart || drv.calls != 2 {
		t.Fatalf("unchanged VM: pending=%v calls=%d", d[0].PendingRestart, drv.calls)
	}

	// Saved definition changes; cached until something reports a change.
	drv.saved = strings.Replace(pendingXML, "pc-q35-11.1", "pc-q35-10.0", 1)
	d = doms("running")
	n.checkPending(ctx, drv, d)
	if d[0].PendingRestart || drv.calls != 2 {
		t.Fatalf("expected cached result: pending=%v calls=%d", d[0].PendingRestart, drv.calls)
	}
	n.ConfigChanged("vm")
	d = doms("running")
	n.checkPending(ctx, drv, d)
	if !d[0].PendingRestart {
		t.Fatal("change not detected after ConfigChanged")
	}
	d = doms("running")
	n.checkPending(ctx, drv, d)
	if !d[0].PendingRestart || drv.calls != 4 {
		t.Fatalf("cached pending lost: pending=%v calls=%d", d[0].PendingRestart, drv.calls)
	}

	// Shut off: nothing pending, cache dropped; after a start it is checked again.
	d = doms("shutoff")
	n.checkPending(ctx, drv, d)
	if d[0].PendingRestart {
		t.Fatal("shut-off VM marked pending")
	}
	drv.live = drv.saved
	d = doms("running")
	n.checkPending(ctx, drv, d)
	if d[0].PendingRestart || drv.calls != 6 {
		t.Fatalf("after restart: pending=%v calls=%d", d[0].PendingRestart, drv.calls)
	}

	// The periodic recheck catches changes nobody reported.
	drv.saved = pendingXML
	n.pending["u1"] = pendingCheck{at: time.Now().Add(-pendingEvery)}
	d = doms("running")
	n.checkPending(ctx, drv, d)
	if !d[0].PendingRestart {
		t.Fatal("periodic recheck missed the change")
	}
}
