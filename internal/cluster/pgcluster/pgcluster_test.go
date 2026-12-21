package pgcluster_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/cluster/clustertest"
	"github.com/virtdock/virtdock/internal/cluster/pgcluster"
)

// TestPostgres runs against a real server when VIRTDOCK_TEST_POSTGRES is
// a connection URL (e.g. postgres://postgres:pw@localhost:5432/postgres).
func TestPostgres(t *testing.T) {
	url := os.Getenv("VIRTDOCK_TEST_POSTGRES")
	if url == "" {
		t.Skip("set VIRTDOCK_TEST_POSTGRES to a postgres URL to run")
	}
	clustertest.Conformance(t, func(t *testing.T) cluster.Backend {
		b, err := pgcluster.Open(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = b.Close() })
		return b
	})
}

func TestPostgresReconnect(t *testing.T) {
	url := os.Getenv("VIRTDOCK_TEST_POSTGRES")
	if url == "" {
		t.Skip("set VIRTDOCK_TEST_POSTGRES to a postgres URL to run")
	}
	ctx := context.Background()
	b, err := pgcluster.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	clustertest.Reconnect(t, b, func() {
		// Every listening connection, this test's and any other's: they
		// all reconnect.
		if _, err := admin.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query = 'LISTEN virtdock'`); err != nil {
			t.Fatal(err)
		}
	})
}
