// Package history keeps the long-term metric history behind the graphs:
// one-minute and one-hour averages of every node's and VM's metrics, in
// the database. The full-resolution samples of the last hour or so stay
// in memory (internal/node); this is for "the last week".
//
// Measurements are averaged in memory per series and minute; when a minute
// is over its average is written, and the hour it belongs to is computed
// again from the hour's minute averages. Both are upserts, so a restart, or
// several virtdock instances recording the same node, can't double count.
package history

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/store"
)

// Recorder averages measurements and writes them to the store. A nil
// *Recorder records nothing.
type Recorder struct {
	st             store.Store
	minutes, hours time.Duration // how long each resolution is kept
	now            func() time.Time

	mu      sync.Mutex
	open    map[string]*bucket // series → the minute being averaged
	q       chan []store.Sample
	dropped int
	done    chan struct{}
	// pruneIf, when set, says whether this instance deletes old averages
	// (only the cluster's leader does; see PruneIf).
	pruneIf func() bool
}

type bucket struct {
	t   int64 // minute start, unix ms
	n   int
	sum map[string]float64
}

// New returns a recorder keeping minute averages for minutes and hour
// averages for hours. Call Run to start writing.
func New(st store.Store, minutes, hours time.Duration) *Recorder {
	return &Recorder{
		st: st, minutes: minutes, hours: hours, now: time.Now,
		open: map[string]*bucket{},
		q:    make(chan []store.Sample, 256),
		done: make(chan struct{}),
	}
}

// PruneIf makes the recorder delete averages past their retention only
// while f returns true, so several instances sharing a database don't all
// do it. Call before Run.
func (r *Recorder) PruneIf(f func() bool) { r.pruneIf = f }

// NodeSeries and VMSeries name the series of a node and of a VM. A VM's
// series is by UUID, so its history follows it when it migrates.
func NodeSeries(id string) string { return "node/" + id }
func VMSeries(uuid string) string { return "vm/" + uuid }
func (r *Recorder) Enabled() bool { return r != nil }

// Add records one measurement. It never blocks on the database: it's
// called from the poll loops.
func (r *Recorder) Add(series string, at time.Time, values map[string]float64) {
	if r == nil {
		return
	}
	t := at.Truncate(store.Minute).UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.open[series]
	if b != nil && b.t != t {
		r.closeLocked(map[string]*bucket{series: b})
		b = nil
	}
	if b == nil {
		b = &bucket{t: t, sum: map[string]float64{}}
		r.open[series] = b
	}
	b.n++
	for k, v := range values {
		b.sum[k] += v
	}
}

// closeLocked queues the averages of these buckets for writing and forgets
// them.
func (r *Recorder) closeLocked(buckets map[string]*bucket) {
	var out []store.Sample
	for series, b := range buckets {
		delete(r.open, series)
		if b.n == 0 {
			continue
		}
		avg := make(map[string]float64, len(b.sum))
		for k, v := range b.sum {
			avg[k] = v / float64(b.n)
		}
		out = append(out, store.Sample{Series: series, Res: store.Minute, T: b.t, N: b.n, Values: avg})
	}
	if len(out) == 0 {
		return
	}
	select {
	case r.q <- out:
	default:
		// The database is down or slow; losing history beats stalling
		// the poll loops.
		r.dropped += len(out)
		if r.dropped == len(out) || r.dropped%1000 < len(out) {
			slog.Warn("metric history: database too slow, dropping averages", "dropped", r.dropped)
		}
	}
}

// Run writes queued averages, closes minutes no measurement arrived for
// (a node gone offline), and deletes averages past their retention. It
// returns when ctx is done, after writing what's left; Wait waits for
// that.
func (r *Recorder) Run(ctx context.Context) {
	defer close(r.done)
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	r.prune(ctx)
	for {
		select {
		case batch := <-r.q:
			r.write(batch)
		case <-tick.C:
			r.closeStale()
		case <-prune.C:
			r.prune(ctx)
		case <-ctx.Done():
			r.mu.Lock()
			r.closeLocked(maps.Clone(r.open)) // partial minutes: better than nothing
			r.mu.Unlock()
			for {
				select {
				case batch := <-r.q:
					r.write(batch)
				default:
					return
				}
			}
		}
	}
}

// Wait waits until Run has returned.
func (r *Recorder) Wait() {
	if r != nil {
		<-r.done
	}
}

func (r *Recorder) closeStale() {
	cur := r.now().Truncate(store.Minute).UnixMilli()
	r.mu.Lock()
	defer r.mu.Unlock()
	stale := map[string]*bucket{}
	for s, b := range r.open {
		if b.t < cur {
			stale[s] = b
		}
	}
	r.closeLocked(stale)
}

// write stores averages. It doesn't take Run's context: averages queued
// when virtdock is told to stop must still be written.
func (r *Recorder) write(minutes []store.Sample) {
	wctx, cancel := store.Ctx()
	defer cancel()
	if err := r.st.WriteSamples(wctx, minutes); err != nil {
		slog.Warn("metric history: writing minute averages failed", "err", err)
		return
	}
	var hours []store.Sample
	for _, m := range minutes {
		h, err := r.rollup(wctx, m.Series, time.UnixMilli(m.T).Truncate(store.Hour))
		if err != nil {
			slog.Warn("metric history: hour average", "series", m.Series, "err", err)
			continue
		}
		hours = append(hours, h)
	}
	if err := r.st.WriteSamples(wctx, hours); err != nil {
		slog.Warn("metric history: writing hour averages failed", "err", err)
	}
}

// rollup averages a series' minutes of one hour.
func (r *Recorder) rollup(ctx context.Context, series string, hour time.Time) (store.Sample, error) {
	mins, err := r.st.ReadSamples(ctx, series, store.Minute, hour, hour.Add(store.Hour))
	if err != nil {
		return store.Sample{}, err
	}
	return merge(series, store.Hour, hour.UnixMilli(), mins), nil
}

// merge averages samples, weighted by how many measurements each has.
func merge(series string, res time.Duration, t int64, in []store.Sample) store.Sample {
	out := store.Sample{Series: series, Res: res, T: t, Values: map[string]float64{}}
	for _, s := range in {
		for k, v := range s.Values {
			out.Values[k] += v * float64(s.N)
		}
		out.N += s.N
	}
	if out.N > 0 {
		for k := range out.Values {
			out.Values[k] /= float64(out.N)
		}
	}
	return out
}

func (r *Recorder) prune(ctx context.Context) {
	if r.pruneIf != nil && !r.pruneIf() {
		return
	}
	now := r.now()
	for _, p := range []struct {
		res  time.Duration
		keep time.Duration
	}{{store.Minute, r.minutes}, {store.Hour, r.hours}} {
		pctx, cancel := context.WithTimeout(ctx, time.Minute)
		n, err := r.st.PruneSamples(pctx, p.res, now.Add(-p.keep))
		cancel()
		if err != nil && ctx.Err() == nil { // not just stopping
			slog.Warn("metric history: pruning failed", "res", p.res, "err", err)
		} else if n > 0 {
			slog.Debug("metric history pruned", "res", p.res, "deleted", n)
		}
	}
}

// Query returns a series' averages in [from, to), at most about points of
// them: minute averages for short ranges still within their retention,
// hour averages otherwise, merged into wider buckets when there are too
// many.
func (r *Recorder) Query(ctx context.Context, series string, from, to time.Time, points int) ([]store.Sample, error) {
	if points <= 0 {
		points = 500
	}
	span := to.Sub(from)
	res := store.Hour
	// Minutes while there aren't many more of them than points (reading
	// tens of thousands of rows to draw 500 is wasteful), and while they
	// still exist for the whole range.
	if span <= time.Duration(points)*4*store.Minute && !from.Before(r.now().Add(-r.minutes)) {
		res = store.Minute
	}
	samples, err := r.st.ReadSamples(ctx, series, res, from.Truncate(res), to)
	if err != nil {
		return nil, err
	}
	return Downsample(samples, span, points), nil
}

// Downsample merges consecutive samples into buckets so that a span has
// at most about points of them.
func Downsample(in []store.Sample, span time.Duration, points int) []store.Sample {
	if len(in) <= points || len(in) == 0 {
		return in
	}
	res := in[0].Res
	step := (span/time.Duration(points) + res - 1) / res * res // a whole number of res
	if step <= res {
		return in
	}
	ms := step.Milliseconds()
	var out []store.Sample
	var group []store.Sample
	cur := int64(-1)
	flush := func() {
		if len(group) > 0 {
			out = append(out, merge(group[0].Series, step, cur, group))
			group = group[:0]
		}
	}
	for _, s := range in {
		b := s.T - s.T%ms
		if b != cur {
			flush()
			cur = b
		}
		group = append(group, s)
	}
	flush()
	return out
}
