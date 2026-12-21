// Package clustertest checks that a cluster backend behaves as the
// cluster package expects. Each backend's tests call Conformance.
package clustertest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
)

// Conformance runs the shared checks. join returns a new connection to
// the same cluster each time it's called (one per simulated instance);
// the test closes them.
func Conformance(t *testing.T, join func(t *testing.T) cluster.Backend) {
	t.Run("PubSub", func(t *testing.T) { pubSub(t, join) })
	t.Run("Leases", func(t *testing.T) { leases(t, join) })
	t.Run("LeaseExpiry", func(t *testing.T) { leaseExpiry(t, join) })
}

// unique returns a name nobody else uses: real backends keep leases
// between test runs.
func unique(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b) + "/"
}

type inbox struct {
	mu   sync.Mutex
	msgs []cluster.Message
	got  chan struct{}
}

func listen(b cluster.Backend, topic string) *inbox {
	in := &inbox{got: make(chan struct{}, 1000)}
	b.Subscribe(func(m cluster.Message) {
		if m.Topic != topic {
			return // other tests, or the backend's own messages
		}
		in.mu.Lock()
		in.msgs = append(in.msgs, m)
		in.mu.Unlock()
		in.got <- struct{}{}
	})
	return in
}

func (in *inbox) wait(t *testing.T, n int) []cluster.Message {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		in.mu.Lock()
		if len(in.msgs) >= n {
			out := append([]cluster.Message(nil), in.msgs...)
			in.mu.Unlock()
			return out
		}
		in.mu.Unlock()
		select {
		case <-in.got:
		case <-deadline:
			t.Fatalf("got %d messages, want %d", len(in.msgs), n)
		}
	}
}

func pubSub(t *testing.T, join func(t *testing.T) cluster.Backend) {
	ctx := context.Background()
	a, b := join(t), join(t)
	topic := strings.TrimSuffix(unique("test."), "/")
	ina, inb := listen(a, topic), listen(b, topic)

	big := bytes.Repeat([]byte(`{"name":"vm-0123456789","state":"running"},`), 5000) // ~200 KB
	noise := make([]byte, 10000)
	_, _ = rand.Read(noise)
	random := []byte(hex.EncodeToString(noise)) // 20 KB that doesn't compress well
	sent := []cluster.Message{
		{Topic: topic, From: "a", Data: []byte(`{"n":1}`)},
		{Topic: topic, From: "a", Data: big},
		{Topic: topic, From: "a", Data: random},
		{Topic: topic, From: "a", Data: nil},
		{Topic: topic, From: "a", Data: []byte("ünïcode ✓")},
	}
	// Subscriptions on real servers take a moment to become active.
	time.Sleep(200 * time.Millisecond)
	for _, m := range sent {
		if err := a.Publish(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	for name, in := range map[string]*inbox{"sender": ina, "other": inb} {
		got := in.wait(t, len(sent))
		for i, m := range got[:len(sent)] {
			if m.Topic != sent[i].Topic || m.From != sent[i].From || !bytes.Equal(m.Data, sent[i].Data) {
				t.Errorf("%s: message %d = %q from %q (%d bytes), want %q from %q (%d bytes)",
					name, i, m.Topic, m.From, len(m.Data), sent[i].Topic, sent[i].From, len(sent[i].Data))
			}
		}
	}
}

func leases(t *testing.T, join func(t *testing.T) cluster.Backend) {
	ctx := context.Background()
	b := join(t)
	p := unique("test/")
	must := func(ok bool, err error) bool {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !must(b.Acquire(ctx, p+"x", "h1", "one", time.Minute)) {
		t.Fatal("a free lease wasn't granted")
	}
	if must(b.Acquire(ctx, p+"x", "h2", "two", time.Minute)) {
		t.Fatal("a held lease was granted to someone else")
	}
	if !must(b.Acquire(ctx, p+"x", "h1", "renewed", time.Minute)) {
		t.Fatal("the holder couldn't renew its lease")
	}
	if !must(b.Acquire(ctx, p+"y", "h2", "", time.Minute)) {
		t.Fatal("a second lease wasn't granted")
	}
	if !must(b.Acquire(ctx, unique("other/")+"z", "h3", "", time.Minute)) {
		t.Fatal("a lease outside the prefix wasn't granted")
	}
	ls, err := b.List(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].Name != p+"x" || ls[0].Holder != "h1" || ls[0].Value != "renewed" || ls[1].Name != p+"y" {
		t.Fatalf("List = %+v", ls)
	}
	if until := time.Until(ls[0].Expires); until < 30*time.Second || until > 2*time.Minute {
		t.Errorf("lease expires in %s, want about a minute", until)
	}
	if err := b.Release(ctx, p+"x", "h2"); err != nil {
		t.Fatal(err)
	}
	if must(b.Acquire(ctx, p+"x", "h2", "", time.Minute)) {
		t.Fatal("Release by someone who doesn't hold the lease released it")
	}
	if err := b.Release(ctx, p+"x", "h1"); err != nil {
		t.Fatal(err)
	}
	if !must(b.Acquire(ctx, p+"x", "h2", "", time.Minute)) {
		t.Fatal("a released lease wasn't granted")
	}
	for _, n := range []string{p + "x", p + "y"} {
		_ = b.Release(ctx, n, "h2")
	}
}

func leaseExpiry(t *testing.T, join func(t *testing.T) cluster.Backend) {
	ctx := context.Background()
	a, b := join(t), join(t)
	p := unique("test/")
	if ok, err := a.Acquire(ctx, p+"e", "h1", "", time.Second); err != nil || !ok {
		t.Fatalf("Acquire = %v, %v", ok, err)
	}
	time.Sleep(1500 * time.Millisecond)
	ls, err := b.List(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 0 {
		t.Fatalf("an expired lease is listed: %+v", ls)
	}
	if ok, err := b.Acquire(ctx, p+"e", "h2", "", time.Minute); err != nil || !ok {
		t.Fatalf("an expired lease wasn't granted: %v, %v", ok, err)
	}
	_ = b.Release(ctx, p+"e", "h2")
}

// Reconnect checks that after the backend's connection for messages is
// cut (by kill), it delivers TopicResync and then messages again.
func Reconnect(t *testing.T, b cluster.Backend, kill func()) {
	ctx := context.Background()
	topic := strings.TrimSuffix(unique("test."), "/")
	resync := make(chan struct{}, 10)
	in := listen(b, topic)
	b.Subscribe(func(m cluster.Message) {
		if m.Topic == cluster.TopicResync {
			resync <- struct{}{}
		}
	})
	kill()
	select {
	case <-resync:
	case <-time.After(20 * time.Second):
		t.Fatal("no resync after the connection was cut")
	}
	if err := b.Publish(ctx, cluster.Message{Topic: topic, From: "x", Data: []byte("after")}); err != nil {
		t.Fatal(err)
	}
	if got := in.wait(t, 1); string(got[0].Data) != "after" {
		t.Fatalf("got %q after reconnecting", got[0].Data)
	}
}
