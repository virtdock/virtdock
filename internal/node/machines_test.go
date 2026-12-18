package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func TestMachineFamily(t *testing.T) {
	for in, want := range map[string]string{
		"pc-q35-10.0": "pc-q35-", "pc-i440fx-9.2": "pc-i440fx-", "virt-9.2": "virt-",
		"q35": "", "pc": "", "pc-q35-rhel9.6.0": "",
	} {
		if got := machineFamily(in); got != want {
			t.Errorf("machineFamily(%q) = %q, want %q", in, got, want)
		}
	}
}

// The mock node "alpha" has a newer QEMU (up to pc-q35-10.0) than the others
// (up to 9.2), like a cluster in the middle of an upgrade.
func TestMachineChoices(t *testing.T) {
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.PollInterval = config.Duration{Duration: 200 * time.Millisecond}
	cfg.Nodes = []config.NodeConfig{
		{ID: "alpha", Name: "alpha", URI: "mock://alpha"},
		{ID: "gamma", Name: "gamma", URI: "mock://gamma"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := NewManager(cfg, events.New(100), storetest.New(t))
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := m.Get("alpha")
	g, _ := m.Get("gamma")
	waitFor(t, "both nodes online", 10*time.Second, func() bool {
		return a.Summary().Status == StatusOnline && g.Summary().Status == StatusOnline && len(a.Domains()) > 0
	})
	vm := a.Domains()[0].Name

	mc, err := m.MachineChoices(ctx, "alpha", vm)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range mc.Choices {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, " "); got != "pc-q35-10.0 pc-q35-9.2 pc-q35-9.1 pc-q35-9.0 pc-q35-8.2" {
		t.Fatalf("choices %q (current %s)", got, mc.Current)
	}
	if c := mc.Choices[0]; c.All || strings.Join(c.Nodes, ",") != "alpha" {
		t.Errorf("10.0 should be alpha only: %+v", c)
	}
	if c := mc.Choices[1]; !c.All || len(c.Nodes) != 2 {
		t.Errorf("9.2 should be on all nodes: %+v", c)
	}
	if mc.Recommended != "pc-q35-9.2" {
		t.Errorf("recommended %q", mc.Recommended)
	}

	if err := m.CheckMachine(ctx, "alpha", vm, "pc-q35-9.0"); err != nil {
		t.Errorf("offered type refused: %v", err)
	}
	if err := m.CheckMachine(ctx, "alpha", vm, "pc-q35-11.1"); err == nil {
		t.Error("type the node lacks was accepted")
	}
	if err := m.CheckMachine(ctx, "alpha", vm, "pc-i440fx-9.2"); err == nil || !strings.Contains(err.Error(), "different board") {
		t.Errorf("family switch: %v", err)
	}
}
