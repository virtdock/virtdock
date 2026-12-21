package cluster

import (
	"context"
	"hash/fnv"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
)

// topicReleased: an instance gave keys up; the others look at once, so
// a handover doesn't wait for their next round.
const topicReleased = "cluster.released"

// Owner returns the ID of the instance that should own key, by
// rendezvous hashing over the live members that aren't draining: every
// instance computes the same answer, and when an instance comes or goes
// only the keys it gains or loses move.
func (c *Cluster) Owner(key string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return ownerOf(key, c.members)
}

func ownerOf(key string, members []Member) string {
	var best string
	var bestScore uint64
	for _, m := range members {
		if m.Draining {
			continue
		}
		if s := score(key, m.ID); best == "" || s > bestScore {
			best, bestScore = m.ID, s
		}
	}
	return best
}

func score(key, id string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(id))
	// FNV alone spreads similar strings badly; finish with splitmix64.
	x := h.Sum64()
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// Shard spreads a set of keys (node IDs) over the instances: each key
// gets one owner, the one Owner names, which holds a lease on it so that
// two instances never own a key at the same time, not even while the
// members change. onChange tells the owner when it gains or loses a key.
type Shard struct {
	c        *Cluster
	prefix   string
	onChange func(key string, owned bool)

	mu   sync.Mutex
	keys map[string]*claim
}

type claim struct {
	owned   bool
	renewed time.Time // last successful Acquire
}

// NewShard creates a shard whose leases are named prefix+key. onChange
// is called from the cluster's goroutine, or from Add, never concurrently
// for one key; it must not call Add or Remove (they wait for the round
// that is calling it).
func (c *Cluster) NewShard(prefix string, onChange func(key string, owned bool)) *Shard {
	s := &Shard{c: c, prefix: prefix, onChange: onChange, keys: map[string]*claim{}}
	c.mu.Lock()
	c.shards = append(c.shards, s)
	c.mu.Unlock()
	return s
}

// Add puts key in the shard and claims it now if it's this instance's,
// so a single virtdock owns its nodes from the start.
func (s *Shard) Add(ctx context.Context, key string) {
	s.mu.Lock()
	if _, ok := s.keys[key]; ok {
		s.mu.Unlock()
		return
	}
	s.keys[key] = &claim{}
	s.mu.Unlock()
	s.c.workMu.Lock()
	defer s.c.workMu.Unlock()
	s.syncKey(ctx, key)
}

// Remove takes key out of the shard, giving its lease up. It doesn't call
// onChange: the caller is dropping the key anyway.
func (s *Shard) Remove(ctx context.Context, key string) {
	s.mu.Lock()
	cl, ok := s.keys[key]
	delete(s.keys, key)
	s.mu.Unlock()
	if ok && cl.owned {
		_ = s.c.b.Release(ctx, s.prefix+key, s.c.ID())
	}
}

// Owns reports whether this instance owns key now.
func (s *Shard) Owns(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cl, ok := s.keys[key]
	return ok && cl.owned
}

// syncShards is a round over every shard; called with c.workMu held.
func (c *Cluster) syncShards(ctx context.Context) {
	c.mu.RLock()
	shards := slices.Clone(c.shards)
	c.mu.RUnlock()
	for _, s := range shards {
		s.sync(ctx)
	}
}

func (s *Shard) sync(ctx context.Context) {
	s.mu.Lock()
	keys := slices.Sorted(maps.Keys(s.keys))
	s.mu.Unlock()
	released := false
	for _, k := range keys {
		if s.syncKey(ctx, k) {
			released = true
		}
	}
	if released {
		s.c.send(ctx, topicReleased, nil)
	}
}

// syncKey claims, keeps or gives up one key, and reports whether it gave
// it up. Called with c.workMu held.
func (s *Shard) syncKey(ctx context.Context, key string) (released bool) {
	s.c.mu.RLock()
	want := !s.c.draining && ownerOf(key, s.c.members) == s.c.self.ID
	self, ttl, tick := s.c.self.ID, s.c.ttl, s.c.tick
	s.c.mu.RUnlock()

	s.mu.Lock()
	cl, ok := s.keys[key]
	if !ok {
		s.mu.Unlock()
		return false
	}
	was, renewed := cl.owned, cl.renewed
	s.mu.Unlock()

	now := time.Now()
	owned := false
	switch {
	case want:
		rctx, cancel := context.WithTimeout(ctx, tick)
		ok, err := s.c.b.Acquire(rctx, s.prefix+key, self, "", ttl)
		cancel()
		if err == nil {
			owned = ok
			if ok {
				renewed = now
			}
		} else {
			// Keep it while the lease surely holds, as the leader does.
			owned = was && now.Sub(renewed) < ttl-tick
			if ctx.Err() == nil {
				slog.Warn("cluster: renewing a claim failed", "key", s.prefix+key, "err", err)
			}
		}
	case was:
		if err := s.c.b.Release(ctx, s.prefix+key, self); err != nil {
			slog.Warn("cluster: releasing a claim failed", "key", s.prefix+key, "err", err)
		}
		released = true
	}

	s.mu.Lock()
	cl, ok = s.keys[key]
	if ok {
		cl.owned, cl.renewed = owned, renewed
	}
	s.mu.Unlock()
	if ok && owned != was && s.onChange != nil {
		s.onChange(key, owned)
	}
	return released
}

// releaseAll gives every key up (Drain).
func (s *Shard) releaseAll(ctx context.Context) {
	s.mu.Lock()
	var gone []string
	for k, cl := range s.keys {
		if cl.owned {
			cl.owned = false
			gone = append(gone, k)
		}
	}
	s.mu.Unlock()
	slices.Sort(gone)
	for _, k := range gone {
		if s.onChange != nil {
			s.onChange(k, false)
		}
		if err := s.c.b.Release(ctx, s.prefix+k, s.c.ID()); err != nil {
			slog.Warn("cluster: releasing a claim failed", "key", s.prefix+k, "err", err)
		}
	}
	if len(gone) > 0 {
		s.c.send(ctx, topicReleased, nil)
	}
}
