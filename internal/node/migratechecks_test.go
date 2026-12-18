package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// The cluster from the field: an Ivy Bridge and a Comet Lake.
var (
	ivy = hv.HostCPU{Passthrough: true, Model: "IvyBridge-IBRS", Vendor: "Intel", Features: []string{"ss", "pcid"},
		Models: []hv.CPUModel{{Name: "Nehalem", Usable: "yes"}, {Name: "SandyBridge", Usable: "yes"}, {Name: "IvyBridge-IBRS", Usable: "yes"}, {Name: "Skylake-Client-IBRS", Usable: "no"}}}
	comet = hv.HostCPU{Passthrough: true, Model: "Skylake-Client-IBRS", Vendor: "Intel", Features: []string{"ss", "pcid", "md-clear"},
		Models: []hv.CPUModel{{Name: "Nehalem", Usable: "yes"}, {Name: "SandyBridge", Usable: "yes"}, {Name: "IvyBridge-IBRS", Usable: "yes"}, {Name: "Skylake-Client-IBRS", Usable: "yes"}}}
)

func issueLevels(is []PlanIssue) string {
	var out []string
	for _, i := range is {
		out = append(out, i.Level)
	}
	return strings.Join(out, ",")
}

func TestCPUIssues(t *testing.T) {
	cases := []struct {
		name          string
		src, dst      hv.HostCPU
		vm            hv.DomainCPU
		running       bool
		want, mention string
	}{
		{"passthrough live to another CPU", ivy, comet, hv.DomainCPU{Mode: "host-passthrough"}, true, "error", "IvyBridge-IBRS (the newest both"},
		{"passthrough shut off", ivy, comet, hv.DomainCPU{Mode: "host-passthrough"}, false, "", ""},
		{"passthrough to the same CPU", ivy, ivy, hv.DomainCPU{Mode: "host-passthrough"}, true, "", ""},
		{"same model, target lacks features", comet, func() hv.HostCPU { c := comet; c.Features = []string{"ss"}; return c }(), hv.DomainCPU{Mode: "host-passthrough"}, true, "warn", "pcid, md-clear"},
		{"named model both run", comet, ivy, hv.DomainCPU{Mode: "custom", Model: "IvyBridge-IBRS"}, true, "", ""},
		{"named model too new for the target", comet, ivy, hv.DomainCPU{Mode: "custom", Model: "Skylake-Client-IBRS"}, true, "error", "can't run the VM's CPU model Skylake-Client-IBRS"},
		{"named model too new, shut off", comet, ivy, hv.DomainCPU{Mode: "custom", Model: "Skylake-Client-IBRS"}, false, "error", "Set its CPU to IvyBridge-IBRS"},
		{"host-model running, expanded on the source", comet, ivy, hv.DomainCPU{Mode: "host-model"}, true, "error", "Skylake-Client-IBRS"},
		{"host-model shut off", comet, ivy, hv.DomainCPU{Mode: "host-model"}, false, "", ""},
		{"unknown model", ivy, comet, hv.DomainCPU{Mode: "custom", Model: "Bogus"}, true, "error", "doesn't know"},
	}
	for _, c := range cases {
		is := cpuIssues(c.src, c.dst, c.vm, c.running, "fedora", "virt2")
		if got := issueLevels(is); got != c.want {
			t.Errorf("%s: levels %q, want %q (%+v)", c.name, got, c.want, is)
			continue
		}
		if c.mention != "" && !strings.Contains(is[0].Msg, c.mention) {
			t.Errorf("%s: %q doesn't mention %q", c.name, is[0].Msg, c.mention)
		}
	}
}

func TestNetworkIssues(t *testing.T) {
	dom := `<domain><devices>
<interface type="network"><source network="default"/></interface>
<interface type="network"><source network="lan"/></interface>
<interface type="network"><source network="lan"/></interface>
<interface type="network"><source network="stopped"/></interface>
<interface type="bridge"><source bridge="br0"/></interface>
<interface type="bridge"><source bridge="br9"/></interface>
<interface type="direct"><source dev="eno1" mode="bridge"/></interface>
</devices></domain>`
	nets := []hv.NetworkState{
		{XML: `<network><name>default</name></network>`, Active: true},
		{XML: `<network><name>stopped</name></network>`, Active: false},
	}
	is := networkIssues(dom, nets, []string{"lo", "eno1", "br0"}, "virt2")
	all := ""
	for _, i := range is {
		all += i.Msg + "\n"
	}
	for _, want := range []string{`network "lan", which virt2 doesn't have`, `Network "stopped" on virt2 isn't running`, "bridge br9, which virt2 doesn't have"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if len(is) != 3 {
		t.Errorf("want 3 issues (lan once), got %d:\n%s", len(is), all)
	}
	if is := networkIssues(dom, nets, nil, "virt2"); len(is) != 2 {
		t.Errorf("without the interface list, bridges aren't checked: %+v", is)
	}
	// br9 missing from the interface list, but a running network uses it
	// (libvirt's device list leaves out bridges made at boot).
	nets = append(nets, hv.NetworkState{XML: `<network><name>lan9</name><forward mode="bridge"/><bridge name="br9"/></network>`, Active: true})
	for _, i := range networkIssues(dom, nets, []string{"lo", "eno1", "br0"}, "virt2") {
		if strings.Contains(i.Msg, "br9") {
			t.Errorf("br9 is in use by a running network: %s", i.Msg)
		}
	}
}

func TestSecLabelIssues(t *testing.T) {
	dom := `<domain><seclabel type="static" model="apparmor" relabel="yes"><label>virt-custom</label></seclabel><seclabel type="dynamic" model="dac"/></domain>`
	if is := secLabelIssues(dom, []string{"selinux", "dac"}, "virt2"); issueLevels(is) != "warn" {
		t.Errorf("static apparmor label to an SELinux host: %+v", is)
	}
	if is := secLabelIssues(dom, []string{"apparmor", "dac"}, "virt2"); len(is) != 0 {
		t.Errorf("same driver: %+v", is)
	}
	dyn := `<domain><seclabel type="dynamic" model="apparmor"/></domain>`
	if is := secLabelIssues(dyn, []string{"selinux"}, "virt2"); len(is) != 0 {
		t.Errorf("dynamic labels are swapped silently: %+v", is)
	}
}

func TestPlacementRules(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.PollInterval = config.Duration{Duration: 200 * time.Millisecond}
	cfg.Nodes = []config.NodeConfig{
		{ID: "a", Name: "a", URI: "mock://place-a"},
		{ID: "b", Name: "b", URI: "mock://place-b"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := storetest.New(t)
	m := NewManager(cfg, events.New(10), db)
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := m.Get("a")
	b, _ := m.Get("b")
	waitFor(t, "both nodes online with VMs", 10*time.Second, func() bool {
		return len(a.Domains()) > 1 && len(b.Domains()) > 0
	})
	onA, onB := a.Domains()[0].Name, b.Domains()[0].Name
	onA2 := a.Domains()[1].Name

	if _, err := m.SavePlacementRule(PlacementRule{Name: "x", VMs: []string{onA}}); err == nil {
		t.Error("a rule with one VM was accepted")
	}
	r, err := m.SavePlacementRule(PlacementRule{Name: " pair ", VMs: []string{onA, onB, onB, " "}})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == "" || r.Name != "pair" || len(r.VMs) != 2 {
		t.Errorf("saved rule: %+v", r)
	}
	if _, err := m.SavePlacementRule(PlacementRule{Name: "pair", VMs: []string{onA, onA2}}); err == nil {
		t.Error("a second rule with the same name was accepted")
	}

	// Moving the VM on a to b would put both on b.
	if is := m.placementIssues(onA, b); issueLevels(is) != "warn" {
		t.Errorf("preferred rule: %+v", is)
	}
	if err := m.checkPlacement(onA, b); err != nil {
		t.Errorf("a preferred rule refused the migration: %v", err)
	}
	r.Strict = true
	if _, err := m.SavePlacementRule(r); err != nil {
		t.Fatal(err)
	}
	if is := m.placementIssues(onA, b); issueLevels(is) != "error" {
		t.Errorf("required rule: %+v", is)
	}
	if _, err := m.Migrate("a", onA, MigrateRequest{Target: "b", Live: true, Persistent: true}, JobUser{}); err == nil || !strings.Contains(err.Error(), "required rule") {
		t.Errorf("migration breaking a required rule: %v", err)
	}
	if st := m.PlacementStatus(); len(st) != 1 || len(st[0].Broken) != 0 || st[0].Where[0].Node != "a" {
		t.Errorf("status: %+v", st)
	}

	// Two of the rule's VMs on one node: broken.
	r.VMs = []string{onA, onA2}
	if _, err := m.SavePlacementRule(r); err != nil {
		t.Fatal(err)
	}
	if st := m.PlacementStatus(); len(st[0].Broken) != 1 || st[0].Broken[0] != "a" {
		t.Errorf("broken status: %+v", st)
	}

	// Rules survive a restart.
	m2 := NewManager(cfg, events.New(10), db)
	m2.loadPlacement()
	if got := m2.PlacementRules(); len(got) != 1 || got[0].ID != r.ID || !got[0].Strict {
		t.Errorf("after restart: %+v", got)
	}
	if err := m.DeletePlacementRule(r.ID); err != nil || len(m.PlacementRules()) != 0 {
		t.Errorf("delete: %v %+v", err, m.PlacementRules())
	}
	if err := m.DeletePlacementRule(r.ID); !errors.Is(err, ErrNoRule) {
		t.Errorf("deleting twice: %v", err)
	}
}
