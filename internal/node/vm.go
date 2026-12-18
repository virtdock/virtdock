package node

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/hv"
	"github.com/virtdock/virtdock/internal/transport"
)

// VMPoint is one sample in a VM's metric history.
type VMPoint struct {
	T        int64   `json:"t"`
	CPU      float64 `json:"cpu"` // percent of the VM's vCPUs (100 = all busy)
	MemUsed  uint64  `json:"memUsed"`
	MemTotal uint64  `json:"memTotal"`
	DiskRd   float64 `json:"diskRd"` // bytes/s
	DiskWr   float64 `json:"diskWr"`
	NetRx    float64 `json:"netRx"`
	NetTx    float64 `json:"netTx"`
}

type vmPrev struct {
	at time.Time
	st hv.DomainStats
}

// Ext returns the extended (configuration) driver API.
func (n *Node) Ext() (hv.ExtDriver, error) {
	d, err := n.driver()
	if err != nil {
		return nil, err
	}
	return hv.Ext(d)
}

// Domain returns the cached state of one domain.
func (n *Node) Domain(name string) (hv.Domain, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	for _, d := range n.domains {
		if d.Name == name {
			return d, true
		}
	}
	return hv.Domain{}, false
}

// VMHistory returns metric points for one VM newer than since (unix ms).
func (n *Node) VMHistory(name string, since int64) []VMPoint {
	d, ok := n.Domain(name)
	if !ok {
		return []VMPoint{}
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	h := n.vmHist[d.UUID]
	i := sort.Search(len(h), func(i int) bool { return h[i].T > since })
	return append([]VMPoint{}, h[i:]...)
}

// pollVMStats samples per-domain counters. Called from the poll loop
// without n.mu held.
func (n *Node) pollVMStats(ctx context.Context, drv hv.Driver, doms []hv.Domain) {
	ext, err := hv.Ext(drv)
	if err != nil {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	stats, err := ext.AllDomainStats(sctx)
	cancel()
	if err != nil {
		slog.Debug("domain stats", "node", n.cfg.ID, "err", err)
		return
	}
	vcpus := map[string]int{}
	for _, d := range doms {
		vcpus[d.UUID] = d.VCPUs
	}
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.vmHist == nil {
		n.vmHist = map[string][]VMPoint{}
	}
	if n.vmPrev == nil { // also after a reconnect, which keeps vmHist
		n.vmPrev = map[string]vmPrev{}
	}
	seen := map[string]bool{}
	for _, st := range stats {
		seen[st.UUID] = true
		prev, ok := n.vmPrev[st.UUID]
		// Ignore samples that come right after another one (a manual
		// refresh): rates over a few ms are meaningless.
		if ok && now.Sub(prev.at) < n.poll/2 {
			continue
		}
		n.vmPrev[st.UUID] = vmPrev{at: now, st: st}
		if !ok || st.CPUTime < prev.st.CPUTime || st.CPUTime == 0 {
			continue
		}
		dt := now.Sub(prev.at).Seconds()
		if dt <= 0 {
			continue
		}
		rate := func(a, b uint64) float64 {
			if a < b {
				return 0
			}
			return float64(a-b) / dt
		}
		p := VMPoint{T: now.UnixMilli(),
			DiskRd: rate(st.BlockRd, prev.st.BlockRd), DiskWr: rate(st.BlockWr, prev.st.BlockWr),
			NetRx: rate(st.NetRx, prev.st.NetRx), NetTx: rate(st.NetTx, prev.st.NetTx),
		}
		if v := vcpus[st.UUID]; v > 0 {
			p.CPU = round1(min(100, float64(st.CPUTime-prev.st.CPUTime)/(dt*1e9*float64(v))*100))
		}
		// Prefer the guest's own view (balloon stats); fall back to the
		// host-side resident set.
		switch {
		case st.MemAvail > 0 && st.MemUsable > 0 && st.MemUsable <= st.MemAvail:
			p.MemTotal, p.MemUsed = st.MemAvail, st.MemAvail-st.MemUsable
		case st.MemRSS > 0:
			p.MemTotal, p.MemUsed = st.MemCurrent, min(st.MemRSS, st.MemCurrent)
		default:
			p.MemTotal = st.MemCurrent
		}
		h := n.vmHist[st.UUID]
		if l := len(h); l > 0 && h[l-1].T >= p.T {
			h = h[:l-1] // same millisecond as the last sample: replace it
		}
		h = append(h, p)
		if len(h) > n.histN {
			h = h[len(h)-n.histN:]
		}
		n.vmHist[st.UUID] = h
		n.rec.Add(history.VMSeries(st.UUID), now, vmValues(p))
	}
	for id := range n.vmPrev {
		if !seen[id] {
			delete(n.vmPrev, id)
		}
	}
	// Drop history of domains that are gone (undefined or migrated away).
	known := map[string]bool{}
	for _, d := range doms {
		known[d.UUID] = true
	}
	for id := range n.vmHist {
		if !known[id] {
			delete(n.vmHist, id)
		}
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Console opens the serial console of a VM through virsh on the node.
func (n *Node) Console(ctx context.Context, name string, cols, rows int) (transport.Shell, error) {
	uri := "qemu:///system"
	if strings.Contains(n.cfg.URI, "/session") {
		uri = "qemu:///session"
	}
	return n.t.Shell(ctx, "LANG=C.UTF-8 exec virsh -c "+uri+" console --force "+shellQuote(name), cols, rows)
}
