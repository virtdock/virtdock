package node

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/hv"
)

// MachineChoice is a machine type a VM can be switched to.
type MachineChoice struct {
	Name string `json:"name"`
	// Nodes are the online nodes whose QEMU offers it.
	Nodes []string `json:"nodes"`
	// All is set when every online node offers it, so the VM can move
	// anywhere.
	All bool `json:"all"`
}

// MachineChoices lists the machine types of a VM's family (pc-q35-*,
// pc-i440fx-*, virt-* ...) that its node offers, newest first.
type MachineChoices struct {
	Current string          `json:"current"` // in the saved definition
	Choices []MachineChoice `json:"choices"`
	// Recommended is the newest machine type every online node offers.
	Recommended string `json:"recommended,omitempty"`
	// Unknown are online nodes whose machine types couldn't be read.
	Unknown []string `json:"unknown,omitempty"`
}

// machineFamily returns the part of a versioned machine type before its
// version ("pc-q35-" for "pc-q35-10.0"), or "" if it has no version.
func machineFamily(m string) string {
	i := strings.LastIndex(m, "-")
	if i < 0 || !machineVersionRe.MatchString(m[i+1:]) {
		return ""
	}
	return m[:i+1]
}

func (m *Manager) MachineChoices(ctx context.Context, nodeID, domain string) (MachineChoices, error) {
	n, err := m.Get(nodeID)
	if err != nil {
		return MachineChoices{}, err
	}
	x, err := n.Ext()
	if err != nil {
		return MachineChoices{}, err
	}
	raw, err := x.DomainXML(ctx, domain, true)
	if err != nil {
		return MachineChoices{}, err
	}
	info, err := hv.DomainOS(raw)
	if err != nil {
		return MachineChoices{}, err
	}
	out := MachineChoices{Current: info.Machine, Choices: []MachineChoice{}}
	family := machineFamily(info.Machine)
	if family == "" || info.Arch == "" {
		return out, nil
	}

	// Each online node's machine types of this family.
	type result struct {
		name     string
		machines []string
		err      error
	}
	var nodes []*Node
	for _, s := range m.List() {
		if s.Status == StatusOnline {
			if o, err := m.Get(s.ID); err == nil {
				nodes = append(nodes, o)
			}
		}
	}
	results := make([]result, len(nodes))
	var wg sync.WaitGroup
	for i, o := range nodes {
		wg.Go(func() {
			r := result{name: o.cfg.Name}
			defer func() { results[i] = r }()
			ox, err := o.Ext()
			if err != nil {
				r.err = err
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			caps, err := ox.Capabilities(cctx)
			if err != nil {
				r.err = err
				return
			}
			all, err := hv.Machines(caps, info.Arch)
			if err != nil {
				r.err = err
				return
			}
			for _, mt := range all {
				if machineFamily(mt) == family {
					r.machines = append(r.machines, mt)
				}
			}
		})
	}
	wg.Wait()

	var own []string
	known := 0
	for i, r := range results {
		if r.err != nil {
			out.Unknown = append(out.Unknown, r.name)
			continue
		}
		known++
		if nodes[i] == n {
			own = r.machines
		}
	}
	if own == nil {
		return out, fmt.Errorf("could not read the machine types of %s", n.cfg.Name)
	}
	slices.SortFunc(own, func(a, b string) int {
		return compareVersions(strings.TrimPrefix(b, family), strings.TrimPrefix(a, family))
	})
	for _, mt := range own {
		c := MachineChoice{Name: mt, Nodes: []string{}}
		for _, r := range results {
			if r.err == nil && slices.Contains(r.machines, mt) {
				c.Nodes = append(c.Nodes, r.name)
			}
		}
		c.All = len(c.Nodes) == known
		if c.All && out.Recommended == "" {
			out.Recommended = mt
		}
		out.Choices = append(out.Choices, c)
	}
	return out, nil
}

// CheckMachine reports an error unless the VM's node offers machine type mt
// in the VM's family. Switching families (q35 and i440fx) would change the
// VM's whole board, which the guest's devices and addresses don't survive.
func (m *Manager) CheckMachine(ctx context.Context, nodeID, domain, mt string) error {
	mc, err := m.MachineChoices(ctx, nodeID, domain)
	if err != nil {
		return err
	}
	if mt == mc.Current || slices.ContainsFunc(mc.Choices, func(c MachineChoice) bool { return c.Name == mt }) {
		return nil
	}
	if f := machineFamily(mc.Current); f != "" && machineFamily(mt) != f {
		return fmt.Errorf("machine type %s is a different board than %s; change it in the XML if you really mean to", mt, mc.Current)
	}
	return fmt.Errorf("this node's QEMU does not offer machine type %s", mt)
}
