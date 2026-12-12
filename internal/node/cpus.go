package node

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/hv"
)

// CPUChoice is a named CPU model a VM on a node can use.
type CPUChoice struct {
	Name string `json:"name"`
	// Nodes are the online nodes whose CPU can run it.
	Nodes []string `json:"nodes"`
	// All is set when every online node can run it, so the VM can
	// live-migrate anywhere.
	All bool `json:"all"`
}

// HostCPUInfo is the CPU of one node, as the named model closest to it.
type HostCPUInfo struct {
	Node   string `json:"node"`
	Model  string `json:"model"`
	Vendor string `json:"vendor,omitempty"`
}

// CPUChoices lists the named CPU models a node can run, newest first, and
// which other nodes can run them too.
type CPUChoices struct {
	Hosts   []HostCPUInfo `json:"hosts"`
	Choices []CPUChoice   `json:"choices"`
	// Recommended is the newest model every online node can run: the most
	// a VM gets while it can still live-migrate between all of them.
	Recommended string `json:"recommended,omitempty"`
	// Unknown are online nodes whose CPUs couldn't be read.
	Unknown []string `json:"unknown,omitempty"`
}

// nodeCPU is one node's CPU as read for a VM's architecture and machine.
type nodeCPU struct {
	node *Node
	cpu  hv.HostCPU
	err  error
}

// onlineNodes returns the nodes that are connected now.
func (m *Manager) onlineNodes() []*Node {
	var out []*Node
	for _, s := range m.List() {
		if s.Status == StatusOnline {
			if n, err := m.Get(s.ID); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// hostCPU reads a node's CPU offer (domain capabilities).
func hostCPU(ctx context.Context, n *Node, arch, machine string) (hv.HostCPU, error) {
	x, err := n.Ext()
	if err != nil {
		return hv.HostCPU{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dc, err := x.DomainCapabilities(ctx, arch, machine, "kvm")
	if err != nil {
		return hv.HostCPU{}, err
	}
	return hv.ParseHostCPU(dc)
}

// hostCPUs reads the CPUs of the given nodes in parallel.
func hostCPUs(ctx context.Context, nodes []*Node, arch, machine string) []nodeCPU {
	out := make([]nodeCPU, len(nodes))
	var wg sync.WaitGroup
	for i, n := range nodes {
		wg.Go(func() {
			c, err := hostCPU(ctx, n, arch, machine)
			out[i] = nodeCPU{node: n, cpu: c, err: err}
		})
	}
	wg.Wait()
	return out
}

// usableOn reports whether a host can run a named model.
func usableOn(c hv.HostCPU, model string) bool {
	u, _ := c.Usable(model)
	return u == "yes"
}

// commonCPU returns the newest named model all the given hosts can run.
func commonCPU(hosts ...hv.HostCPU) string {
	if len(hosts) == 0 {
		return ""
	}
	var common []hv.CPUModel
	for _, m := range hosts[0].Models {
		if !slices.ContainsFunc(hosts, func(h hv.HostCPU) bool { return !usableOn(h, m.Name) }) {
			common = append(common, m)
		}
	}
	return hv.BestCPUFor(common, sharedVendor(hosts...))
}

// sharedVendor is the CPU vendor of all the hosts, or "" when they differ.
func sharedVendor(hosts ...hv.HostCPU) string {
	v := ""
	for i, h := range hosts {
		if i == 0 {
			v = h.Vendor
		} else if !strings.EqualFold(v, h.Vendor) {
			return ""
		}
	}
	return v
}

// CPUChoices lists the CPU models a VM on the node can use. arch and
// machine are the VM's ("" for the host's defaults).
func (m *Manager) CPUChoices(ctx context.Context, nodeID, arch, machine string) (CPUChoices, error) {
	n, err := m.Get(nodeID)
	if err != nil {
		return CPUChoices{}, err
	}
	nodes := m.onlineNodes()
	if !slices.Contains(nodes, n) {
		nodes = append(nodes, n)
	}
	results := hostCPUs(ctx, nodes, arch, machine)
	out := CPUChoices{Hosts: []HostCPUInfo{}, Choices: []CPUChoice{}}
	var own *hv.HostCPU
	var known []hv.HostCPU
	for i, r := range results {
		if r.err != nil {
			out.Unknown = append(out.Unknown, r.node.cfg.Name)
			continue
		}
		known = append(known, r.cpu)
		out.Hosts = append(out.Hosts, HostCPUInfo{Node: r.node.cfg.Name, Model: r.cpu.Model, Vendor: r.cpu.Vendor})
		if r.node == n {
			own = &results[i].cpu
		}
	}
	if own == nil {
		return out, fmt.Errorf("could not read the CPU of %s", n.cfg.Name)
	}
	for _, mdl := range own.Models {
		if mdl.Usable != "yes" || mdl.Deprecated {
			continue
		}
		c := CPUChoice{Name: mdl.Name, Nodes: []string{}}
		for _, r := range results {
			if r.err == nil && usableOn(r.cpu, mdl.Name) {
				c.Nodes = append(c.Nodes, r.node.cfg.Name)
			}
		}
		c.All = len(c.Nodes) == len(known)
		out.Choices = append(out.Choices, c)
	}
	vendor := sharedVendor(known...)
	slices.SortStableFunc(out.Choices, func(a, b CPUChoice) int {
		if r := cmp.Compare(hv.CPURankFor(b.Name, vendor), hv.CPURankFor(a.Name, vendor)); r != 0 {
			return r
		}
		return strings.Compare(a.Name, b.Name)
	})
	out.Recommended = commonCPU(known...)
	return out, nil
}

// CheckCPUModel reports an error unless the node's CPU can run the model.
func (m *Manager) CheckCPUModel(ctx context.Context, nodeID, arch, machine, model string) error {
	n, err := m.Get(nodeID)
	if err != nil {
		return err
	}
	c, err := hostCPU(ctx, n, arch, machine)
	if err != nil {
		return fmt.Errorf("could not read the CPU of %s: %w", n.cfg.Name, err)
	}
	switch u, known := c.Usable(model); {
	case !known:
		return fmt.Errorf("%s's QEMU doesn't know CPU model %q", n.cfg.Name, model)
	case u != "yes":
		return fmt.Errorf("%s's CPU (%s) can't run CPU model %s", n.cfg.Name, c.Model, model)
	}
	return nil
}

// cpuIssues checks that a VM's CPU works on the target. A running VM keeps
// its CPU while it moves, so the target must offer exactly the same; a
// shut-off VM gets its CPU anew when it starts there.
func cpuIssues(src, dst hv.HostCPU, vm hv.DomainCPU, running bool, srcName, dstName string) []PlanIssue {
	var issues []PlanIssue
	add := func(level, format string, a ...any) {
		issues = append(issues, PlanIssue{Level: level, Msg: fmt.Sprintf(format, a...)})
	}
	advice := func() string {
		if c := commonCPU(src, dst); c != "" {
			return fmt.Sprintf(" Shut the VM down, set its CPU to the named model %s (the newest both nodes run, in Settings → General → CPU model), and start it again; or shut it down and migrate it offline.", c)
		}
		return " Shut it down and migrate it offline; it gets the target's CPU when it starts there."
	}
	switch vm.Mode {
	case "host-passthrough", "maximum":
		if !running {
			return nil
		}
		switch {
		case src.Model == "" || dst.Model == "":
		case src.Vendor != dst.Vendor || src.Model != dst.Model:
			add("error", "The VM uses %s: it sees %s's own CPU (%s), and %s has a different one (%s). A live migration fails (often as \"Channel error\" or \"Failed to set special registers\").%s",
				vm.Mode, srcName, src.Model, dstName, dst.Model, advice())
		default:
			if missing := slices.DeleteFunc(slices.Clone(src.Features), func(f string) bool { return slices.Contains(dst.Features, f) }); len(missing) > 0 {
				add("warn", "The VM uses %s, and %s's CPU has features %s's lacks (%s), so a live migration may fail.%s",
					vm.Mode, srcName, dstName, strings.Join(missing, ", "), advice())
			}
		}
	case "custom", "host-model":
		model := vm.Model
		if vm.Mode == "host-model" {
			if !running {
				return nil // chosen anew when it starts on the target
			}
			if model == "" {
				model = src.Model
			}
		}
		if model == "" {
			return nil
		}
		switch u, known := dst.Usable(model); {
		case !known:
			add("error", "%s's QEMU doesn't know the VM's CPU model %s.", dstName, model)
		case u == "no":
			msg := fmt.Sprintf("%s's CPU (%s) can't run the VM's CPU model %s, so the VM can't run there.", dstName, dst.Model, model)
			if running {
				msg += advice()
			} else if c := commonCPU(src, dst); c != "" {
				msg += fmt.Sprintf(" Set its CPU to %s, which both nodes run (Settings → General → CPU model).", c)
			}
			add("error", "%s", msg)
		case u != "yes":
			add("warn", "libvirt can't tell whether %s's CPU runs the VM's CPU model %s.", dstName, model)
		}
	}
	return issues
}
