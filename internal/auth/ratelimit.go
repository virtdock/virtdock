package auth

import (
	"sync"
	"time"
)

// limiter counts failed attempts per key (a client address or a user name)
// and blocks a key once it reaches max failures within window. A success
// does not reset it, so guessing cannot be interleaved with known-good
// logins.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
	now    func() time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, fails: map[string][]time.Time{}, now: time.Now}
}

// prune drops attempts older than the window; callers hold l.mu.
func (l *limiter) prune(key string) []time.Time {
	cut := l.now().Add(-l.window)
	ts := l.fails[key]
	i := 0
	for i < len(ts) && ts[i].Before(cut) {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = ts
	}
	return ts
}

// blocked reports whether any of the keys is over the limit, and for how
// long it stays blocked.
func (l *limiter) blocked(keys ...string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var wait time.Duration
	for _, k := range keys {
		if ts := l.prune(k); len(ts) >= l.max {
			if w := ts[len(ts)-l.max].Add(l.window).Sub(l.now()); w > wait {
				wait = w
			}
		}
	}
	return wait > 0, wait
}

// fail records a failed attempt for every key.
func (l *limiter) fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		l.fails[k] = append(l.prune(k), now)
	}
	// Bound memory: forget keys whose attempts have all expired.
	if len(l.fails) > 10000 {
		for k := range l.fails {
			l.prune(k)
		}
	}
}
