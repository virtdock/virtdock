package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Member is a live virtdock instance.
type Member struct {
	ID      string    `json:"id"`
	URL     string    `json:"url,omitempty"` // where the others reach its API
	Version string    `json:"version,omitempty"`
	Started time.Time `json:"started"`
	// Draining: it is shutting down and waits for its tasks; it owns no
	// nodes and won't be leader.
	Draining bool `json:"draining,omitempty"`
}

// Lease names. Instances register under instancePrefix+ID.
const (
	instancePrefix = "instance/"
	leaderLease    = "leader"
)

// Topics the cluster itself uses.
const (
	topicJoin   = "cluster.join"   // an instance started, or changed (draining)
	topicLeave  = "cluster.leave"  // an instance stopped
	topicLeader = "cluster.leader" // an instance became leader
)

// DefaultTTL is how long an instance's leases last without renewal: how
// long it takes the others to notice it died.
const DefaultTTL = 15 * time.Second

// NewID returns an instance ID: the host name (the pod name in
// Kubernetes) and a random suffix, so a restarted process is a new
// instance.
func NewID() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "virtdock"
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return host + "-" + hex.EncodeToString(b)
}

// Cluster is this instance's view of the cluster: who is alive, who
// leads, and a typed way to talk to the others.
//
// Lifecycle: New, then Handle and OnLeader for every component, Start,
// and at shutdown Drain (hand work over, keep running tasks) and Stop.
type Cluster struct {
	b    Backend
	ttl  time.Duration
	tick time.Duration

	mu        sync.RWMutex
	self      Member
	members   []Member // sorted by ID, self included
	leader    Member   // zero when unknown
	isLeader  bool
	leaderAt  time.Time // last successful renewal while leader
	draining  bool
	handlers  map[string][]func(Message)
	leaderFns []func(ctx context.Context)
	shards    []*Shard

	leaderCtx    context.Context // while leading
	leaderCancel context.CancelFunc
	leaderWG     sync.WaitGroup

	// workMu serialises the loop's rounds with Drain, so a round can't
	// take leadership or a shard back while Drain gives them up.
	workMu sync.Mutex

	wake    chan struct{} // a member joined or left: look again now
	unsub   func()
	cancel  context.CancelFunc
	loopWG  sync.WaitGroup
	started bool
}

// New creates the cluster view of the instance self on backend b. ttl 0
// means DefaultTTL.
func New(b Backend, self Member, ttl time.Duration) *Cluster {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if self.ID == "" {
		self.ID = NewID()
	}
	if self.Started.IsZero() {
		self.Started = time.Now()
	}
	return &Cluster{
		b: b, ttl: ttl, tick: ttl / 3, self: self,
		members:  []Member{self},
		handlers: map[string][]func(Message){},
		wake:     make(chan struct{}, 1),
	}
}

// ID is this instance's ID.
func (c *Cluster) ID() string { return c.self.ID }

// Backend names the backend, for logs.
func (c *Cluster) Backend() string { return c.b.Name() }

// Shared reports whether other processes can join this cluster.
func (c *Cluster) Shared() bool { return c.b.Shared() }

// Leases gives direct access to the lease store, for claims that aren't
// shards (e.g. a lock around a one-off task).
func (c *Cluster) Leases() Leases { return c.b }

// Handle registers fn for messages on topic sent by other instances (an
// instance doesn't hear itself: it applied the change already). fn runs
// on the delivery goroutine; see Broker.Subscribe. Messages on
// TopicResync are local and always delivered. Call before Start.
func (c *Cluster) Handle(topic string, fn func(Message)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers[topic] = append(c.handlers[topic], fn)
}

// OnLeader registers work that runs only on the leader: fn is started in
// its own goroutine when this instance becomes leader (at once if it
// leads already), and its ctx is cancelled when it stops being leader
// (or shuts down). Leadership is given up only after fn returns, so two
// leaders' fns never overlap for long.
func (c *Cluster) OnLeader(fn func(ctx context.Context)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leaderFns = append(c.leaderFns, fn)
	if c.leaderCtx != nil {
		c.runLeaderFn(c.leaderCtx, fn)
	}
}

// runLeaderFn starts fn; call with c.mu held.
func (c *Cluster) runLeaderFn(ctx context.Context, fn func(ctx context.Context)) {
	c.leaderWG.Add(1)
	go func() {
		defer c.leaderWG.Done()
		fn(ctx)
	}()
}

// Start registers the instance, tries to become leader and keeps both
// up to date until Stop.
func (c *Cluster) Start(ctx context.Context) error {
	c.unsub = c.b.Subscribe(c.dispatch)
	if err := c.register(ctx); err != nil {
		c.unsub()
		return fmt.Errorf("joining the cluster: %w", err)
	}
	c.round(ctx)
	c.send(ctx, topicJoin, nil)

	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c.mu.Lock()
	c.cancel, c.started = cancel, true
	c.mu.Unlock()
	c.loopWG.Add(1)
	go c.loop(lctx)
	return nil
}

func (c *Cluster) loop(ctx context.Context) {
	defer c.loopWG.Done()
	tk := time.NewTicker(c.tick)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			if err := c.register(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("cluster: renewing this instance's registration failed", "err", err)
			}
		case <-c.wake:
		}
		c.round(ctx)
	}
}

// round looks at the members again, then leadership, then the shards.
func (c *Cluster) round(ctx context.Context) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.refreshMembers(ctx)
	c.elect(ctx)
	c.syncShards(ctx)
}

// register (re)writes this instance's lease, which tells the others it's
// alive and how to reach it.
func (c *Cluster) register(ctx context.Context) error {
	c.mu.RLock()
	self := c.self
	c.mu.RUnlock()
	val, _ := json.Marshal(self)
	rctx, cancel := context.WithTimeout(ctx, c.tick)
	defer cancel()
	ok, err := c.b.Acquire(rctx, instancePrefix+self.ID, self.ID, string(val), c.ttl)
	if err == nil && !ok {
		err = fmt.Errorf("instance ID %s is taken", self.ID)
	}
	return err
}

func (c *Cluster) refreshMembers(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, c.tick)
	defer cancel()
	ls, err := c.b.List(rctx, instancePrefix)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("cluster: listing instances failed", "err", err)
		}
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	members := make([]Member, 0, len(ls)+1)
	for _, l := range ls {
		var m Member
		if json.Unmarshal([]byte(l.Value), &m) == nil && m.ID != "" && m.ID != c.self.ID {
			members = append(members, m)
		}
	}
	members = append(members, c.self) // even if its lease lapsed: it's running
	slices.SortFunc(members, func(a, b Member) int { return strings.Compare(a.ID, b.ID) })
	if !slices.Equal(members, c.members) {
		slog.Debug("cluster: instances", "count", len(members))
	}
	c.members = members
}

// Members returns the live instances, sorted by ID, this one included.
func (c *Cluster) Members() []Member {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.members)
}

// Alive reports whether the instance with this ID is registered.
func (c *Cluster) Alive(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.ContainsFunc(c.members, func(m Member) bool { return m.ID == id })
}

// Alone reports whether no other instance is running: then there is
// nobody to send messages to.
func (c *Cluster) Alone() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.members) <= 1
}

// IsLeader reports whether this instance is the leader.
func (c *Cluster) IsLeader() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isLeader
}

// Leader returns the leader as last seen; ok is false if there is none
// right now (it died and its lease hasn't expired yet).
func (c *Cluster) Leader() (m Member, ok bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.leader, c.leader.ID != ""
}

// Self returns this instance.
func (c *Cluster) Self() Member {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.self
}

// elect takes or keeps the leader lease, starts or stops the leader's
// work, and finds out who leads otherwise.
func (c *Cluster) elect(ctx context.Context) {
	c.mu.RLock()
	was, draining, self := c.isLeader, c.draining, c.self
	c.mu.RUnlock()
	if draining {
		return // Drain gave leadership up
	}
	val, _ := json.Marshal(self)
	rctx, cancel := context.WithTimeout(ctx, c.tick)
	ok, err := c.b.Acquire(rctx, leaderLease, self.ID, string(val), c.ttl)
	cancel()
	now := time.Now()
	switch {
	case err == nil && ok:
		c.mu.Lock()
		c.isLeader, c.leaderAt, c.leader = true, now, self
		c.mu.Unlock()
		if !was {
			slog.Info("cluster: this instance is now the leader", "instance", self.ID)
			c.startLeading()
			c.send(ctx, topicLeader, nil)
		}
		return
	case err != nil && was:
		// Keep leading while the lease surely still holds; stop a tick
		// before it could expire, so another leader can't overlap.
		c.mu.RLock()
		at := c.leaderAt
		c.mu.RUnlock()
		if now.Sub(at) < c.ttl-c.tick {
			return
		}
		slog.Warn("cluster: can't renew leadership, giving it up", "err", err)
	case err != nil:
		if ctx.Err() == nil {
			slog.Warn("cluster: leader election failed", "err", err)
		}
		return
	}
	if was {
		c.stopLeading()
		c.mu.Lock()
		c.isLeader = false
		c.mu.Unlock()
		slog.Info("cluster: this instance is no longer the leader", "instance", self.ID)
	}
	c.findLeader(ctx)
}

func (c *Cluster) findLeader(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, c.tick)
	defer cancel()
	ls, err := c.b.List(rctx, leaderLease)
	if err != nil {
		return
	}
	var m Member
	for _, l := range ls {
		if l.Name == leaderLease {
			_ = json.Unmarshal([]byte(l.Value), &m)
		}
	}
	c.mu.Lock()
	c.leader = m
	c.mu.Unlock()
}

func (c *Cluster) startLeading() {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	c.leaderCtx, c.leaderCancel = ctx, cancel
	for _, fn := range c.leaderFns {
		c.runLeaderFn(ctx, fn)
	}
}

// stopLeading cancels the leader's work and waits for it.
func (c *Cluster) stopLeading() {
	c.mu.Lock()
	cancel := c.leaderCancel
	c.leaderCtx, c.leaderCancel = nil, nil
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		c.leaderWG.Wait()
	}
}

// Drain hands work over before shutdown: this instance stops leading,
// gives its shards up and tells the others it is draining, but stays
// registered (its running tasks are still its own) until Stop.
func (c *Cluster) Drain(ctx context.Context) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.mu.Lock()
	if c.draining {
		c.mu.Unlock()
		return
	}
	c.draining, c.self.Draining = true, true
	was := c.isLeader
	c.isLeader = false
	if was {
		c.leader = Member{}
	}
	shards := slices.Clone(c.shards)
	c.mu.Unlock()
	if was {
		c.stopLeading()
		if err := c.b.Release(ctx, leaderLease, c.self.ID); err != nil {
			slog.Warn("cluster: releasing leadership failed", "err", err)
		}
	}
	for _, s := range shards {
		s.releaseAll(ctx)
	}
	_ = c.register(ctx)
	c.send(ctx, topicJoin, nil) // others look again: this one is draining
}

// Stop leaves the cluster: background work ends and the leases are
// released, so the others take over at once instead of after the TTL.
func (c *Cluster) Stop(ctx context.Context) {
	c.Drain(ctx)
	c.mu.Lock()
	cancel, started := c.cancel, c.started
	c.mu.Unlock()
	if started {
		cancel()
		c.loopWG.Wait()
	}
	if err := c.b.Release(ctx, instancePrefix+c.self.ID, c.self.ID); err != nil {
		slog.Warn("cluster: leaving failed", "err", err)
	}
	c.send(ctx, topicLeave, nil)
	if c.unsub != nil {
		c.unsub()
	}
}

// Send tells the other instances v (JSON) on topic. It does nothing
// when this instance is alone. Errors are logged: messages are best
// effort, and receivers resync after losing some.
func (c *Cluster) Send(topic string, v any) {
	if c.Alone() {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("cluster: encoding a message failed", "topic", topic, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.send(ctx, topic, data)
}

func (c *Cluster) send(ctx context.Context, topic string, data []byte) {
	if err := c.b.Publish(ctx, Message{Topic: topic, From: c.self.ID, Data: data}); err != nil {
		slog.Warn("cluster: sending a message failed", "topic", topic, "err", err)
	}
}

// dispatch runs on the broker's delivery goroutine.
func (c *Cluster) dispatch(m Message) {
	switch m.Topic {
	case topicJoin, topicLeave, topicLeader, topicReleased, TopicResync:
		if m.From != c.self.ID || m.Topic == TopicResync {
			select {
			case c.wake <- struct{}{}:
			default:
			}
		}
	}
	if m.From == c.self.ID && m.Topic != TopicResync {
		return
	}
	c.mu.RLock()
	hs := c.handlers[m.Topic]
	c.mu.RUnlock()
	for _, h := range hs {
		h(m)
	}
}
