package main

import (
	"context"
	"strings"
	"testing"

	"github.com/virtdock/virtdock/internal/config"
)

func TestOpenClusterChoosesTheDriver(t *testing.T) {
	for _, c := range []struct {
		name, driver, url, dbDriver string
		want, wantErr               string
	}{
		{name: "one virtdock on sqlite", dbDriver: "sqlite", want: "memory"},
		{name: "explicit local on postgres", driver: "local", dbDriver: "postgres", want: "memory"},
		{name: "sqlite can't share", driver: "postgres", dbDriver: "sqlite", wantErr: "needs a shared database"},
		{name: "a valkey URL without a driver is valkey", url: "valkey://127.0.0.1:1/0", dbDriver: "sqlite", wantErr: "needs a shared database"},
		{name: "postgres driver with a valkey URL", driver: "postgres", url: "valkey://v:6379/0", dbDriver: "postgres", wantErr: "is not a postgres URL"},
		{name: "valkey driver with a postgres URL", driver: "valkey", url: "postgres://x/y", dbDriver: "postgres", wantErr: "is not a valkey URL"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := &config.Config{Cluster: config.ClusterConfig{Driver: c.driver, URL: c.url}}
			b, err := openCluster(context.Background(), cfg, c.dbDriver, "")
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = b.Close() }()
			if b.Name() != c.want {
				t.Errorf("backend %s, want %s", b.Name(), c.want)
			}
		})
	}
}
