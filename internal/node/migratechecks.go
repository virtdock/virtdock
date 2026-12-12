package node

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/hv"
)

// networkIssues checks that the networks, bridges and host interfaces the
// VM's NICs use exist on the target. ifaces is nil when the target's
// interfaces couldn't be read; bridges and direct NICs aren't checked then.
func networkIssues(domXML string, nets []hv.NetworkState, ifaces []string, dstName string) []PlanIssue {
	var dom libvirtxml.Domain
	if dom.Unmarshal(domXML) != nil || dom.Devices == nil {
		return nil
	}
	active := map[string]bool{}
	for _, n := range nets {
		var nx libvirtxml.Network
		if nx.Unmarshal(n.XML) == nil {
			active[nx.Name] = n.Active
			// A running network on a host bridge (forward mode bridge) means
			// the bridge exists, whatever the interface list says.
			if n.Active && nx.Bridge != nil && nx.Bridge.Name != "" && ifaces != nil && !slices.Contains(ifaces, nx.Bridge.Name) {
				ifaces = append(slices.Clip(ifaces), nx.Bridge.Name)
			}
		}
	}
	var issues []PlanIssue
	seen := map[string]bool{}
	add := func(key, format string, a ...any) {
		if !seen[key] {
			seen[key] = true
			issues = append(issues, PlanIssue{Level: "error", Msg: fmt.Sprintf(format, a...)})
		}
	}
	for _, i := range dom.Devices.Interfaces {
		s := i.Source
		switch {
		case s == nil:
		case s.Network != nil:
			on, ok := active[s.Network.Network]
			switch {
			case !ok:
				add("net:"+s.Network.Network, "The VM is connected to network %q, which %s doesn't have. Create it there first, with the same name (the node's Networks tab).", s.Network.Network, dstName)
			case !on:
				add("net:"+s.Network.Network, "Network %q on %s isn't running. Start it there first.", s.Network.Network, dstName)
			}
		case s.Bridge != nil && ifaces != nil:
			if !slices.Contains(ifaces, s.Bridge.Bridge) {
				add("if:"+s.Bridge.Bridge, "The VM is connected to bridge %s, which %s doesn't have. Create the bridge there first, with the same name.", s.Bridge.Bridge, dstName)
			}
		case s.Direct != nil && ifaces != nil:
			if !slices.Contains(ifaces, s.Direct.Dev) {
				add("if:"+s.Direct.Dev, "The VM uses host interface %s directly (macvtap), and %s has no interface by that name.", s.Direct.Dev, dstName)
			}
		}
	}
	return issues
}

// secLabelIssues warns about security labels set by hand for a driver the
// target doesn't have. virtdock drops them on the way (StripSecLabels), so
// the target applies its own default label instead of the chosen one.
func secLabelIssues(domXML string, dstModels []string, dstName string) []PlanIssue {
	var dom libvirtxml.Domain
	if dom.Unmarshal(domXML) != nil {
		return nil
	}
	var issues []PlanIssue
	for _, l := range dom.SecLabel {
		if l.Type == "static" && l.Model != "" && !slices.Contains(dstModels, l.Model) {
			issues = append(issues, PlanIssue{Level: "warn", Msg: fmt.Sprintf(
				"The VM has a %s security label set by hand, and %s doesn't use %s. virtdock leaves the label out, so %s confines the VM with its own default instead.",
				l.Model, dstName, l.Model, dstName)})
		}
	}
	return issues
}

// moreIssues runs the checks beyond disks and machine type: CPU, networks,
// security labels and placement rules.
func (m *Manager) moreIssues(ctx context.Context, src, dst *Node, domain, inactiveXML string) []PlanIssue {
	info, _ := hv.DomainOS(inactiveXML)
	cur, _ := src.Domain(domain)
	running := cur.State == "running" || cur.State == "paused" || cur.State == "blocked"
	de, err := dst.Ext()
	if err != nil {
		return nil
	}

	var (
		wg             sync.WaitGroup
		srcCPU, dstCPU hv.HostCPU
		srcErr, dstErr error
		nets           []hv.NetworkState
		netErr         error
		ifaces         []string
		dstModels      []string
		liveXML        = inactiveXML
		cctx, cancel   = context.WithTimeout(ctx, 15*time.Second)
	)
	defer cancel()
	wg.Go(func() { srcCPU, srcErr = hostCPU(cctx, src, info.Arch, info.Machine) })
	wg.Go(func() { dstCPU, dstErr = hostCPU(cctx, dst, info.Arch, info.Machine) })
	wg.Go(func() { nets, netErr = de.Networks(cctx) })
	wg.Go(func() {
		if l, ok := de.(hv.InterfaceLister); ok {
			if got, err := l.HostInterfaces(cctx); err == nil {
				ifaces = got
			}
		}
	})
	wg.Go(func() {
		if caps, err := de.Capabilities(cctx); err == nil {
			dstModels, _ = hv.SecModels(caps)
		}
	})
	if running {
		wg.Go(func() {
			if se, err := src.Ext(); err == nil {
				if x, err := se.DomainXML(cctx, domain, false); err == nil {
					liveXML = x
				}
			}
		})
	}
	wg.Wait()

	var issues []PlanIssue
	if srcErr == nil && dstErr == nil {
		if vcpu, err := hv.ParseDomainCPU(liveXML); err == nil {
			issues = append(issues, cpuIssues(srcCPU, dstCPU, vcpu, running, src.cfg.Name, dst.cfg.Name)...)
		}
	}
	if netErr == nil {
		issues = append(issues, networkIssues(inactiveXML, nets, ifaces, dst.cfg.Name)...)
	}
	if dstModels != nil {
		issues = append(issues, secLabelIssues(liveXML, dstModels, dst.cfg.Name)...)
	}
	issues = append(issues, m.placementIssues(domain, dst)...)
	return issues
}
