package node

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/virtdock/virtdock/internal/store"
)

// PlacementRule keeps VMs on different nodes, so one node going down takes
// at most one of them (the members of a cluster, a primary and its
// replica...). VMs are named: a name stays the same when a VM migrates.
type PlacementRule struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	VMs  []string `json:"vms"`
	// Strict: migrations that would break the rule are refused. Otherwise
	// virtdock warns, so maintenance on a small cluster can still put two
	// of them on one node for a while.
	Strict bool `json:"strict"`
}

// PlacementStatus is a rule with where its VMs are now.
type PlacementStatus struct {
	PlacementRule
	Where []VMWhere `json:"where"`
	// Broken lists the nodes that have more than one of the rule's VMs.
	Broken []string `json:"broken"`
}

// VMWhere is where a VM of a rule is: the node it runs on, or the node it
// is defined on when it is shut off. Node is "" when no online node has it.
type VMWhere struct {
	VM      string `json:"vm"`
	Node    string `json:"node,omitempty"` // node ID
	Running bool   `json:"running"`
}

// Placement rules are kept in the database (collection placement).

func (m *Manager) loadPlacement() {
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	m.loadPlacementLocked()
}

// loadPlacementLocked reads the rules; the ones in memory stay if the
// database can't be read. Call with placeMu held.
func (m *Manager) loadPlacementLocked() {
	ctx, cancel := store.Ctx()
	defer cancel()
	rules, err := store.ListJSON[PlacementRule](ctx, m.db, store.Placement, func(id string, err error) {
		slog.Warn("skipping a placement rule that doesn't decode", "rule", id, "err", err)
	})
	if err != nil {
		slog.Warn("placement rules unreadable", "err", err)
		return
	}
	m.placement = rules
}

// savePlacementRule stores rule r, or deletes rule id when r is nil.
func (m *Manager) savePlacementRule(id string, r *PlacementRule) error {
	ctx, cancel := store.Ctx()
	defer cancel()
	if r == nil {
		return m.db.Delete(ctx, store.Placement, id)
	}
	return store.PutJSON(ctx, m.db, store.Placement, id, r)
}

// PlacementRules returns the rules.
func (m *Manager) PlacementRules() []PlacementRule {
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	out := make([]PlacementRule, len(m.placement))
	for i, r := range m.placement {
		r.VMs = slices.Clone(r.VMs)
		out[i] = r
	}
	return out
}

// ErrNoRule is returned for an unknown rule ID.
var ErrNoRule = errors.New("no such placement rule")

func cleanRule(r PlacementRule) (PlacementRule, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 80 {
		return r, errors.New("give the rule a name (at most 80 characters)")
	}
	var vms []string
	for _, v := range r.VMs {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(vms, v) {
			vms = append(vms, v)
		}
	}
	if len(vms) < 2 {
		return r, errors.New("a rule needs at least two VMs")
	}
	if len(vms) > 64 {
		return r, errors.New("a rule can have at most 64 VMs")
	}
	r.VMs = vms
	return r, nil
}

// SavePlacementRule adds a rule (empty ID) or replaces the one with its ID.
func (m *Manager) SavePlacementRule(r PlacementRule) (PlacementRule, error) {
	r, err := cleanRule(r)
	if err != nil {
		return r, err
	}
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	m.loadPlacementLocked() // another instance may have changed them
	if slices.ContainsFunc(m.placement, func(o PlacementRule) bool { return o.Name == r.Name && o.ID != r.ID }) {
		return r, fmt.Errorf("there is already a rule called %q", r.Name)
	}
	prev := slices.Clone(m.placement)
	if r.ID == "" {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		r.ID = hex.EncodeToString(b)
		m.placement = append(m.placement, r)
	} else {
		i := slices.IndexFunc(m.placement, func(o PlacementRule) bool { return o.ID == r.ID })
		if i < 0 {
			return r, ErrNoRule
		}
		m.placement[i] = r
	}
	if err := m.savePlacementRule(r.ID, &r); err != nil {
		m.placement = prev
		return r, fmt.Errorf("saving the rules: %w", err)
	}
	m.cl.Send(topicPlacement, nil)
	return r, nil
}

// DeletePlacementRule removes a rule.
func (m *Manager) DeletePlacementRule(id string) error {
	m.placeMu.Lock()
	defer m.placeMu.Unlock()
	m.loadPlacementLocked()
	i := slices.IndexFunc(m.placement, func(o PlacementRule) bool { return o.ID == id })
	if i < 0 {
		return ErrNoRule
	}
	prev := slices.Clone(m.placement)
	m.placement = slices.Delete(m.placement, i, i+1)
	if err := m.savePlacementRule(id, nil); err != nil {
		m.placement = prev
		return fmt.Errorf("saving the rules: %w", err)
	}
	m.cl.Send(topicPlacement, nil)
	return nil
}

// vmLocations maps VM names to where they are: the node running them, else
// the first node that has them defined.
func (m *Manager) vmLocations() map[string]VMWhere {
	out := map[string]VMWhere{}
	for _, n := range m.onlineNodes() {
		for _, d := range n.Domains() {
			run := d.State == "running" || d.State == "paused" || d.State == "blocked"
			if have, ok := out[d.Name]; !ok || (run && !have.Running) {
				out[d.Name] = VMWhere{VM: d.Name, Node: n.cfg.ID, Running: run}
			}
		}
	}
	return out
}

// PlacementStatus returns the rules with where their VMs are, and the
// nodes where a rule is broken.
func (m *Manager) PlacementStatus() []PlacementStatus {
	where := m.vmLocations()
	out := []PlacementStatus{}
	for _, r := range m.PlacementRules() {
		s := PlacementStatus{PlacementRule: r, Where: []VMWhere{}, Broken: []string{}}
		count := map[string]int{}
		for _, vm := range r.VMs {
			w, ok := where[vm]
			if !ok {
				w = VMWhere{VM: vm}
			}
			s.Where = append(s.Where, w)
			if w.Node != "" {
				count[w.Node]++
			}
		}
		for node, c := range count {
			if c > 1 {
				s.Broken = append(s.Broken, node)
			}
		}
		slices.Sort(s.Broken)
		out = append(out, s)
	}
	return out
}

// placementIssues reports the rules a VM would break on the target: other
// VMs of the same rule that are already there.
func (m *Manager) placementIssues(vm string, dst *Node) []PlanIssue {
	var issues []PlanIssue
	var there []string
	for _, d := range dst.Domains() {
		there = append(there, d.Name)
	}
	for _, r := range m.PlacementRules() {
		if !slices.Contains(r.VMs, vm) {
			continue
		}
		var others []string
		for _, o := range r.VMs {
			if o != vm && slices.Contains(there, o) {
				others = append(others, o)
			}
		}
		if len(others) == 0 {
			continue
		}
		level, how := "warn", "It's a preferred rule, so the migration is allowed."
		if r.Strict {
			level, how = "error", "It's a required rule, so virtdock refuses this migration. Pick another node, or change the rule."
		}
		issues = append(issues, PlanIssue{Level: level, Msg: fmt.Sprintf(
			"Placement rule %q keeps %s on different nodes, and %s already has %s. %s",
			r.Name, strings.Join(r.VMs, ", "), dst.Name(), strings.Join(others, ", "), how)})
	}
	return issues
}

// checkPlacement refuses a migration that breaks a required rule.
func (m *Manager) checkPlacement(vm string, dst *Node) error {
	for _, is := range m.placementIssues(vm, dst) {
		if is.Level == "error" {
			return errors.New(is.Msg)
		}
	}
	return nil
}
