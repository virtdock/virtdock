package valkeycluster_test

import (
	"context"
	"os"
	"testing"

	"github.com/valkey-io/valkey-go"
	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/cluster/clustertest"
	"github.com/virtdock/virtdock/internal/cluster/valkeycluster"
)

// TestValkey runs against a real server when VIRTDOCK_TEST_VALKEY is a
// URL (e.g. valkey://localhost:6379/0).
func TestValkey(t *testing.T) {
	url := os.Getenv("VIRTDOCK_TEST_VALKEY")
	if url == "" {
		t.Skip("set VIRTDOCK_TEST_VALKEY to a valkey URL to run")
	}
	clustertest.Conformance(t, func(t *testing.T) cluster.Backend {
		b, err := valkeycluster.Open(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		return b
	})
}

func TestValkeyReconnect(t *testing.T) {
	url := os.Getenv("VIRTDOCK_TEST_VALKEY")
	if url == "" {
		t.Skip("set VIRTDOCK_TEST_VALKEY to a valkey URL to run")
	}
	ctx := context.Background()
	b, err := valkeycluster.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	opt, err := valkey.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	opt.DisableCache = true
	admin, err := valkey.NewClient(opt)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	clustertest.Reconnect(t, b, func() {
		if err := admin.Do(ctx, admin.B().ClientKill().TypePubsub().Build()).Error(); err != nil {
			t.Fatal(err)
		}
	})
}
