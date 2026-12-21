package cluster

import "sync"

// Fanout hands messages to subscribers, each on its own goroutine and in
// order. Backends that receive messages from a server use it to
// implement Broker.Subscribe.
type Fanout struct {
	mu     sync.Mutex
	subs   map[*subscriber]struct{}
	closed bool
}

// Subscribe adds fn; see Broker.Subscribe.
func (f *Fanout) Subscribe(fn func(Message)) (stop func()) {
	s := newSubscriber(fn)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		s.stop()
		return func() {}
	}
	if f.subs == nil {
		f.subs = map[*subscriber]struct{}{}
	}
	f.subs[s] = struct{}{}
	return func() {
		f.mu.Lock()
		delete(f.subs, s)
		f.mu.Unlock()
		s.stop()
	}
}

// Deliver queues m for every subscriber. It never blocks.
func (f *Fanout) Deliver(m Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.subs {
		s.push(m)
	}
}

// Close stops every subscription.
func (f *Fanout) Close() {
	f.mu.Lock()
	subs := f.subs
	f.subs, f.closed = nil, true
	f.mu.Unlock()
	for s := range subs {
		s.stop()
	}
}

// subscriber hands messages to fn on its own goroutine, in order. Its
// queue has no limit, so Publish never blocks and a handler may publish.
type subscriber struct {
	fn func(Message)

	mu      sync.Mutex
	queue   []Message
	wake    chan struct{}
	stopped bool
	done    chan struct{}
}

func newSubscriber(fn func(Message)) *subscriber {
	s := &subscriber{fn: fn, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go s.run()
	return s
}

func (s *subscriber) push(m Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.queue = append(s.queue, m)
	select { // never blocks; wake is closed only under s.mu, when stopped
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *subscriber) run() {
	defer close(s.done)
	for range s.wake {
		for {
			s.mu.Lock()
			if s.stopped {
				s.mu.Unlock()
				return
			}
			if len(s.queue) == 0 {
				s.mu.Unlock()
				break
			}
			m := s.queue[0]
			s.queue[0] = Message{}
			s.queue = s.queue[1:]
			s.mu.Unlock()
			s.fn(m)
		}
	}
}

// stop ends delivery; messages still queued are dropped. It doesn't wait
// for a running fn, which may be the caller.
func (s *subscriber) stop() {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		s.queue = nil
		close(s.wake)
	}
	s.mu.Unlock()
}
