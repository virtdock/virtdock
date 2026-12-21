package cluster_test

import (
	"testing"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/cluster/clustertest"
)

func TestMemory(t *testing.T) {
	hub := cluster.NewHub()
	clustertest.Conformance(t, func(t *testing.T) cluster.Backend {
		b := hub.Backend()
		t.Cleanup(func() { _ = b.Close() })
		return b
	})
}
