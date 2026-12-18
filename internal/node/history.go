package node

import (
	"context"
	"math"
	"time"

	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/store"
)

func nodeValues(p MetricPoint) map[string]float64 {
	return map[string]float64{
		"cpu": p.CPU, "mem": p.Mem, "memUsed": float64(p.MemUsed), "memTotal": float64(p.MemTotal),
		"load1": p.Load1, "netRx": p.NetRx, "netTx": p.NetTx, "vms": float64(p.VMs),
	}
}

func nodePoint(s store.Sample) MetricPoint {
	v := s.Values
	return MetricPoint{
		T: s.T, CPU: round1(v["cpu"]), Mem: round1(v["mem"]),
		MemUsed: toUint(v["memUsed"]), MemTotal: toUint(v["memTotal"]),
		Load1: math.Round(v["load1"]*100) / 100, NetRx: math.Round(v["netRx"]), NetTx: math.Round(v["netTx"]),
		VMs: int(math.Round(v["vms"])),
	}
}

func vmValues(p VMPoint) map[string]float64 {
	return map[string]float64{
		"cpu": p.CPU, "memUsed": float64(p.MemUsed), "memTotal": float64(p.MemTotal),
		"diskRd": p.DiskRd, "diskWr": p.DiskWr, "netRx": p.NetRx, "netTx": p.NetTx,
	}
}

func vmPoint(s store.Sample) VMPoint {
	v := s.Values
	return VMPoint{
		T: s.T, CPU: round1(v["cpu"]), MemUsed: toUint(v["memUsed"]), MemTotal: toUint(v["memTotal"]),
		DiskRd: math.Round(v["diskRd"]), DiskWr: math.Round(v["diskWr"]),
		NetRx: math.Round(v["netRx"]), NetTx: math.Round(v["netTx"]),
	}
}

func toUint(f float64) uint64 {
	if f <= 0 || math.IsNaN(f) {
		return 0
	}
	return uint64(math.Round(f))
}

// HistoryRange returns the node's metrics in [from, to), at most about
// points of them: the samples in memory when they reach back far enough
// (or the history is off), otherwise averages from the database.
func (n *Node) HistoryRange(ctx context.Context, from, to time.Time, points int) ([]MetricPoint, error) {
	n.mu.RLock()
	inMemory := len(n.history) > 0 && n.history[0].T <= from.UnixMilli()
	n.mu.RUnlock()
	if inMemory || !n.rec.Enabled() {
		var out []MetricPoint
		for _, p := range n.History(from.UnixMilli() - 1) {
			if p.T < to.UnixMilli() {
				out = append(out, p)
			}
		}
		return nonNil(out), nil
	}
	samples, err := n.rec.Query(ctx, history.NodeSeries(n.cfg.ID), from, to, points)
	if err != nil {
		return nil, err
	}
	out := make([]MetricPoint, len(samples))
	for i, s := range samples {
		out[i] = nodePoint(s)
	}
	return out, nil
}

// VMHistoryRange is HistoryRange for one VM.
func (n *Node) VMHistoryRange(ctx context.Context, name string, from, to time.Time, points int) ([]VMPoint, error) {
	d, ok := n.Domain(name)
	if !ok {
		return []VMPoint{}, nil
	}
	n.mu.RLock()
	h := n.vmHist[d.UUID]
	inMemory := len(h) > 0 && h[0].T <= from.UnixMilli()
	n.mu.RUnlock()
	if inMemory || !n.rec.Enabled() {
		var out []VMPoint
		for _, p := range n.VMHistory(name, from.UnixMilli()-1) {
			if p.T < to.UnixMilli() {
				out = append(out, p)
			}
		}
		return nonNil(out), nil
	}
	samples, err := n.rec.Query(ctx, history.VMSeries(d.UUID), from, to, points)
	if err != nil {
		return nil, err
	}
	out := make([]VMPoint, len(samples))
	for i, s := range samples {
		out[i] = vmPoint(s)
	}
	return out, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// RecentHistory is History(0), reaching back as far as the in-memory
// window (historySize × pollInterval, at least an hour) even just after
// virtdock started:
// before the first sample in memory, minute averages from the database fill
// in. The live charts load this once, then follow new samples.
func (n *Node) RecentHistory(ctx context.Context) []MetricPoint {
	mem := n.History(0)
	var first int64
	if len(mem) > 0 {
		first = mem[0].T
	}
	from, to, ok := n.backfillWindow(first)
	if !ok {
		return mem
	}
	samples, err := n.rec.Query(ctx, history.NodeSeries(n.cfg.ID), from, to, n.histN)
	if err != nil {
		return mem
	}
	var out []MetricPoint
	for _, s := range samples {
		if s.T+int64(s.Res/time.Millisecond) <= to.UnixMilli() {
			out = append(out, nodePoint(s))
		}
	}
	return append(out, mem...)
}

// VMRecentHistory is RecentHistory for one VM.
func (n *Node) VMRecentHistory(ctx context.Context, name string) []VMPoint {
	mem := n.VMHistory(name, 0)
	d, ok := n.Domain(name)
	if !ok {
		return mem
	}
	var first int64
	if len(mem) > 0 {
		first = mem[0].T
	}
	from, to, ok := n.backfillWindow(first)
	if !ok {
		return mem
	}
	samples, err := n.rec.Query(ctx, history.VMSeries(d.UUID), from, to, n.histN)
	if err != nil {
		return mem
	}
	var out []VMPoint
	for _, s := range samples {
		if s.T+int64(s.Res/time.Millisecond) <= to.UnixMilli() {
			out = append(out, vmPoint(s))
		}
	}
	return append(out, mem...)
}

// liveWindow is the longest range the UI draws from live samples (its
// "1h"); the first load reaches back at least that far.
const liveWindow = time.Hour

// backfillWindow is the part of the in-memory window (at least
// liveWindow) before first, the oldest sample in memory (0 for none); ok is
// false when there's nothing worth reading.
func (n *Node) backfillWindow(first int64) (from, to time.Time, ok bool) {
	if !n.rec.Enabled() {
		return
	}
	now := time.Now()
	from, to = now.Add(-max(time.Duration(n.histN)*n.poll, liveWindow)), now
	if first > 0 {
		to = time.UnixMilli(first)
	}
	return from, to, to.Sub(from) >= 2*time.Minute
}
