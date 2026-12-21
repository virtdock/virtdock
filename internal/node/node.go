// Package node manages connections to libvirt hosts: it keeps a connection
// per node alive, samples metrics, tracks VMs and exposes node operations.
package node

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/transport"
)

type Status string

const (
	StatusConnecting Status = "connecting"
	StatusOnline     Status = "online"
	StatusError      Status = "error"
)

// MetricPoint is one sample in a node's metric history.
type MetricPoint struct {
	T        int64   `json:"t"`   // unix ms
	CPU      float64 `json:"cpu"` // percent
	Mem      float64 `json:"mem"` // percent used (excl. cache/buffers)
	MemUsed  uint64  `json:"memUsed"`
	MemTotal uint64  `json:"memTotal"`
	Load1    float64 `json:"load1"`
	NetRx    float64 `json:"netRx"` // bytes/s
	NetTx    float64 `json:"netTx"` // bytes/s
	VMs      int     `json:"vms"`   // running domains
}

type Capabilities struct {
	Exec     bool `json:"exec"` // logs, power actions
	Terminal bool `json:"terminal"`
	Migrate  bool `json:"migrate"`
}

type DomainCounts struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	// MemAssigned and VCPUsAssigned are what the running (and paused) VMs
	// have been given: their current memory, not what the guests use.
	MemAssigned   uint64 `json:"memAssigned"`
	VCPUsAssigned int    `json:"vcpusAssigned"`
	// MemDefined and VCPUsDefined count every defined VM at its maximum: what
	// the host would need if all of them ran at once.
	MemDefined   uint64 `json:"memDefined"`
	VCPUsDefined int    `json:"vcpusDefined"`
}

// Summary is the API view of a node.
type Summary struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Description  string             `json:"description,omitempty"`
	URI          string             `json:"uri"`
	Source       string             `json:"source"` // config | user
	Labels       map[string]string  `json:"labels,omitempty"`
	Endpoint     transport.Endpoint `json:"endpoint"`
	Status       Status             `json:"status"`
	Error        string             `json:"error,omitempty"`
	Since        time.Time          `json:"since"`
	Info         *hv.HostInfo       `json:"info,omitempty"`
	Latest       *MetricPoint       `json:"latest,omitempty"`
	Uptime       float64            `json:"uptime,omitempty"` // seconds
	Load         [3]float64         `json:"load"`
	Domains      DomainCounts       `json:"domains"`
	Capabilities Capabilities       `json:"capabilities"`
}

type Node struct {
	// cfg's ID, URI, Socket and IdentityFile never change; Name,
	// Description, MigrationURI, Labels and AutostartRetry can be edited
	// (Manager.Update) and are read under cfgMu.
	cfgMu  sync.RWMutex
	cfg    config.NodeConfig
	source string
	t      transport.Transport
	bus    *events.Bus
	poll   time.Duration
	histN  int

	cancel  context.CancelFunc
	refresh chan struct{}

	mu      sync.RWMutex
	drv     hv.Driver
	status  Status
	err     string
	since   time.Time
	info    *hv.HostInfo
	history []MetricPoint
	domains []hv.Domain
	uptime  float64
	load    [3]float64
	prev    *sample
	prevDom map[string]uint64
	noProc  bool
	vmHist  map[string][]VMPoint
	vmPrev  map[string]vmPrev
	// pending caches the restart-needed check per VM UUID; recheck holds VM
	// names whose saved definition may have changed (checkPending).
	pending map[string]pendingCheck
	recheck map[string]bool

	// rec keeps metric averages in the database (nil: off).
	rec *history.Recorder

	// Notifications (watch.go).
	hooks         *hooks
	journalWarned bool
	plannedUntil  time.Time // virtdock rebooted it: not "unreachable" until then
	errSince      time.Time // unreachable since
	unreachID     string    // the "can't reach" notification of this outage
	unreachMsg    string
	boot          bootRetry // VMs and pools to start after a failed autostart

	// Ownership (cluster.go): the owner polls, the other instances mirror
	// what it sends them.
	owner       atomic.Bool
	roleChanged chan struct{}
	peers       peers
	sharedT     int64 // newest sample sent to the mirrors (unix ms)
}

type sample struct {
	at       time.Time
	hs       hv.HostSample
	rx, tx   uint64
	haveProc bool
}

func newNode(nc config.NodeConfig, source string, cfg *config.Config, bus *events.Bus, hk *transport.HostKeys) (*Node, error) {
	spec, err := transport.ParseURI(nc.URI)
	if err != nil {
		return nil, err
	}
	if nc.Socket != "" {
		spec.Socket = nc.Socket
	}
	var t transport.Transport
	switch spec.Kind {
	case "ssh":
		t = transport.NewSSH(spec, transport.SSHOptions{SSHConfig: cfg.SSH, DataDir: cfg.DataDir, IdentityFile: nc.IdentityFile, HostKeys: hk})
	case "local":
		t = transport.NewLocal(spec)
	case "tcp":
		t = transport.NewTCP(spec)
	case "mock":
		t = transport.NewMock(spec)
	}
	return &Node{
		cfg: nc, source: source, t: t, bus: bus,
		poll: cfg.PollInterval.Duration, histN: cfg.HistorySize,
		status: StatusConnecting, since: time.Now(),
		refresh: make(chan struct{}, 1), roleChanged: make(chan struct{}, 1),
	}, nil
}

func (n *Node) ID() string { return n.cfg.ID }

// Name is the node's display name.
func (n *Node) Name() string {
	n.cfgMu.RLock()
	defer n.cfgMu.RUnlock()
	return n.cfg.Name
}

// Config is the node's configuration.
func (n *Node) Config() config.NodeConfig {
	n.cfgMu.RLock()
	defer n.cfgMu.RUnlock()
	return n.cfg
}

func (n *Node) Transport() transport.Transport { return n.t }

func (n *Node) capabilities() Capabilities {
	k := n.t.Kind()
	return Capabilities{Exec: k != "tcp", Terminal: k != "tcp", Migrate: true}
}

func (n *Node) Summary() Summary {
	c := n.Config()
	n.mu.RLock()
	defer n.mu.RUnlock()
	s := Summary{
		ID: c.ID, Name: c.Name, Description: c.Description, URI: c.URI,
		Source: n.source, Labels: c.Labels, Endpoint: n.t.Endpoint(),
		Status: n.status, Error: n.err, Since: n.since, Info: n.info,
		Uptime: n.uptime, Load: n.load, Capabilities: n.capabilities(),
	}
	if len(n.history) > 0 {
		p := n.history[len(n.history)-1]
		s.Latest = &p
	}
	for _, d := range n.domains {
		s.Domains.Total++
		s.Domains.MemDefined += max(d.MaxMemoryBytes, d.MemoryBytes)
		s.Domains.VCPUsDefined += d.VCPUs
		if d.State == "running" {
			s.Domains.Running++
		}
		if d.State == "running" || d.State == "paused" {
			s.Domains.MemAssigned += d.MemoryBytes
			s.Domains.VCPUsAssigned += d.VCPUs
		}
	}
	return s
}

// History returns metric points newer than since (unix ms; 0 = all).
func (n *Node) History(since int64) []MetricPoint {
	n.mu.RLock()
	defer n.mu.RUnlock()
	i := sort.Search(len(n.history), func(i int) bool { return n.history[i].T > since })
	return append(make([]MetricPoint, 0, len(n.history)-i), n.history[i:]...)
}

func (n *Node) Domains() []hv.Domain {
	n.mu.RLock()
	defer n.mu.RUnlock()
	// Never nil: an empty node must encode as [], not null.
	out := append(make([]hv.Domain, 0, len(n.domains)), n.domains...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (n *Node) driver() (hv.Driver, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.drv == nil {
		return nil, fmt.Errorf("node %s is not connected", n.Name())
	}
	return n.drv, nil
}

func (n *Node) DomainAction(ctx context.Context, name, action string) error {
	d, err := n.driver()
	if err != nil {
		return err
	}
	if err := d.DomainAction(ctx, name, action); err != nil {
		return err
	}
	n.Refresh()
	return nil
}

// Refresh triggers an immediate poll, by whichever instance owns the
// node. Here it also reconnects at once if the connection is down.
func (n *Node) Refresh() {
	n.pollNow()
	n.signal(nodeSignal{Kind: "refresh"})
}

// pollNow wakes this instance's loop for the node.
func (n *Node) pollNow() {
	select {
	case n.refresh <- struct{}{}:
	default:
	}
}

func (n *Node) setStatus(s Status, err error) {
	n.mu.Lock()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	changed := n.status != s || n.err != msg
	if n.status != s {
		n.since = time.Now()
	}
	n.status, n.err = s, msg
	n.mu.Unlock()
	if !changed {
		return
	}
	switch s {
	case StatusOnline:
		n.bus.Log("info", n.cfg.ID, "virtdock", "Connected to "+n.Name())
	case StatusError:
		n.bus.Log("error", n.cfg.ID, "virtdock", fmt.Sprintf("%s: %s", n.Name(), msg))
	}
	n.bus.PublishLocal("node", n.Summary())
	n.share(false)
}

func (n *Node) run(ctx context.Context) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		err := n.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			backoff = 2 * time.Second
			err = errors.New("connection lost")
		}
		if n.isOwner() {
			slog.Warn("node disconnected", "node", n.cfg.ID, "err", err, "retry", backoff)
			n.setStatus(StatusError, err)
			n.checkUnreachable(time.Now(), err)
		} else {
			// What users see is the owner's view; this instance only
			// can't act on the node until it's back.
			slog.Info("node disconnected", "node", n.cfg.ID, "err", err, "retry", backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		case <-n.refresh: // manual reconnect
		case <-n.roleChanged:
		}
		backoff = min(backoff*2, time.Minute)
	}
}

// session connects once and polls until the connection fails.
func (n *Node) session(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	drv, err := hv.Connect(cctx, n.t)
	cancel()
	if err != nil {
		return err
	}
	sctx, scancel := context.WithCancel(ctx)
	defer func() {
		scancel()
		drv.Close()
		n.mu.Lock()
		n.drv = nil
		n.mu.Unlock()
	}()

	info, err := drv.Info(sctx)
	if err != nil {
		return err
	}
	n.mu.Lock()
	n.drv, n.info, n.prev = drv, &info, nil
	n.mu.Unlock()

	// One connection, used as owner or mirror as the role changes.
	for {
		var err error
		if n.isOwner() {
			err = n.own(sctx, drv)
		} else {
			err = n.mirror(sctx, drv)
		}
		if err != nil || ctx.Err() != nil {
			return err
		}
	}
}

// own polls the node, follows its events and journal, and tells the
// other instances what it sees, until the connection fails (error) or
// this instance stops owning the node (nil).
func (n *Node) own(ctx context.Context, drv hv.Driver) error {
	ctx, cancel := context.WithCancel(ctx) // ends the event stream and the journal watcher
	defer cancel()
	n.mu.Lock()
	n.prev, n.vmPrev = nil, nil // counters from an earlier turn as owner are stale
	n.mu.Unlock()

	if evs, err := drv.Events(ctx); err == nil {
		go func() {
			for ev := range evs {
				n.bus.Log("info", n.cfg.ID, "libvirt", fmt.Sprintf("VM %s %s", ev.Domain, ev.Type))
				if ev.Type == "crashed" || ev.Detail == "crashed" {
					n.notifyCrash(ev.Domain)
				}
				n.ConfigChanged(ev.Domain)
			}
		}()
	} else {
		slog.Warn("lifecycle events unavailable", "node", n.cfg.ID, "err", err)
	}

	if err := n.pollOnce(ctx, drv); err != nil {
		return err
	}
	n.setStatus(StatusOnline, nil)
	n.reachable(time.Now())
	n.share(true) // a new owner: the mirrors get the whole picture
	go n.watchJournal(ctx)

	tk := time.NewTicker(n.poll)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-drv.Disconnected():
			return errors.New("libvirt connection closed")
		case <-n.roleChanged:
			if !n.isOwner() {
				return nil
			}
		case <-tk.C:
		case <-n.refresh:
		}
		if err := n.pollOnce(ctx, drv); err != nil {
			return err
		}
		n.bus.PublishLocal("node", n.Summary())
		n.share(false)
	}
}

// mirror keeps the connection for users' actions while another instance
// polls, until the connection fails (error) or this instance becomes the
// owner (nil).
func (n *Node) mirror(ctx context.Context, drv hv.Driver) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-drv.Disconnected():
			return errors.New("libvirt connection closed")
		case <-n.roleChanged:
			if n.isOwner() {
				return nil
			}
		case <-n.refresh: // the owner polls
		}
	}
}

func (n *Node) pollOnce(ctx context.Context, drv hv.Driver) error {
	hs, err := drv.Sample(ctx)
	if err != nil {
		return err
	}
	doms, err := drv.Domains(ctx)
	if err != nil {
		return err
	}
	n.pollVMStats(ctx, drv, doms)
	n.checkPending(ctx, drv, doms)
	cur := &sample{at: time.Now(), hs: hs}

	var proc *procStats
	n.mu.RLock()
	noProc := n.noProc
	n.mu.RUnlock()
	if !noProc {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		proc, err = readProcStats(pctx, n.t)
		cancel()
		if errors.Is(err, transport.ErrUnsupported) {
			n.mu.Lock()
			n.noProc = true
			n.mu.Unlock()
		} else if err != nil {
			slog.Debug("proc stats", "node", n.cfg.ID, "err", err)
		}
		if proc != nil {
			cur.rx, cur.tx, cur.haveProc = proc.rx, proc.tx, true
		}
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	p := MetricPoint{T: cur.at.UnixMilli(), MemTotal: hs.MemTotal}
	if hs.MemTotal > 0 {
		used := hs.MemTotal - min(hs.MemTotal, hs.MemFree+hs.MemBuffers+hs.MemCached)
		p.MemUsed = used
		p.Mem = round1(float64(used) / float64(hs.MemTotal) * 100)
	}
	if proc != nil {
		n.uptime, n.load = proc.uptime, proc.load
		p.Load1 = proc.load[0]
	}
	cpus := 1
	if n.info != nil && n.info.CPUs > 0 {
		cpus = n.info.CPUs
	}
	var dt float64
	if prev := n.prev; prev != nil {
		dt = cur.at.Sub(prev.at).Seconds()
		busy := float64((hs.CPUUser + hs.CPUKernel) - (prev.hs.CPUUser + prev.hs.CPUKernel))
		total := busy + float64(hs.CPUIdle-prev.hs.CPUIdle) + float64(hs.CPUIOWait-prev.hs.CPUIOWait)
		if total > 0 {
			p.CPU = round1(busy / total * 100)
		}
		if cur.haveProc && prev.haveProc && dt > 0 && cur.rx >= prev.rx && cur.tx >= prev.tx {
			p.NetRx = float64(cur.rx-prev.rx) / dt
			p.NetTx = float64(cur.tx-prev.tx) / dt
		}
	}
	newPrev := map[string]uint64{}
	for i := range doms {
		d := &doms[i]
		newPrev[d.UUID] = d.CPUTime
		if d.State == "running" {
			p.VMs++
			if old, ok := n.prevDom[d.UUID]; ok && dt > 0 && d.CPUTime >= old {
				// Percentage of the whole host, like `virt-top`.
				d.CPUPercent = round1(float64(d.CPUTime-old) / (dt * 1e9 * float64(cpus)) * 100)
			}
		}
	}
	// The first sample after connecting has no previous counters to diff
	// against (CPU would read 0), so only record subsequent ones.
	first := n.prev == nil
	n.prevDom = newPrev
	n.prev = cur
	n.domains = doms
	if !first {
		// A refresh right after a tick can land in the same millisecond
		// (mock nodes answer instantly); keep timestamps unique, the UI keys
		// on them.
		if l := len(n.history); l > 0 && n.history[l-1].T >= p.T {
			n.history = n.history[:l-1]
		}
		n.history = append(n.history, p)
		if len(n.history) > n.histN {
			n.history = n.history[len(n.history)-n.histN:]
		}
		n.rec.Add(history.NodeSeries(n.cfg.ID), time.UnixMilli(p.T), nodeValues(p))
	}
	return nil
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}
