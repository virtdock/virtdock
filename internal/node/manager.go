package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/notifications"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/transport"
)

var ErrNotFound = errors.New("not found")

// Manager owns all nodes. Nodes come from the config file (read only) or are
// added at runtime through the API and kept in the database.
type Manager struct {
	cfg *config.Config
	bus *events.Bus
	db  store.Store
	ctx context.Context
	// configFile, when set, is the node store instead of the database.
	configFile string
	// history keeps metric averages in the database (nil: off).
	history *history.Recorder
	// hostKeys is where SSH host keys trusted on first use go (nil: the
	// known_hosts file only).
	hostKeys *transport.HostKeys

	mu    sync.RWMutex
	nodes map[string]*Node
	order []string

	jobsMu sync.Mutex
	jobs   []*Job
	// jobCtx is the parent of running jobs. It isn't Start's ctx, so an
	// instance that is shutting down can let its jobs finish (Drain).
	jobCtx    context.Context
	jobCancel context.CancelFunc
	jobsWG    sync.WaitGroup
	draining  atomic.Bool

	// cl is the cluster of virtdock instances this one belongs to (one
	// of its own unless SetCluster); shard says which nodes it polls.
	cl         *cluster.Cluster
	ownCluster bool
	shard      *cluster.Shard
	syncMu     sync.Mutex // see syncNode

	placeMu   sync.Mutex
	placement []PlacementRule

	hooks *hooks
}

// NewManager creates the manager. st keeps the nodes added in the UI, the
// task history and placement rules.
func NewManager(cfg *config.Config, bus *events.Bus, st store.Store) *Manager {
	m := &Manager{cfg: cfg, bus: bus, db: st, nodes: map[string]*Node{}}
	m.hooks = &hooks{autostart: cfg.AutostartRetry == nil || *cfg.AutostartRetry, elsewhere: m.runningElsewhere}
	m.SetCluster(cluster.New(cluster.NewMemory(), cluster.Member{}, 0))
	m.ownCluster = true // started and stopped with the manager
	m.jobCtx, m.jobCancel = context.WithCancel(context.Background())
	return m
}

// runningElsewhere names the node, other than node, on which a VM with
// this UUID is running or paused, as last seen.
func (m *Manager) runningElsewhere(node, uuid string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id, n := range m.nodes {
		if id == node || uuid == "" {
			continue
		}
		for _, d := range n.Domains() {
			if d.UUID == uuid && (d.State == "running" || d.State == "paused") {
				return n.Name()
			}
		}
	}
	return ""
}

// SetHistory makes the nodes record metric averages in r. Call before
// Start.
func (m *Manager) SetHistory(r *history.Recorder) { m.history = r }

// Bus is the event bus the manager publishes on.
func (m *Manager) Bus() *events.Bus { return m.bus }

// SetHostKeys shares the SSH host keys virtdock trusts itself through hk.
// Call before Start.
func (m *Manager) SetHostKeys(hk *transport.HostKeys) { m.hostKeys = hk }

// UseConfigFile makes the config file at path the node store: nodes added
// or removed in the UI are written to its nodes: list (see
// config.SaveNodes), nodes from it can be removed in the UI, and the
// database is not used for nodes. Call before Start. Meant for
// development (`make dev`); by default the config file is read-only.
func (m *Manager) UseConfigFile(path string) { m.configFile = path }

// Start launches connection loops for all configured and stored nodes.
//
// ctx should outlive the shutdown signal until Drain is done: the jobs
// that drain use the nodes' connections.
func (m *Manager) Start(ctx context.Context) error {
	m.ctx = ctx
	if m.ownCluster {
		if err := m.cl.Start(ctx); err != nil {
			return err
		}
		go func() {
			<-ctx.Done()
			// Leaving runs after ctx ended, so it can't use ctx itself.
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			m.cl.Stop(sctx)
		}()
	}
	m.loadJobs()
	m.loadPlacement()
	source := "config"
	if m.configFile != "" {
		source = "user" // editable: the config file is the store
	}
	for _, nc := range m.cfg.Nodes {
		if err := m.add(nc, source); err != nil {
			return fmt.Errorf("node %s: %w", nc.ID, err)
		}
	}
	if m.configFile != "" {
		return nil
	}
	sctx, cancel := store.Ctx()
	defer cancel()
	stored, err := store.ListJSON[config.NodeConfig](sctx, m.db, store.Nodes, func(id string, err error) {
		m.bus.Log("error", id, "virtdock", "skipping stored node: "+err.Error())
	})
	if err != nil {
		return fmt.Errorf("reading nodes from the database: %w", err)
	}
	for _, nc := range stored {
		if err := m.add(nc, "user"); err != nil {
			m.bus.Log("error", nc.ID, "virtdock", "skipping stored node: "+err.Error())
			m.notifyBackground(nc.ID, notifications.Subject{Type: "node", Name: nc.ID}, "Node "+nc.ID+" wasn't loaded", err.Error())
		}
	}
	// What the other instances' nodes look like now, instead of after
	// their next poll.
	m.cl.Send(topicStateRequest, stateRequest{})
	return nil
}

func (m *Manager) add(nc config.NodeConfig, source string) error {
	n, err := newNode(nc, source, m.cfg, m.bus, m.hostKeys)
	if err != nil {
		return err
	}
	n.hooks, n.rec, n.peers = m.hooks, m.history, m.cl
	m.mu.Lock()
	if _, exists := m.nodes[nc.ID]; exists {
		m.mu.Unlock()
		return fmt.Errorf("node id %q already exists", nc.ID)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	n.cancel = cancel
	m.nodes[nc.ID] = n
	m.order = append(m.order, nc.ID)
	m.mu.Unlock()
	m.shard.Add(ctx, nc.ID) // owned or not, before it connects
	go n.run(ctx)
	return nil
}

func (m *Manager) List() []Summary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Summary, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.nodes[id].Summary())
	}
	return out
}

func (m *Manager) Get(id string) (*Node, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.nodes[id]
	if !ok {
		return nil, ErrNotFound
	}
	return n, nil
}

// Add registers a node at runtime and persists it.
func (m *Manager) Add(nc config.NodeConfig) (Summary, error) {
	if nc.URI == "" {
		return Summary{}, errors.New("uri is required")
	}
	if _, err := transport.ParseURI(nc.URI); err != nil {
		return Summary{}, err
	}
	if nc.Name == "" {
		nc.Name = nc.URI
	}
	if nc.ID == "" {
		nc.ID = config.Slug(nc.Name)
	}
	if nc.ID == "" {
		return Summary{}, errors.New("invalid name")
	}
	if err := m.add(nc, "user"); err != nil {
		return Summary{}, err
	}
	if err := m.persist(nc.ID); err != nil {
		return Summary{}, err
	}
	m.cl.Send(topicNodes, nodeChange{ID: nc.ID})
	m.bus.Log("info", nc.ID, "virtdock", "Node "+nc.Name+" added")
	n, _ := m.Get(nc.ID)
	return n.Summary(), nil
}

func (m *Manager) Remove(id string) error {
	n, err := m.Get(id)
	if err != nil {
		return err
	}
	if n.source == "config" {
		return errors.New("node is defined in the config file; remove it there")
	}
	if err := m.removeLocal(id); err != nil {
		return err
	}
	m.bus.Log("info", id, "virtdock", "Node "+n.Name()+" removed")
	if err := m.persist(id); err != nil {
		return err
	}
	m.cl.Send(topicNodes, nodeChange{ID: id})
	return nil
}

// removeLocal stops this instance's connection to the node and forgets
// it. The database is the caller's business.
func (m *Manager) removeLocal(id string) error {
	m.mu.Lock()
	n, ok := m.nodes[id]
	if !ok {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.nodes, id)
	for i, x := range m.order {
		if x == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	m.shard.Remove(m.ctx, id)
	n.cancel()
	n.t.Close()
	m.bus.PublishLocal("node.removed", map[string]string{"id": id})
	return nil
}

// ErrBusy: the node is in a running job, such as a migration.
var ErrBusy = errors.New("busy")

// busyError says which job; errors.Is(err, ErrBusy) matches it.
type busyError struct{ msg string }

func (e busyError) Error() string        { return e.msg }
func (e busyError) Is(target error) bool { return target == ErrBusy }

// Update changes a node's settings; its ID, and so its URL, placement
// rules and history, stay. Name, description, migration URI and the
// autostart retry change in place; a new URI or identity file reconnects
// it (not while a migration on it runs).
func (m *Manager) Update(id string, u config.NodeConfig) (Summary, error) {
	m.mu.RLock()
	n, ok := m.nodes[id]
	m.mu.RUnlock()
	if !ok {
		return Summary{}, ErrNotFound
	}
	if n.source == "config" {
		return Summary{}, errors.New("node is defined in the config file; change it there")
	}
	old := n.Config()
	if u.URI == "" {
		u.URI = old.URI
	}
	if u.Name = strings.TrimSpace(u.Name); u.Name == "" {
		u.Name = u.URI
	}
	if _, err := transport.ParseURI(u.URI); err != nil {
		return Summary{}, err
	}
	if m.nameTaken(id, u.Name) {
		return Summary{}, fmt.Errorf("another node is called %s", u.Name)
	}
	next := old
	next.Name, next.Description, next.MigrationURI, next.AutostartRetry = u.Name, strings.TrimSpace(u.Description), strings.TrimSpace(u.MigrationURI), u.AutostartRetry
	next.URI, next.IdentityFile = u.URI, strings.TrimSpace(u.IdentityFile)

	if next.URI != old.URI || next.IdentityFile != old.IdentityFile {
		if err := m.checkIdle(n); err != nil {
			return Summary{}, err
		}
	}
	if err := m.apply(n, next); err != nil {
		return Summary{}, err
	}
	if err := m.persist(id); err != nil {
		return Summary{}, err
	}
	m.cl.Send(topicNodes, nodeChange{ID: id})
	msg := "Node " + next.Name + " changed"
	if old.Name != next.Name {
		msg = "Node " + old.Name + " renamed to " + next.Name
	}
	m.bus.Log("info", id, "virtdock", msg)
	cur, err := m.Get(id)
	if err != nil {
		return Summary{}, err
	}
	sum := cur.Summary()
	m.bus.PublishLocal("node", sum)
	return sum, nil
}

// apply gives the node the settings next: in place, or with a new
// connection when the URI or identity changed.
func (m *Manager) apply(n *Node, next config.NodeConfig) error {
	old := n.Config()
	if next.URI == old.URI && next.IdentityFile == old.IdentityFile {
		n.cfgMu.Lock()
		n.cfg = next
		n.cfgMu.Unlock()
		return nil
	}
	return m.reconnect(n, next)
}

// checkIdle refuses while a job runs on the node, on any instance.
func (m *Manager) checkIdle(n *Node) error {
	id := n.ID()
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	for _, j := range m.jobs {
		if j.Status == "running" && (j.Node == id || j.Target == id) {
			return busyError{fmt.Sprintf("%q is running on %s; change the connection when it's done", j.Title, n.Name())}
		}
	}
	return nil
}

// nameTaken reports whether a node other than id has this name.
func (m *Manager) nameTaken(id, name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for oid, n := range m.nodes {
		if oid != id && strings.EqualFold(n.Name(), name) {
			return true
		}
	}
	return false
}

// reconnect replaces a node by one with a new connection, in the same
// place, with the metric history it had.
func (m *Manager) reconnect(old *Node, nc config.NodeConfig) error {
	n, err := newNode(nc, old.source, m.cfg, m.bus, m.hostKeys)
	if err != nil {
		return err
	}
	n.hooks, n.rec, n.peers = m.hooks, m.history, m.cl
	old.mu.RLock()
	n.history = slices.Clone(old.history)
	n.vmHist = maps.Clone(old.vmHist)
	old.mu.RUnlock()
	ctx, cancel := context.WithCancel(m.ctx)
	n.cancel = cancel
	m.mu.Lock()
	if m.nodes[nc.ID] != old {
		m.mu.Unlock()
		cancel()
		return ErrNotFound // removed meanwhile
	}
	m.nodes[nc.ID] = n
	m.mu.Unlock()
	// The shard tells the node in the map about changes from now on.
	n.setOwner(m.shard.Owns(nc.ID))
	old.cancel()
	old.t.Close()
	go n.run(ctx)
	return nil
}

// persist saves the node with this ID, or deletes it from the store if
// it's gone. With UseConfigFile the config file's node list is rewritten
// instead.
func (m *Manager) persist(id string) error {
	m.mu.RLock()
	n, ok := m.nodes[id]
	var user []config.NodeConfig
	if m.configFile != "" {
		for _, id := range m.order {
			if n := m.nodes[id]; n.source == "user" {
				user = append(user, n.Config())
			}
		}
	}
	m.mu.RUnlock()
	if m.configFile != "" {
		return config.SaveNodes(m.configFile, user)
	}
	ctx, cancel := store.Ctx()
	defer cancel()
	if !ok {
		return m.db.Delete(ctx, store.Nodes, id)
	}
	if n.source != "user" {
		return nil
	}
	return store.PutJSON(ctx, m.db, store.Nodes, id, n.Config())
}

// Job tracks a long running operation such as a migration.
type Job struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Node     string    `json:"node,omitempty"`
	Status   string    `json:"status"` // running, done, failed
	Error    string    `json:"error,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	User     string    `json:"user,omitempty"`
	// Progress, when known: Done of Total bytes (Total 0 = unknown size).
	Done  int64 `json:"done,omitempty"`
	Total int64 `json:"total,omitempty"`
	// Result is a job-specific outcome, e.g. the path of a downloaded volume.
	Result string `json:"result,omitempty"`
	// Domain is the VM a job is about; Target the virtdock node a migration
	// goes to (empty for other destinations).
	Domain string `json:"domain,omitempty"`
	Target string `json:"target,omitempty"`
	// Phase and Detail say what a running job is doing now, e.g. "memory"
	// and "Copying memory, pass 2: 1.2 GiB left at 95 MB/s". A failed job
	// keeps the last ones, so its history shows where it stopped.
	Phase  string `json:"phase,omitempty"`
	Detail string `json:"detail,omitempty"`

	owner    string             // user ID of whoever started it
	instance string             // the virtdock instance running it
	cancel   context.CancelFunc // set while it runs on this instance
}

// record is the job as stored and sent to the other instances.
func (j *Job) record() jobRecord {
	out := jobRecord{Job: *j, Owner: j.owner, Instance: j.instance}
	out.cancel = nil
	return out
}

// JobCtl lets a running job report progress and its result.
type JobCtl struct {
	m    *Manager
	j    *Job
	last time.Time
}

// Progress records bytes done of total; updates are published at most
// twice a second.
func (c *JobCtl) Progress(done, total int64) {
	c.m.jobsMu.Lock()
	c.j.Done, c.j.Total = done, total
	now := time.Now()
	publish := now.Sub(c.last) >= 500*time.Millisecond
	if publish {
		c.last = now
	}
	rec := c.j.record()
	c.m.jobsMu.Unlock()
	if publish {
		c.m.publishJob(rec)
	}
}

// Report records what the job is doing and its progress (done of total,
// total 0 = unknown). A new phase is published at once, other updates at
// most twice a second.
func (c *JobCtl) Report(phase, detail string, done, total int64) {
	c.m.jobsMu.Lock()
	newPhase := c.j.Phase != phase
	c.j.Phase, c.j.Detail, c.j.Done, c.j.Total = phase, detail, done, total
	now := time.Now()
	publish := newPhase || now.Sub(c.last) >= 500*time.Millisecond
	if publish {
		c.last = now
	}
	rec := c.j.record()
	c.m.jobsMu.Unlock()
	if publish {
		c.m.publishJob(rec)
	}
}

func (c *JobCtl) SetResult(r string) {
	c.m.jobsMu.Lock()
	c.j.Result = r
	c.m.jobsMu.Unlock()
}

// publishJob tells this instance's browsers and the other instances
// about a job.
func (m *Manager) publishJob(r jobRecord) {
	m.bus.PublishLocal("job", r.Job)
	m.cl.Send(topicJob, r)
}

// ErrNotYourJob is returned when someone other than the job's owner or an
// admin tries to cancel it.
var ErrNotYourJob = errors.New("only the user who started a job, or an admin, may cancel it")

// ErrDraining: this instance is shutting down and starts no new jobs.
var ErrDraining = errors.New("this virtdock instance is shutting down and starts no new tasks; try again in a moment")

// JobUser is who starts a job.
type JobUser struct{ ID, Name string }

// CancelJob cancels a running job of uid, or any job when admin is set.
// A job running on another instance is cancelled there.
func (m *Manager) CancelJob(id, uid string, admin bool) error {
	m.jobsMu.Lock()
	i := slices.IndexFunc(m.jobs, func(j *Job) bool { return j.ID == id })
	if i < 0 {
		m.jobsMu.Unlock()
		return fmt.Errorf("%w: job %s", ErrNotFound, id)
	}
	j := m.jobs[i]
	if !admin && j.owner != uid {
		m.jobsMu.Unlock()
		return ErrNotYourJob
	}
	if j.Status != "running" {
		m.jobsMu.Unlock()
		return errors.New("job is not running")
	}
	if j.cancel != nil {
		j.cancel()
		m.jobsMu.Unlock()
		return nil
	}
	inst := j.instance
	m.jobsMu.Unlock()
	if !m.cl.Alive(inst) {
		return errors.New("the virtdock instance running this job is gone; it will be marked as interrupted")
	}
	m.cl.Send(topicJobCancel, jobCancel{ID: id})
	return nil
}

// cancelLocal cancels a job if it runs on this instance.
func (m *Manager) cancelLocal(id string) {
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id && j.cancel != nil && j.Status == "running" {
			j.cancel()
		}
	}
}

// applyJob takes news about a job running on another instance.
func (m *Manager) applyJob(r jobRecord) {
	m.jobsMu.Lock()
	i := slices.IndexFunc(m.jobs, func(j *Job) bool { return j.ID == r.ID })
	switch {
	case i >= 0 && m.jobs[i].cancel != nil:
		m.jobsMu.Unlock()
		return // ours: we know better
	case i >= 0:
		*m.jobs[i] = r.Job
		m.jobs[i].owner, m.jobs[i].instance = r.Owner, r.Instance
	default:
		j := r.Job
		j.owner, j.instance, j.cancel = r.Owner, r.Instance, nil
		m.jobs = append(m.jobs, &j)
		m.trimJobsLocked()
	}
	m.jobsMu.Unlock()
	m.bus.PublishLocal("job", r.Job)
}

// trimJobsLocked keeps the newest maxJobs jobs, and every running one.
func (m *Manager) trimJobsLocked() {
	for extra := len(m.jobs) - maxJobs; extra > 0; extra-- {
		i := slices.IndexFunc(m.jobs, func(j *Job) bool { return j.Status != "running" })
		if i < 0 {
			return
		}
		m.jobs = slices.Delete(m.jobs, i, i+1)
	}
}

func (m *Manager) Jobs() []Job {
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for i := len(m.jobs) - 1; i >= 0; i-- {
		j := *m.jobs[i]
		j.cancel = nil
		out = append(out, j)
	}
	return out
}

// RunJob starts fn as a background job that shows up in the jobs list, like
// a migration does. nodeID may be empty for jobs that aren't about one node.
func (m *Manager) RunJob(kind, title string, user JobUser, nodeID string, fn func(ctx context.Context, c *JobCtl) error) (Job, error) {
	return m.startJob(kind, title, user, nodeID, nil, fn)
}

// maxJobs is how many jobs are kept, running and finished, for the task
// history.
const maxJobs = 200

// newJobID returns an ID unique across instances, sorting by time.
func newJobID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return "job-" + strconv.FormatInt(time.Now().UnixMilli(), 36) + hex.EncodeToString(b)
}

// startJob runs fn in the background as a job. meta, if set, fills in
// fields such as Domain before the job is first published.
func (m *Manager) startJob(kind, title string, user JobUser, nodeID string, meta func(*Job), fn func(ctx context.Context, c *JobCtl) error) (Job, error) {
	ctx, cancel := context.WithTimeout(m.jobCtx, 6*time.Hour)
	j := &Job{ID: newJobID(), Kind: kind, Title: title, Node: nodeID, Status: "running", Started: time.Now(),
		User: user.Name, owner: user.ID, instance: m.cl.ID(), cancel: cancel}
	if meta != nil {
		meta(j)
	}
	m.jobsMu.Lock()
	// Checked under jobsMu, which Drain takes too: no job starts after
	// Drain began waiting.
	if m.draining.Load() {
		m.jobsMu.Unlock()
		cancel()
		return Job{}, ErrDraining
	}
	m.jobsWG.Add(1)
	m.jobs = append(m.jobs, j)
	m.trimJobsLocked()
	rec := j.record()
	m.jobsMu.Unlock()
	m.publishJob(rec)
	m.saveJob(rec, false) // running jobs are stored too: see reapJobs

	go func() {
		defer m.jobsWG.Done()
		defer cancel()
		err := fn(ctx, &JobCtl{m: m, j: j})
		m.jobsMu.Lock()
		j.Finished = time.Now()
		switch {
		case err != nil && errors.Is(ctx.Err(), context.Canceled):
			j.Status, j.Error = "failed", "cancelled"
		case err != nil:
			j.Status, j.Error = "failed", err.Error()
			m.hooks.raise(notifications.Input{
				Kind: "task-failed", Severity: notifications.Warning, Node: nodeID, Subject: notifications.Subject{Type: "task", Name: j.ID},
				Title: fmt.Sprintf("Task %q failed", j.Title), Message: err.Error(),
			})
		default:
			j.Status = "done"
			j.Phase, j.Detail = "", ""
		}
		j.cancel = nil
		rec := j.record()
		m.jobsMu.Unlock()
		m.publishJob(rec)
		m.saveJob(rec, true)
	}()
	return rec.Job, nil
}

// Drain prepares for shutdown: no new jobs start, and the running ones
// get until timeout (or stop closing) to finish before they're
// cancelled. It returns when they've all ended.
func (m *Manager) Drain(timeout time.Duration, stop <-chan struct{}) {
	m.jobsMu.Lock()
	m.draining.Store(true)
	n := 0
	for _, j := range m.jobs {
		if j.cancel != nil {
			n++
		}
	}
	m.jobsMu.Unlock()
	done := make(chan struct{})
	go func() {
		m.jobsWG.Wait()
		close(done)
	}()
	if n > 0 {
		slog.Info("waiting for running tasks to finish before stopping", "tasks", n, "timeout", timeout)
	}
	select {
	case <-done:
		return
	case <-time.After(timeout):
		slog.Warn("tasks still running at shutdown are cancelled")
	case <-stop:
		slog.Warn("stopping now: tasks still running are cancelled")
	}
	m.jobCancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		slog.Error("tasks didn't end after being cancelled")
	}
}

type MigrateRequest struct {
	// Target is a virtdock node id. Alternatively DestURI names a libvirt
	// host that is not managed by virtdock (e.g. qemu+ssh://root@host/system).
	Target         string `json:"target,omitempty"`
	DestURI        string `json:"destURI,omitempty"`
	Live           bool   `json:"live"`
	Persistent     bool   `json:"persistent"`
	UndefineSource bool   `json:"undefineSource"`
	CopyStorage    string `json:"copyStorage,omitempty"` // "", "all" or "inc"
	// DiskPools chooses the target pool a disk is copied into, by target
	// device ("vda": "raspnas"). Disks not named go where the plan puts them.
	DiskPools map[string]string `json:"diskPools,omitempty"`
	// DeleteSourceDisks deletes the copied disks on the source once the VM
	// runs on the target. Needs UndefineSource.
	DeleteSourceDisks bool `json:"deleteSourceDisks,omitempty"`
}

// MigrationTargets lists nodes a domain on src could be migrated to.
func (m *Manager) MigrationTargets(src string) []Summary {
	var out []Summary
	for _, s := range m.List() {
		if s.ID != src && s.Status == StatusOnline {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Migrate starts a peer-to-peer migration job.
func (m *Manager) Migrate(srcID, domain string, req MigrateRequest, user JobUser) (Job, error) {
	src, err := m.Get(srcID)
	if err != nil {
		return Job{}, err
	}
	if req.CopyStorage != "" && req.CopyStorage != "all" && req.CopyStorage != "inc" {
		return Job{}, fmt.Errorf("copyStorage must be empty, \"all\" or \"inc\"")
	}
	var dst *Node
	var destURI, destName string
	switch {
	case req.Target != "" && req.DestURI != "":
		return Job{}, errors.New("give either a target node or a destination URI, not both")
	case req.DestURI != "":
		if destName, err = ValidateDestURI(req.DestURI); err != nil {
			return Job{}, err
		}
		destURI = req.DestURI
	default:
		if dst, err = m.Get(req.Target); err != nil {
			return Job{}, fmt.Errorf("target: %w", err)
		}
		if src == dst {
			return Job{}, errors.New("source and target are the same node")
		}
		if err := m.checkPlacement(domain, dst); err != nil {
			return Job{}, err
		}
		destName = dst.Name()
		if destURI = dst.Config().MigrationURI; destURI == "" {
			if destURI, err = dst.t.Endpoint().MigrationURI(); err != nil {
				return Job{}, err
			}
		}
	}
	drv, err := src.driver()
	if err != nil {
		return Job{}, err
	}
	if req.DeleteSourceDisks && (!req.UndefineSource || req.CopyStorage == "") {
		return Job{}, errors.New("deleting the source's disks needs copied storage and removing the definition from the source")
	}
	cur, _ := src.Domain(domain)
	var moves map[string]hv.DiskMove
	var copyDisks []string
	var srcVols []sourceVolume
	if dst != nil {
		pctx, pcancel := context.WithTimeout(m.ctx, 30*time.Second)
		offline := cur.State == "shutoff" || cur.State == "crashed"
		moves, copyDisks, srcVols, err = m.storagePlan(pctx, src, dst, domain, req, offline)
		pcancel()
		if err != nil {
			return Job{}, err
		}
	} else if len(req.DiskPools) > 0 {
		return Job{}, errors.New("choosing target pools needs a target node in virtdock")
	}
	// A shut-off VM whose disks should be copied is moved "cold": started
	// paused, migrated with its storage, then turned off on the target. That
	// last step needs the target's connection, so only for virtdock nodes.
	cold := (cur.State == "shutoff" || cur.State == "crashed") && req.CopyStorage != ""
	if cold && dst == nil {
		return Job{}, errors.New("copying the disks of a shut-off VM needs a target node in virtdock, not a destination URI")
	}
	title := fmt.Sprintf("Migrate %s: %s → %s", domain, src.Name(), destName)
	if cold {
		title = fmt.Sprintf("Move %s with its disks: %s → %s", domain, src.Name(), destName)
	}
	meta := func(j *Job) {
		j.Domain = domain
		if dst != nil {
			j.Target = dst.cfg.ID
		}
		j.Phase, j.Detail = "preparing", "Connecting to "+destName
	}
	return m.startJob("migrate", title, user, srcID, meta, func(ctx context.Context, c *JobCtl) error {
		m.bus.Log("info", srcID, "virtdock", title+" ("+destURI+")")
		opts := hv.MigrateOptions{
			DestURI: destURI, Live: req.Live, Persistent: req.Persistent, UndefineSource: req.UndefineSource,
			CopyStorage: req.CopyStorage,
			Progress: func(p hv.MigrateProgress) {
				phase, detail := describeMigration(p)
				done, remaining := clampInt64(p.DataDone), clampInt64(p.DataRemaining)
				c.Report(phase, detail, done, done+remaining)
			},
		}
		if cold {
			opts.ColdCopy, opts.Live, opts.Persistent = true, false, true
		}
		if dst != nil {
			opts.DestSecModels = dst.secModels(ctx)
			opts.DestFirmware = dst.firmware
			opts.DiskMoves = moves
			if req.CopyStorage != "" {
				opts.CopyDisks = copyDisks
			}
		}
		err := drv.Migrate(ctx, domain, opts)
		if err == nil && dst != nil {
			c.Report("finishing", "Finishing on "+destName, 0, 0)
			m.afterMigrate(ctx, dst, domain, cur, cold, opts.Persistent)
			if req.DeleteSourceDisks {
				c.Report("finishing", "Deleting the disks on "+src.Name(), 0, 0)
				m.deleteSourceDisks(ctx, src, domain, srcVols)
			}
		}
		if err != nil {
			m.bus.Log("error", srcID, "virtdock", title+" failed: "+err.Error())
		} else {
			m.bus.Log("info", srcID, "virtdock", title+" completed")
		}
		src.Refresh()
		if dst != nil {
			dst.Refresh()
		}
		return err
	})
}

// secModels returns the node's security drivers, or nil if unknown.
func (n *Node) secModels(ctx context.Context) []string {
	drv, err := n.driver()
	if err != nil {
		return nil
	}
	ext, err := hv.Ext(drv)
	if err != nil {
		return nil
	}
	caps, err := ext.Capabilities(ctx)
	if err != nil {
		return nil
	}
	models, err := hv.SecModels(caps)
	if err != nil {
		return nil
	}
	return models
}

// firmware returns the firmware images the node offers for a machine, or nil
// if unknown (hv.MigrateOptions.DestFirmware).
func (n *Node) firmware(ctx context.Context, arch, machine string) []string {
	drv, err := n.driver()
	if err != nil {
		return nil
	}
	ext, err := hv.Ext(drv)
	if err != nil {
		return nil
	}
	caps, err := ext.DomainCapabilities(ctx, arch, machine, "kvm")
	if err != nil {
		return nil
	}
	paths, err := hv.FirmwarePaths(caps)
	if err != nil {
		return nil
	}
	return paths
}

// afterMigrate finishes a migration on the target node: a VM moved cold
// arrives paused and is turned off again, and the source's autostart setting
// is carried over (libvirt doesn't migrate it).
func (m *Manager) afterMigrate(ctx context.Context, dst *Node, domain string, was hv.Domain, cold, persistent bool) {
	ddrv, err := dst.driver()
	if err != nil {
		msg := fmt.Sprintf("%s was migrated, but the target is unreachable to finish up: %v", domain, err)
		m.bus.Log("warn", dst.cfg.ID, "virtdock", msg)
		m.notifyBackground(dst.cfg.ID, notifications.Subject{Type: "vm", Name: domain}, domain+" needs a look after moving to "+dst.Name(), msg)
		return
	}
	if cold {
		if err := ddrv.DomainAction(ctx, domain, "forceoff"); err != nil {
			msg := fmt.Sprintf("%s was copied but is still paused on %s; turn it off: %v", domain, dst.Name(), err)
			m.bus.Log("warn", dst.cfg.ID, "virtdock", msg)
			m.notifyBackground(dst.cfg.ID, notifications.Subject{Type: "vm", Name: domain}, domain+" needs a look after moving to "+dst.Name(), msg)
		}
	}
	if persistent && was.Autostart {
		if ext, err := hv.Ext(ddrv); err == nil {
			if err := ext.SetAutostart(ctx, domain, true); err != nil {
				msg := fmt.Sprintf("couldn't turn on autostart for %s on %s: %v", domain, dst.Name(), err)
				m.bus.Log("warn", dst.cfg.ID, "virtdock", msg)
				m.notifyBackground(dst.cfg.ID, notifications.Subject{Type: "vm", Name: domain}, domain+" needs a look after moving to "+dst.Name(), msg)
			}
		}
	}
}

// migrateURIParams are the libvirt URI parameters accepted in a
// user-supplied destination. Parameters that make libvirtd run another
// program (command, netcat) are deliberately not allowed.
var migrateURIParams = map[string]bool{
	"keyfile": true, "known_hosts": true, "known_hosts_verify": true, "sshauth": true,
	"no_verify": true, "no_tty": true, "pkipath": true, "tls_priority": true, "mode": true, "proxy": true,
}

// ValidateDestURI checks a user-supplied libvirt destination URI for
// peer-to-peer migration and returns a display name for the host.
func ValidateDestURI(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid destination URI %q: expected e.g. qemu+ssh://root@host/system", raw)
	}
	switch u.Scheme {
	case "qemu", "qemu+ssh", "qemu+libssh", "qemu+libssh2", "qemu+tcp", "qemu+tls":
		if u.Path != "/system" && u.Path != "/session" {
			return "", fmt.Errorf("destination URI must end in /system or /session")
		}
	case "mock":
	default:
		return "", fmt.Errorf("unsupported scheme %q: use qemu+ssh, qemu+tls or qemu+tcp", u.Scheme)
	}
	for k := range u.Query() {
		if !migrateURIParams[k] {
			return "", fmt.Errorf("URI parameter %q is not allowed", k)
		}
	}
	if u.Fragment != "" {
		return "", errors.New("destination URI must not contain a fragment")
	}
	return u.Hostname(), nil
}
