package node

// Working with other virtdock instances.
//
// Every instance connects to every node, so any of them can serve a user's
// request (start a VM, open its console, migrate it). But only one, the
// node's owner, polls it: it samples the metrics, follows libvirt's events
// and journal, retries failed autostarts and raises the node's
// notifications. After each poll the owner sends the node's state to the
// others (topicNodeState), which keep it as a mirror: what they show is
// what the owner saw. Asking a mirror to refresh, recheck or expect
// downtime is passed on to the owner (topicNodeSignal).
//
// Owners are picked by cluster.Shard: spread over the instances, moved
// when one comes or goes. A single virtdock owns every node.
//
// Changes to shared state (nodes added in the UI, placement rules, jobs)
// are written to the database, then announced, and the other instances
// reload or apply them; see the handlers in SetCluster.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/store"
)

// Cluster topics of this package.
const (
	topicNodeState    = "node.state"    // nodeState: an owner's view of its node
	topicStateRequest = "node.hello"    // stateRequest: send me your nodes' state
	topicNodeSignal   = "node.signal"   // nodeSignal: for the node's owner
	topicNodes        = "nodes.changed" // nodeChange: a node was added, changed or removed
	topicPlacement    = "placement"     // the placement rules changed
	topicJob          = "job"           // jobRecord: a job started, progressed or ended
	topicJobCancel    = "job.cancel"    // jobCancel: cancel a job running elsewhere
	topicFailed       = "action.failed" // failedAction: an action failed in front of a user
)

// nodeShardPrefix names the leases on nodes: node/<id>.
const nodeShardPrefix = "node/"

// SetCluster makes the manager one of the instances in c. Call before
// c.Start and Start. Without it the manager runs alone, with a cluster
// of its own.
func (m *Manager) SetCluster(c *cluster.Cluster) {
	m.cl = c
	m.ownCluster = false
	m.shard = c.NewShard(nodeShardPrefix, m.ownershipChanged)

	c.Handle(topicNodeState, func(msg cluster.Message) {
		var s nodeState
		if decodeMsg(msg, &s) {
			if n, err := m.Get(s.ID); err == nil {
				n.applyState(s)
			}
		}
	})
	c.Handle(topicStateRequest, func(msg cluster.Message) {
		var r stateRequest
		if decodeMsg(msg, &r) {
			m.shareOwned(r.IDs)
		}
	})
	c.Handle(topicNodeSignal, func(msg cluster.Message) {
		var s nodeSignal
		if decodeMsg(msg, &s) {
			m.handleSignal(s)
		}
	})
	c.Handle(topicNodes, func(msg cluster.Message) {
		var ch nodeChange
		if decodeMsg(msg, &ch) {
			go m.syncNode(ch.ID)
		}
	})
	c.Handle(topicPlacement, func(cluster.Message) {
		go func() {
			m.loadPlacement()
			m.bus.PublishLocal("placement", nil)
		}()
	})
	c.Handle(topicJob, func(msg cluster.Message) {
		var r jobRecord
		if decodeMsg(msg, &r) {
			m.applyJob(r)
		}
	})
	c.Handle(topicJobCancel, func(msg cluster.Message) {
		var jc jobCancel
		if decodeMsg(msg, &jc) {
			m.cancelLocal(jc.ID)
		}
	})
	c.Handle(topicFailed, func(msg cluster.Message) {
		var f failedNote
		if decodeMsg(msg, &f) {
			m.hooks.recordFailed(f.Node, f.What, f.At)
		}
	})
	// Messages may have been lost: reload what's shared, and ask the
	// owners for their nodes' state.
	c.Handle(cluster.TopicResync, func(cluster.Message) {
		go m.resync()
	})
	c.OnLeader(m.reapJobs)
}

func decodeMsg(msg cluster.Message, v any) bool {
	if err := json.Unmarshal(msg.Data, v); err != nil {
		slog.Warn("cluster: dropping a message that doesn't decode", "topic", msg.Topic, "from", msg.From, "err", err)
		return false
	}
	return true
}

// Cluster returns the cluster this manager is part of.
func (m *Manager) Cluster() *cluster.Cluster { return m.cl }

// ownershipChanged is the shard telling this instance it gained or lost
// a node.
func (m *Manager) ownershipChanged(id string, owned bool) {
	n, err := m.Get(id)
	if err != nil {
		return
	}
	slog.Debug("node ownership", "node", id, "owned", owned)
	n.setOwner(owned)
}

// resync reloads the shared state after messages may have been lost.
func (m *Manager) resync() {
	m.syncNodes()
	m.loadPlacement()
	m.reloadJobs()
	m.bus.PublishLocal("placement", nil)
	m.cl.Send(topicStateRequest, stateRequest{})
}

// --- Node state: from the owner to the mirrors ---

// nodeState is what the owner of a node tells the others after a poll.
type nodeState struct {
	ID      string       `json:"id"`
	Status  Status       `json:"status"`
	Err     string       `json:"err,omitempty"`
	Since   time.Time    `json:"since"`
	Info    *hv.HostInfo `json:"info,omitempty"`
	Uptime  float64      `json:"uptime,omitempty"`
	Load    [3]float64   `json:"load"`
	Domains []hv.Domain  `json:"domains"`
	// Points are metric samples the mirrors don't have yet; VMPoints the
	// same per VM UUID.
	Points   []MetricPoint        `json:"points,omitempty"`
	VMPoints map[string][]VMPoint `json:"vmPoints,omitempty"`
}

// stateRequest asks the owners to send the state of these nodes now (all
// when IDs is empty), with their whole recent history: an instance that
// just started has none.
type stateRequest struct {
	IDs []string `json:"ids,omitempty"`
}

// shareOwned sends the state of the requested nodes this instance owns.
func (m *Manager) shareOwned(ids []string) {
	m.mu.RLock()
	var nodes []*Node
	for id, n := range m.nodes {
		if len(ids) == 0 || slices.Contains(ids, id) {
			nodes = append(nodes, n)
		}
	}
	m.mu.RUnlock()
	for _, n := range nodes {
		if n.isOwner() {
			n.share(true)
		}
	}
}

// share sends the node's state to the other instances; full includes the
// whole metric history in memory instead of what's new.
func (n *Node) share(full bool) {
	if n.peers == nil || n.peers.Alone() || !n.isOwner() {
		return
	}
	n.mu.Lock()
	s := nodeState{
		ID: n.cfg.ID, Status: n.status, Err: n.err, Since: n.since, Info: n.info,
		Uptime: n.uptime, Load: n.load, Domains: slices.Clone(n.domains),
	}
	since := n.sharedT
	if full {
		since = 0
	}
	i := sort.Search(len(n.history), func(i int) bool { return n.history[i].T > since })
	s.Points = slices.Clone(n.history[i:])
	for uuid, h := range n.vmHist {
		k := sort.Search(len(h), func(k int) bool { return h[k].T > n.sharedT })
		if k < len(h) {
			if s.VMPoints == nil {
				s.VMPoints = map[string][]VMPoint{}
			}
			s.VMPoints[uuid] = slices.Clone(h[k:])
		}
	}
	if l := len(n.history); l > 0 {
		n.sharedT = max(n.sharedT, n.history[l-1].T)
	}
	for _, h := range n.vmHist {
		if l := len(h); l > 0 {
			n.sharedT = max(n.sharedT, h[l-1].T)
		}
	}
	n.mu.Unlock()
	n.peers.Send(topicNodeState, s)
}

// applyState takes the owner's view of the node (this instance mirrors
// it) and tells this instance's browsers.
func (n *Node) applyState(s nodeState) {
	if n.isOwner() {
		return // from the previous owner, before the handover
	}
	n.mu.Lock()
	n.status, n.err, n.since = s.Status, s.Err, s.Since
	if s.Info != nil {
		n.info = s.Info
	}
	n.uptime, n.load, n.domains = s.Uptime, s.Load, s.Domains
	for _, p := range s.Points {
		n.history = appendPoint(n.history, p, n.histN, func(p MetricPoint) int64 { return p.T })
	}
	if n.vmHist == nil {
		n.vmHist = map[string][]VMPoint{}
	}
	for uuid, ps := range s.VMPoints {
		for _, p := range ps {
			n.vmHist[uuid] = appendPoint(n.vmHist[uuid], p, n.histN, func(p VMPoint) int64 { return p.T })
		}
	}
	known := map[string]bool{}
	for _, d := range n.domains {
		known[d.UUID] = true
	}
	for uuid := range n.vmHist {
		if !known[uuid] {
			delete(n.vmHist, uuid)
		}
	}
	n.mu.Unlock()
	n.bus.PublishLocal("node", n.Summary())
}

// appendPoint adds p to a history sorted by time, at most limit long.
// Points not newer than the last one are dropped: they arrived twice.
func appendPoint[P any](h []P, p P, limit int, t func(P) int64) []P {
	if l := len(h); l > 0 && t(h[l-1]) >= t(p) {
		return h
	}
	h = append(h, p)
	if len(h) > limit {
		h = h[len(h)-limit:]
	}
	return h
}

// --- Signals: from anyone to the owner ---

// nodeSignal asks a node's owner to do something only it does.
type nodeSignal struct {
	Node string `json:"node"`
	Kind string `json:"kind"` // refresh, recheck, downtime
	// VM is the domain whose definition changed (recheck).
	VM string `json:"vm,omitempty"`
	// For is how long the node will be gone on purpose (downtime).
	For time.Duration `json:"for,omitempty"`
}

func (m *Manager) handleSignal(s nodeSignal) {
	n, err := m.Get(s.Node)
	if err != nil || !n.isOwner() {
		return
	}
	switch s.Kind {
	case "refresh":
		n.pollNow()
	case "recheck":
		n.markRecheck(s.VM)
		n.pollNow()
	case "downtime":
		n.setPlannedDowntime(s.For)
	}
}

// failedNote is an action that failed in front of a user (hooks.echo),
// as sent to the other instances.
type failedNote struct {
	Node string    `json:"node"`
	What string    `json:"what"`
	At   time.Time `json:"at"`
}

// --- Ownership on the node ---

// peers is what a node needs from the cluster.
type peers interface {
	Alone() bool
	Send(topic string, v any)
}

func (n *Node) isOwner() bool { return n.owner.Load() }

// setOwner makes this instance poll the node (owned) or mirror it.
func (n *Node) setOwner(owned bool) {
	if n.owner.Swap(owned) == owned {
		return
	}
	select {
	case n.roleChanged <- struct{}{}:
	default:
	}
}

// signal sends s to the node's owner, unless that's this instance.
func (n *Node) signal(s nodeSignal) {
	if n.isOwner() || n.peers == nil {
		return
	}
	s.Node = n.cfg.ID
	n.peers.Send(topicNodeSignal, s)
}

// --- Nodes added, changed and removed elsewhere ---

// nodeChange says a node in the database changed; the others reload it.
type nodeChange struct {
	ID string `json:"id"`
}

// syncNodes makes this instance's UI-added nodes match the database.
func (m *Manager) syncNodes() {
	if m.configFile != "" {
		return
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	stored, err := store.ListJSON[config.NodeConfig](ctx, m.db, store.Nodes, nil)
	if err != nil {
		slog.Warn("reloading nodes from the database failed", "err", err)
		return
	}
	want := map[string]bool{}
	for _, nc := range stored {
		want[nc.ID] = true
		m.syncNode(nc.ID)
	}
	for _, s := range m.List() {
		if s.Source == "user" && !want[s.ID] {
			m.syncNode(s.ID)
		}
	}
}

// syncNode makes this instance's copy of a UI-added node match the
// database: add it, change it, or remove it.
func (m *Manager) syncNode(id string) {
	if m.configFile != "" {
		return
	}
	// One at a time, so two changes to a node in quick succession are
	// applied in order.
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	ctx, cancel := store.Ctx()
	defer cancel()
	nc, err := store.GetJSON[config.NodeConfig](ctx, m.db, store.Nodes, id)
	cur, curErr := m.Get(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if curErr == nil && cur.source == "user" {
			_ = m.removeLocal(id) // gone already is fine too
		}
	case err != nil:
		slog.Warn("reloading a node from the database failed", "node", id, "err", err)
	case curErr != nil:
		if err := m.add(nc, "user"); err != nil {
			slog.Warn("adding a node from another instance failed", "node", id, "err", err)
			return
		}
		m.bus.PublishLocal("node", m.summary(id))
	default:
		if err := m.apply(cur, nc); err != nil {
			slog.Warn("changing a node from another instance failed", "node", id, "err", err)
			return
		}
		m.bus.PublishLocal("node", m.summary(id))
	}
}

// summary returns the node's summary, or a zero one if it's gone.
func (m *Manager) summary(id string) Summary {
	n, err := m.Get(id)
	if err != nil {
		return Summary{ID: id}
	}
	return n.Summary()
}

// --- Jobs running elsewhere ---

// jobRecord is a job as stored and sent between instances: the API's Job
// plus who may cancel it and where it runs.
type jobRecord struct {
	Job
	Owner    string `json:"owner,omitempty"`    // user ID
	Instance string `json:"instance,omitempty"` // virtdock instance running it
}

// jobCancel asks the instance running a job to cancel it.
type jobCancel struct {
	ID string `json:"id"`
}

// reapEvery is how often the leader looks for jobs whose instance died.
const reapEvery = 15 * time.Second

// reapJobs runs on the leader: running jobs of instances that are gone
// (crashed, or killed before they finished) are marked as interrupted.
func (m *Manager) reapJobs(ctx context.Context) {
	tk := time.NewTicker(reapEvery)
	defer tk.Stop()
	for {
		m.reapOnce()
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
	}
}

func (m *Manager) reapOnce() {
	m.jobsMu.Lock()
	var dead []*Job
	for _, j := range m.jobs {
		if j.Status == "running" && j.instance != m.cl.ID() && !m.cl.Alive(j.instance) {
			dead = append(dead, j)
		}
	}
	m.jobsMu.Unlock()
	for _, j := range dead {
		m.jobsMu.Lock()
		if j.Status != "running" {
			m.jobsMu.Unlock()
			continue
		}
		j.Status, j.Error = "failed", "interrupted: the virtdock instance running it stopped"
		if j.Finished.IsZero() {
			j.Finished = time.Now()
		}
		rec := j.record()
		m.jobsMu.Unlock()
		slog.Warn("task interrupted: its virtdock instance is gone", "job", j.ID, "instance", rec.Instance)
		m.publishJob(rec)
		m.saveJob(rec, true)
	}
}
