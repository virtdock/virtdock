package node

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/notifications"
)

type bootFake struct {
	doms      []hv.Domain
	disks     map[string]string // VM → disk XML
	pools     []hv.PoolState
	poolFails int // pool starts that fail before one works
	startErr  error
	started   []string
}

func bootPoolXML(name, path string) string {
	return fmt.Sprintf(`<pool type="netfs"><name>%s</name><target><path>%s</path></target></pool>`, name, path)
}

func (f *bootFake) Domains(context.Context) ([]hv.Domain, error) { return f.doms, nil }
func (f *bootFake) DomainXML(_ context.Context, name string, _ bool) (string, error) {
	return "<domain><name>" + name + "</name><devices>" + f.disks[name] + "</devices></domain>", nil
}
func (f *bootFake) Pools(context.Context) ([]hv.PoolState, error) { return f.pools, nil }
func (f *bootFake) PoolAction(_ context.Context, name, action string) error {
	if f.poolFails > 0 {
		f.poolFails--
		return errors.New("mount.nfs: Connection timed out")
	}
	for i, p := range f.pools {
		if strings.Contains(p.XML, "<name>"+name+"</name>") {
			f.pools[i].Active = true
		}
	}
	return nil
}
func (f *bootFake) DomainAction(_ context.Context, name, action string) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.started = append(f.started, name)
	for i := range f.doms {
		if f.doms[i].Name == name {
			f.doms[i].State = "running"
		}
	}
	return nil
}

func bootDisk(path string) string {
	return `<disk type="file" device="disk"><source file="` + path + `"/><target dev="vda"/></disk>`
}

// bootSetup: alpine (autostart, off) lives on the NFS pool nas, which is
// down; local (autostart, off) on the local pool default.
func bootSetup(t *testing.T) (*bootFake, *bootRetry, bootEnv, *notifications.Store, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 12, 13, 1, 28, 0, time.UTC)
	f := &bootFake{
		doms: []hv.Domain{{Name: "alpine", UUID: "u1", State: "shutoff", Autostart: true}, {Name: "local", UUID: "u2", State: "shutoff", Autostart: true}},
		disks: map[string]string{
			"alpine": bootDisk("/mnt/nas/alpine.qcow2") + `<disk type="file" device="cdrom"><source file="/iso/x.iso"/></disk>`,
			"local":  bootDisk("/var/lib/libvirt/images/local.qcow2"),
		},
		pools: []hv.PoolState{
			{XML: bootPoolXML("nas", "/mnt/nas"), Autostart: true},
			{XML: bootPoolXML("default", "/var/lib/libvirt/images"), Active: true, Autostart: true},
		},
	}
	s := notifications.New(nil, nil, func() time.Time { return now })
	env := bootEnv{node: "virt2", elsewhere: func(string) string { return "" }, notes: s, log: func(string, string) {}}
	return f, &bootRetry{}, env, s, now
}

func queueVM(t *testing.T, b *bootRetry, s *notifications.Store, vm string, at time.Time) string {
	t.Helper()
	in := notifications.Input{Kind: "vm-autostart", Severity: notifications.Error, Node: "virt2", Subject: notifications.Subject{Type: "vm", Name: vm},
		Title: "VM " + vm + " didn't start at boot", Message: "Cannot access storage file", At: at}
	n := s.Raise(in)
	b.add(in, n.ID)
	return n.ID
}

func TestBootStartWaitsForItsStorage(t *testing.T) {
	f, b, env, s, now := bootSetup(t)
	f.poolFails = 1 // the NAS answers on the second try
	id := queueVM(t, b, s, "alpine", now)
	local := queueVM(t, b, s, "local", now)

	b.round(context.Background(), f, env, now.Add(15*time.Second))
	if !slices.Equal(f.started, []string{"local"}) {
		t.Fatalf("round 1 started %v: local doesn't need the NAS, alpine must wait for it", f.started)
	}
	if n, _ := s.Get(local); n.State != notifications.Dismissed || n.DismissedBy != "virtdock" {
		t.Fatalf("local's notification: %+v", n)
	}

	b.round(context.Background(), f, env, now.Add(30*time.Second))
	if !slices.Equal(f.started, []string{"local", "alpine"}) {
		t.Fatalf("round 2 started %v", f.started)
	}
	n, _ := s.Get(id)
	if n.State != notifications.Dismissed || !strings.Contains(n.Message, "Cannot access storage file") ||
		!strings.Contains(n.Message, "Started by virtdock at 13:01, once its storage was ready.") {
		t.Fatalf("alpine's notification: %+v", n)
	}
	if !b.stop(false) {
		t.Fatal("nothing should be left")
	}
}

func TestBootStartLeavesAlone(t *testing.T) {
	f, b, env, s, now := bootSetup(t)
	f.pools[0].Active = true
	env.elsewhere = func(uuid string) string {
		if uuid == "u1" {
			return "fedora"
		}
		return ""
	}
	f.doms = append(f.doms, hv.Domain{Name: "manual", State: "shutoff", Autostart: false}, hv.Domain{Name: "up", State: "running", Autostart: true})
	id := queueVM(t, b, s, "alpine", now)
	queueVM(t, b, s, "manual", now)
	queueVM(t, b, s, "up", now)
	queueVM(t, b, s, "gone", now)
	b.round(context.Background(), f, env, now.Add(15*time.Second))
	if len(f.started) != 0 {
		t.Fatalf("started %v", f.started)
	}
	if n, _ := s.Get(id); n.State != notifications.Open || !strings.Contains(n.Message, "It's running on fedora") {
		t.Fatalf("running elsewhere: %+v", n)
	}
	if !b.stop(false) {
		t.Fatal("all of them should be dropped")
	}
}

func TestBootStartGivesUp(t *testing.T) {
	f, b, env, s, now := bootSetup(t)
	f.poolFails = 1000
	id := queueVM(t, b, s, "alpine", now)
	b.round(context.Background(), f, env, now.Add(time.Minute))
	if b.stop(false) {
		t.Fatal("gave up too early")
	}
	b.round(context.Background(), f, env, now.Add(bootRetryWindow))
	if n, _ := s.Get(id); n.State != notifications.Open || !strings.Contains(n.Message, "waited 15 minutes for storage pool nas") {
		t.Fatalf("%+v", n)
	}
	if !b.stop(false) || len(f.started) != 0 {
		t.Fatal("should have given up without starting")
	}

	// Storage is there, but the VM won't start: three tries, then the error.
	f, b, env, s, now = bootSetup(t)
	f.pools[0].Active = true
	f.startErr = errors.New("unsupported configuration: bridge br0 missing")
	id = queueVM(t, b, s, "alpine", now)
	for i := range bootStartTries {
		if b.stop(false) {
			t.Fatalf("gave up after %d tries", i)
		}
		b.round(context.Background(), f, env, now.Add(time.Duration(i+1)*bootRetryEvery))
	}
	if n, _ := s.Get(id); !strings.Contains(n.Message, "without success: unsupported configuration: bridge br0 missing") {
		t.Fatalf("%+v", n)
	}
	if !b.stop(false) {
		t.Fatal("should have given up")
	}
}

func TestBootStartFailedPool(t *testing.T) {
	f, b, env, s, now := bootSetup(t)
	in := notifications.Input{Kind: "pool-autostart", Severity: notifications.Error, Node: "virt2", Subject: notifications.Subject{Type: "pool", Name: "nas"}, Title: "Storage pool nas didn't start", At: now}
	n := s.Raise(in)
	b.add(in, n.ID)
	b.round(context.Background(), f, env, now.Add(15*time.Second))
	if got, _ := s.Get(n.ID); got.State != notifications.Dismissed || !f.pools[0].Active {
		t.Fatalf("pool not started: %+v", got)
	}
}

func TestPoolsOf(t *testing.T) {
	pools := []bootPool{{name: "mnt", path: "/mnt"}, {name: "nas", path: "/mnt/nas"}, {name: "nas2", path: "/mnt/nas2"}}
	xml := "<domain><devices>" + bootDisk("/mnt/nas/a.qcow2") + bootDisk("/mnt/nas2/b.qcow2") + bootDisk("/srv/c.img") +
		`<disk type="volume" device="disk"><source pool="lvm" volume="d"/></disk></devices></domain>`
	if got := poolsOf(xml, pools); !slices.Equal(got, []string{"nas", "nas2", "lvm"}) {
		t.Fatalf("%v", got)
	}
}

func TestPoolsOfSharedDirectory(t *testing.T) {
	pools := []bootPool{{name: "nas", path: "/mnt/nas"}, {name: "media", path: "/srv/media"}}
	xml := `<domain><devices><filesystem type="mount"><driver type="virtiofs"/><source dir="/srv/media/films"/><target dir="films"/></filesystem>` +
		`<filesystem type="mount"><source dir="/home/share"/><target dir="home"/></filesystem></devices></domain>`
	if got := poolsOf(xml, pools); !slices.Equal(got, []string{"media"}) {
		t.Fatalf("%v", got)
	}
}

func TestRetryAfterBootOnlyRecentAndWhenOn(t *testing.T) {
	now := time.Now()
	off := false
	in := notifications.Input{Kind: "vm-autostart", Subject: notifications.Subject{Type: "vm", Name: "alpine"}}
	for _, c := range []struct {
		name      string
		global    bool
		node      *bool
		age       time.Duration
		wantQueue bool
	}{
		{"recent", true, nil, time.Minute, true},
		{"an old boot", true, nil, bootRetryWindow + time.Minute, false},
		{"off for all", false, nil, time.Minute, false},
		{"off for the node", true, &off, time.Minute, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n := &Node{cfg: config.NodeConfig{ID: "virt2", AutostartRetry: c.node}, hooks: &hooks{autostart: c.global}, refresh: make(chan struct{}, 1)}
			in.At = now.Add(-c.age)
			n.retryAfterBoot(ctx, in, "id", now)
			vms, _ := n.boot.snapshot()
			if (len(vms) == 1) != c.wantQueue {
				t.Fatalf("queued %v", vms)
			}
		})
	}
}
