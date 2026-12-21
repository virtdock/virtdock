package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"

	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/cluster/pgcluster"
	"github.com/virtdock/virtdock/internal/cluster/valkeycluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/store"
)

// openCluster connects to the other virtdock instances as the config
// says (see config.ClusterConfig). A single virtdock gets a cluster of its
// own, in memory: the same code runs either way.
func openCluster(ctx context.Context, cfg *config.Config, dbDriver, dbURL string) (cluster.Backend, error) {
	driver := cfg.Cluster.Driver
	urlDriver := clusterDriverOf(cfg.Cluster.URL)
	switch {
	case driver == "" && urlDriver != "":
		driver = urlDriver // cluster.url alone says which
	case driver == "" && dbDriver == "postgres":
		driver = "postgres"
	case driver == "":
		driver = "local"
	}
	if cfg.Cluster.URL != "" && urlDriver != driver {
		return nil, fmt.Errorf("cluster.url %s is not a %s URL (cluster.driver %s)", store.Redact(cfg.Cluster.URL), driver, driver)
	}
	if driver != "local" && dbDriver == "sqlite" {
		// Each instance would have a database of its own: they'd share
		// the nodes but not the users, tasks or settings.
		return nil, errors.New("cluster.driver " + driver + " needs a shared database: set database.driver postgres (sqlite is for one virtdock)")
	}
	switch driver {
	case "local":
		return cluster.NewMemory(), nil
	case "postgres":
		url := cfg.Cluster.URL
		if url == "" {
			url = dbURL
		}
		b, err := pgcluster.Open(ctx, url)
		if err != nil {
			return nil, fmt.Errorf("cluster: %w", err)
		}
		return b, nil
	case "valkey":
		b, err := valkeycluster.Open(ctx, cfg.Cluster.URL)
		if err != nil {
			return nil, fmt.Errorf("cluster: %w", err)
		}
		slog.Info("cluster", "driver", "valkey", "url", store.Redact(cfg.Cluster.URL))
		return b, nil
	}
	return nil, fmt.Errorf("unknown cluster.driver %q", driver)
}

// clusterDriverOf tells the driver from a cluster URL's scheme: valkey
// (or redis) or postgres; empty for an empty or unknown URL.
func clusterDriverOf(url string) string {
	scheme, _, ok := strings.Cut(url, "://")
	if !ok {
		return ""
	}
	switch strings.ToLower(scheme) {
	case "valkey", "valkeys", "redis", "rediss", "unix":
		return "valkey"
	case "postgres", "postgresql":
		return "postgres"
	}
	return ""
}

// advertiseURL is where the other instances reach this one: the
// configured URL, or this host's name with the listen port.
func advertiseURL(cfg *config.Config, tls bool) string {
	if cfg.Cluster.AdvertiseURL != "" {
		return cfg.Cluster.AdvertiseURL
	}
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return ""
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
