// Command virtdock is a web UI for managing libvirt hosts.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/virtdock/virtdock/internal/api"
	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/notifications"
	"github.com/virtdock/virtdock/internal/plugin"
	"github.com/virtdock/virtdock/internal/transport"
	"github.com/virtdock/virtdock/web"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		return runMigrate(os.Args[2:])
	}
	cfgPath := flag.String("config", envOr("VIRTDOCK_CONFIG", "virtdock.yaml"), "config file")
	dbURL := flag.String("database-url", os.Getenv("VIRTDOCK_DATABASE_URL"), "database URL or sqlite path (overrides config)")
	dbDriver := flag.String("database-driver", os.Getenv("VIRTDOCK_DATABASE_DRIVER"), "database driver: sqlite or postgres (overrides config)")
	listen := flag.String("listen", os.Getenv("VIRTDOCK_LISTEN"), "listen address (overrides config)")
	dataDir := flag.String("data-dir", os.Getenv("VIRTDOCK_DATA_DIR"), "state directory (overrides config)")
	webDir := flag.String("web-dir", "", "serve the UI from this directory instead of the embedded copy")
	writableConfig := flag.Bool("writable-config", os.Getenv("VIRTDOCK_WRITABLE_CONFIG") != "",
		"store nodes added in the UI in the config file instead of <dataDir>/nodes.json (development)")
	pluginDev := flag.String("plugin-dev", os.Getenv("VIRTDOCK_PLUGIN_DEV"),
		"comma-separated plugin checkouts to run, added to plugins.dev (development)")
	clusterDriver := flag.String("cluster-driver", os.Getenv("VIRTDOCK_CLUSTER_DRIVER"), "cluster driver: local, postgres or valkey (overrides config)")
	clusterURL := flag.String("cluster-url", os.Getenv("VIRTDOCK_CLUSTER_URL"), "valkey URL for cluster-driver valkey (overrides config)")
	advertise := flag.String("advertise-url", os.Getenv("VIRTDOCK_ADVERTISE_URL"), "where the other instances reach this one (overrides config)")
	drainTimeout := flag.Duration("drain-timeout", envDuration("VIRTDOCK_DRAIN_TIMEOUT"), "how long running tasks get to finish on stop (overrides config)")
	debug := flag.Bool("debug", os.Getenv("VIRTDOCK_DEBUG") != "", "debug logging")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *dataDir != "" {
		cfg.DataDir = config.ExpandHome(*dataDir)
	}
	if *dbURL != "" {
		cfg.Database.URL = *dbURL
	}
	for _, d := range strings.Split(*pluginDev, ",") {
		if d = strings.TrimSpace(d); d != "" {
			abs, err := filepath.Abs(config.ExpandHome(d))
			if err != nil {
				return err
			}
			cfg.Plugins.Dev = append(cfg.Plugins.Dev, abs)
		}
	}
	if *dbDriver != "" {
		cfg.Database.Driver = *dbDriver
	}
	if *clusterDriver != "" {
		cfg.Cluster.Driver = *clusterDriver
	}
	if *clusterURL != "" {
		cfg.Cluster.URL = *clusterURL
	}
	if *advertise != "" {
		cfg.Cluster.AdvertiseURL = *advertise
	}
	if *drainTimeout > 0 {
		cfg.DrainTimeout.Duration = *drainTimeout
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}

	// Two contexts: sigCtx ends at the first stop signal; runCtx, which
	// the nodes, the cluster and the background work run on, ends only
	// after the shutdown below has drained them.
	sigc := make(chan os.Signal, 2)
	signal.Notify(sigc, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigc)
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	ctx := runCtx

	st, err := openDatabase(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	importLegacy(ctx, st, cfg.DataDir)

	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return err
	}

	// The cluster: the other instances, or none (see docs/cluster.md).
	resolvedDriver, resolvedURL := databaseURL(cfg)
	if *writableConfig && cfg.Cluster.Driver == "" {
		// Nodes live in this instance's config file: it runs alone, even
		// on postgres (make dev).
		cfg.Cluster.Driver = "local"
	}
	backend, err := openCluster(ctx, cfg, resolvedDriver, resolvedURL)
	if err != nil {
		return err
	}
	if *writableConfig && backend.Shared() {
		return errors.New("--writable-config keeps nodes in this instance's config file; it can't be used with other instances (cluster.driver local)")
	}
	self := cluster.Member{ID: cluster.NewID(), URL: advertiseURL(cfg, tlsCfg != nil), Version: version}
	cl := cluster.New(backend, self, cluster.DefaultTTL)
	defer func() { _ = backend.Close() }() // last: after cl.Stop below
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl.Stop(sctx)
	}()

	as, err := auth.New(cfg, st)
	if err != nil {
		return err
	}
	if as.LocalMode() == "none" && !isLoopback(cfg.Listen) && !cfg.Auth.Local.AllowInsecure {
		return fmt.Errorf("auth.local.mode is %q (no login) but listen address %s is not loopback; "+
			"configure PAM or OAuth providers, or set auth.local.allowInsecure: true if a proxy handles auth", as.LocalMode(), cfg.Listen)
	}
	as.Connect(cl)

	// Everything that shares state with the other instances connects to
	// the cluster before it starts, so no message is missed.
	bus := events.New(500)
	bus.Connect(cl)
	hostKeys := transport.NewHostKeys(st, cfg.DataDir)
	hostKeys.Connect(cl)
	if err := hostKeys.Sync(ctx); err != nil {
		slog.Warn("merging known_hosts with the database failed", "err", err)
	}
	mgr := node.NewManager(cfg, bus, st)
	mgr.SetCluster(cl)
	mgr.SetHostKeys(hostKeys)
	if *writableConfig {
		mgr.UseConfigFile(*cfgPath)
		slog.Info("nodes are stored in the config file", "config", *cfgPath)
	}
	if h := cfg.Database.History; !h.Disabled {
		rec := history.New(st, h.Minutes.Duration, h.Hours.Duration)
		rec.PruneIf(cl.IsLeader) // one instance prunes
		// Stopped and drained before the database closes (defers run in
		// reverse order).
		rctx, rcancel := context.WithCancel(ctx)
		go rec.Run(rctx)
		defer rec.Wait()
		defer rcancel()
		mgr.SetHistory(rec)
	}
	notes := notifications.New(st, bus, time.Now)
	notes.Connect(cl)
	mgr.SetNotifications(notes)

	var rt *plugin.Runtime
	if !cfg.Plugins.Disabled {
		rt = plugin.NewRuntime(cfg, mgr, st, version)
		as.SetBearerUsers(api.PluginUser(rt))
		mgr.SetMaintenanceCheck(rt.MaintenanceBusy)
	}

	if err := cl.Start(ctx); err != nil {
		return err
	}
	if err := mgr.Start(ctx); err != nil {
		return err
	}
	bus.Log("info", "", "virtdock", "virtdock "+version+" started")

	if tlsCfg == nil && !isLoopback(cfg.Listen) && !cfg.TrustProxy && as.LocalMode() != "none" {
		slog.Warn("serving plain HTTP on a non-loopback address: sign-ins and session cookies travel unencrypted. " +
			"Set tls (certFile/keyFile or selfSigned), or put a TLS proxy in front and set trustProxy: true")
	}

	ui := web.FS()
	if *webDir != "" {
		ui = os.DirFS(*webDir)
	}
	// ready is false from the stop signal on, so a load balancer sends
	// new requests to the other instances while this one drains.
	var stopping atomic.Bool
	ready := func() error {
		if stopping.Load() {
			return errors.New("shutting down")
		}
		return nil
	}
	apiOpts := []api.Option{
		api.WithNotifications(notes), api.WithHostKeys(hostKeys), api.WithDatabase(st),
		api.WithCluster(cl, cfg.Cluster.TLSSkipVerify), api.WithReady(ready),
	}
	// virtdock's own SSH key: offered to every node, and installed on new
	// ones by their setup command (Nodes → Add node).
	if pub, err := transport.SyncOwnKey(ctx, st, cfg.DataDir); err != nil {
		slog.Warn("no SSH key of virtdock's own; setup commands for new nodes are off", "err", err)
	} else {
		apiOpts = append(apiOpts, api.WithSSHKey(pub))
	}
	if rt != nil {
		apiOpts = append(apiOpts, api.WithPlugins(rt))
	}
	handler := api.New(cfg, mgr, bus, as, ui, version, apiOpts...)
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         tlsCfg,
	}
	if rt != nil {
		// Plugins reach the API on their own loopback listener: plain HTTP,
		// whatever cfg.Listen and TLS are, authenticated by their token.
		pln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		psrv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = psrv.Serve(pln) }()
		defer func() { _ = psrv.Close() }()
		if err := rt.Start("http://" + pln.Addr().String()); err != nil {
			return err
		}
		defer rt.Stop()
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	scheme := "http://"
	if tlsCfg != nil {
		ln = tls.NewListener(ln, tlsCfg)
		scheme = "https://"
	}
	slog.Info("virtdock listening", "url", scheme+ln.Addr().String(), "auth", as.LocalMode(), "nodes", len(mgr.List()),
		"dataDir", cfg.DataDir, "database", st.Driver(), "cluster", backend.Name(), "instance", self.ID)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-sigc:
	}
	shutdown(srv, cl, mgr, &stopping, sigc, cfg.DrainTimeout.Duration)
	cancelRun() // the nodes' loops, before the deferred calls close the rest
	return nil
}

// shutdown stops virtdock in order, so nothing is lost and the other
// instances take over at once:
//
//  1. not ready: load balancers stop sending new requests here;
//  2. the cluster hands leadership and the nodes over;
//  3. running tasks get up to drainTimeout to finish (a second signal
//     cancels them); the API keeps answering meanwhile, so their progress
//     stays visible and new tasks are refused with 503;
//  4. the HTTP server stops.
//
// The rest (plugins, the cluster, the database) is stopped by run's
// deferred calls.
func shutdown(srv *http.Server, cl *cluster.Cluster, mgr *node.Manager, stopping *atomic.Bool, sigc <-chan os.Signal, drainTimeout time.Duration) {
	slog.Info("stopping (a second signal stops at once)")
	stopping.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cl.Drain(ctx)
	cancel()

	again := make(chan struct{})
	go func() {
		if _, ok := <-sigc; ok {
			close(again)
		}
	}()
	mgr.Drain(drainTimeout, again)

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		// Open event streams don't end by themselves.
		_ = srv.Close()
	}
}

// envDuration reads a duration such as 15m from the environment; zero
// when unset or invalid.
func envDuration(k string) time.Duration {
	d, err := time.ParseDuration(os.Getenv(k))
	if err != nil {
		return 0
	}
	return d
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
