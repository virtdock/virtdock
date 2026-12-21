// Package valkeycluster is the cluster backend on Valkey (or Redis): for
// clusters where many nodes report often, so the messages between
// instances are better kept off the database.
//
//   - Messages are published on the channel "virtdock" (binary safe, no
//     size limit to speak of).
//   - Leases are hashes virtdock:lease:<name> {h: holder, v: value} with
//     an expiry; small Lua scripts check the holder atomically.
package valkeycluster

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/valkey-io/valkey-go"
	"github.com/virtdock/virtdock/internal/cluster"
)

const (
	channel   = "virtdock"
	keyPrefix = "virtdock:lease:"
)

var (
	acquireScript = valkey.NewLuaScript(`
local h = redis.call('HGET', KEYS[1], 'h')
if h and h ~= ARGV[1] then return 0 end
redis.call('HSET', KEYS[1], 'h', ARGV[1], 'v', ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1`)
	releaseScript = valkey.NewLuaScript(`
if redis.call('HGET', KEYS[1], 'h') == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)
)

// Backend is a cluster.Backend on Valkey.
type Backend struct {
	client valkey.Client
	fanout cluster.Fanout

	cancel context.CancelFunc
	done   chan struct{}
}

var _ cluster.Backend = (*Backend)(nil)

// Open connects to the server at url: valkey://, valkeys:// (TLS),
// redis://, rediss:// or unix://, with an optional password and database
// number (valkey://:password@host:6379/0).
func Open(ctx context.Context, url string) (*Backend, error) {
	opt, err := valkey.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("valkey URL: %w", err)
	}
	opt.DisableCache = true // plain commands; no client-side caching
	client, err := valkey.NewClient(opt)
	if err != nil {
		return nil, fmt.Errorf("connecting to valkey: %w", err)
	}
	b := &Backend{client: client, done: make(chan struct{})}
	// Subscribed before Open returns, so nothing sent after it is missed.
	wait, release, err := b.subscribe(ctx)
	if err != nil {
		client.Close()
		return nil, err
	}
	// Receiving lasts until Close, not until ctx (which only bounds Open).
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.cancel = cancel
	go b.receive(rctx, wait, release)
	return b, nil
}

func (b *Backend) Name() string { return "valkey" }
func (b *Backend) Shared() bool { return true }

// subscribe takes a connection of its own, subscribes it to the channel
// and waits until the server confirms. wait reports when the connection
// breaks; release gives the connection back.
func (b *Backend) subscribe(ctx context.Context) (wait <-chan error, release func(), err error) {
	conn, release := b.client.Dedicate()
	subscribed := make(chan struct{})
	var once sync.Once
	wait = conn.SetPubSubHooks(valkey.PubSubHooks{
		OnMessage: func(m valkey.PubSubMessage) {
			msg, err := cluster.Decode([]byte(m.Message))
			if err != nil {
				slog.Warn("cluster: dropping a message", "err", err)
				return
			}
			b.fanout.Deliver(msg)
		},
		OnSubscription: func(s valkey.PubSubSubscription) {
			if s.Kind == "subscribe" {
				once.Do(func() { close(subscribed) })
			}
		},
	})
	if err := conn.Do(ctx, conn.B().Subscribe().Channel(channel).Build()).Error(); err != nil {
		release()
		return nil, nil, fmt.Errorf("subscribing on valkey: %w", err)
	}
	select {
	case <-subscribed:
		return wait, release, nil
	case err := <-wait:
		release()
		return nil, nil, fmt.Errorf("subscribing on valkey: %w", err)
	case <-ctx.Done():
		release()
		return nil, nil, ctx.Err()
	}
}

// receive keeps the subscription up until ctx ends, resubscribing when
// the connection breaks (and then telling everyone to resync).
func (b *Backend) receive(ctx context.Context, wait <-chan error, release func()) {
	defer close(b.done)
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			release()
			return
		case err := <-wait:
			release()
			slog.Warn("cluster: lost the valkey subscription; reconnecting", "err", err)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			var err error
			if wait, release, err = b.subscribe(ctx); err == nil {
				break
			}
			slog.Warn("cluster: resubscribing on valkey failed", "err", err)
			backoff = min(2*backoff, 30*time.Second)
		}
		backoff = time.Second
		b.fanout.Deliver(cluster.Message{Topic: cluster.TopicResync})
	}
}

func (b *Backend) Publish(ctx context.Context, m cluster.Message) error {
	return b.client.Do(ctx, b.client.B().Publish().Channel(channel).Message(string(cluster.Encode(m))).Build()).Error()
}

func (b *Backend) Subscribe(fn func(cluster.Message)) func() { return b.fanout.Subscribe(fn) }

func (b *Backend) Acquire(ctx context.Context, name, holder, value string, ttl time.Duration) (bool, error) {
	n, err := acquireScript.Exec(ctx, b.client, []string{keyPrefix + name},
		[]string{holder, value, fmt.Sprint(max(ttl.Milliseconds(), 1))}).AsInt64()
	return n == 1, err
}

func (b *Backend) Release(ctx context.Context, name, holder string) error {
	return releaseScript.Exec(ctx, b.client, []string{keyPrefix + name}, []string{holder}).Error()
}

func (b *Backend) List(ctx context.Context, prefix string) ([]cluster.Lease, error) {
	var keys []string
	cursor := uint64(0)
	for {
		e, err := b.client.Do(ctx, b.client.B().Scan().Cursor(cursor).Match(keyPrefix+globEscape(prefix)+"*").Count(200).Build()).AsScanEntry()
		if err != nil {
			return nil, err
		}
		keys = append(keys, e.Elements...)
		if cursor = e.Cursor; cursor == 0 {
			break
		}
	}
	slices.Sort(keys)
	keys = slices.Compact(keys) // SCAN may return a key twice
	if len(keys) == 0 {
		return nil, nil
	}
	cmds := make(valkey.Commands, 0, 2*len(keys))
	for _, k := range keys {
		cmds = append(cmds, b.client.B().Hmget().Key(k).Field("h", "v").Build(), b.client.B().Pttl().Key(k).Build())
	}
	now := time.Now()
	res := b.client.DoMulti(ctx, cmds...)
	var out []cluster.Lease
	for i, k := range keys {
		hv, err := res[2*i].ToArray()
		if err != nil {
			return nil, err
		}
		ttl, err := res[2*i+1].AsInt64()
		if err != nil {
			return nil, err
		}
		holder, herr := hv[0].ToString()
		value, _ := hv[1].ToString()
		if herr != nil || ttl <= 0 { // gone or expired meanwhile
			continue
		}
		out = append(out, cluster.Lease{
			Name: strings.TrimPrefix(k, keyPrefix), Holder: holder, Value: value,
			Expires: now.Add(time.Duration(ttl) * time.Millisecond),
		})
	}
	return out, nil
}

// globEscape quotes SCAN pattern characters.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[]\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Close ends the subscription and the connections.
func (b *Backend) Close() error {
	b.cancel()
	<-b.done
	b.fanout.Close()
	b.client.Close()
	return nil
}
