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
	"syscall"
	"time"

	"github.com/virtdock/virtdock/internal/api"
	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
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
	cfgPath := flag.String("config", envOr("VIRTDOCK_CONFIG", "virtdock.yaml"), "config file")
	listen := flag.String("listen", os.Getenv("VIRTDOCK_LISTEN"), "listen address (overrides config)")
	dataDir := flag.String("data-dir", os.Getenv("VIRTDOCK_DATA_DIR"), "state directory (overrides config)")
	webDir := flag.String("web-dir", "", "serve the UI from this directory instead of the embedded copy")
	writableConfig := flag.Bool("writable-config", os.Getenv("VIRTDOCK_WRITABLE_CONFIG") != "",
		"store nodes added in the UI in the config file instead of <dataDir>/nodes.json (development)")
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
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}

	as, err := auth.New(cfg)
	if err != nil {
		return err
	}
	if as.LocalMode() == "none" && !isLoopback(cfg.Listen) && !cfg.Auth.Local.AllowInsecure {
		return fmt.Errorf("auth.local.mode is %q (no login) but listen address %s is not loopback; "+
			"configure PAM or OAuth providers, or set auth.local.allowInsecure: true if a proxy handles auth", as.LocalMode(), cfg.Listen)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	bus := events.New(500)
	mgr := node.NewManager(cfg, bus)
	if *writableConfig {
		mgr.UseConfigFile(*cfgPath)
		slog.Info("nodes are stored in the config file", "config", *cfgPath)
	}
	notes := notifications.New(filepath.Join(cfg.DataDir, "notifications.json"), bus, time.Now)
	mgr.SetNotifications(notes)
	if err := mgr.Start(ctx); err != nil {
		return err
	}
	bus.Log("info", "", "virtdock", "virtdock "+version+" started")

	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return err
	}
	if tlsCfg == nil && !isLoopback(cfg.Listen) && !cfg.TrustProxy && as.LocalMode() != "none" {
		slog.Warn("serving plain HTTP on a non-loopback address: sign-ins and session cookies travel unencrypted. " +
			"Set tls (certFile/keyFile or selfSigned), or put a TLS proxy in front and set trustProxy: true")
	}

	ui := web.FS()
	if *webDir != "" {
		ui = os.DirFS(*webDir)
	}
	apiOpts := []api.Option{api.WithNotifications(notes)}
	// virtdock's own SSH key: offered to every node, and installed on new
	// ones by their setup command (Nodes → Add node).
	if pub, err := transport.EnsureOwnKey(cfg.DataDir); err != nil {
		slog.Warn("no SSH key of virtdock's own; setup commands for new nodes are off", "err", err)
	} else {
		apiOpts = append(apiOpts, api.WithSSHKey(pub))
	}
	var rt *plugin.Runtime
	if !cfg.Plugins.Disabled {
		rt = plugin.NewRuntime(cfg, mgr, version)
		as.SetBearerUsers(api.PluginUser(rt))
		apiOpts = append(apiOpts, api.WithPlugins(rt))
		mgr.SetMaintenanceCheck(rt.MaintenanceBusy)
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
	slog.Info("virtdock listening", "url", scheme+ln.Addr().String(), "auth", as.LocalMode(), "nodes", len(mgr.List()), "dataDir", cfg.DataDir)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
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
