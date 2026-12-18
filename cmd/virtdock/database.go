package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/store"
	_ "github.com/virtdock/virtdock/internal/store/sqlstore" // sqlite, postgres
)

// databaseURL is the configured database: sqlite in the data directory
// unless the config names another.
func databaseURL(cfg *config.Config) (driver, url string) {
	driver, url = cfg.Database.Driver, cfg.Database.URL
	if url == "" && (driver == "" || driver == "sqlite") {
		return "sqlite", filepath.Join(cfg.DataDir, "virtdock.db")
	}
	if driver == "" {
		driver = store.GuessDriver(url)
	}
	if driver == "sqlite" {
		url = config.ExpandHome(url)
	}
	return driver, url
}

func openDatabase(ctx context.Context, cfg *config.Config) (store.Store, error) {
	driver, url := databaseURL(cfg)
	st, err := store.Open(ctx, driver, url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	slog.Info("database", "driver", driver, "url", store.Redact(url))
	return st, nil
}

// importLegacy imports the state files of a virtdock from before the
// database, once. A failure is logged, not fatal: virtdock still runs, the
// files stay, and the next start tries again.
func importLegacy(ctx context.Context, st store.Store, dataDir string) {
	if !store.HasLegacyData(dataDir) {
		return
	}
	rep, err := store.ImportDataDir(ctx, st, dataDir, false, true)
	switch {
	case err != nil:
		slog.Error("importing the state files of an older virtdock failed; fix it and restart, or run `virtdock migrate`",
			"dataDir", dataDir, "err", err)
	case rep.Skipped:
		slog.Warn("the data directory has state files from before the database, but an import was done already; they're ignored "+
			"(`virtdock migrate --force` imports them again)", "dataDir", dataDir)
	default:
		slog.Info("imported the state files of an older virtdock into the database; they're renamed to *.imported",
			"dataDir", dataDir, "imported", rep.String())
	}
}

// runMigrate is `virtdock migrate`: import the state files of a data
// directory into a database, or copy one database to another.
func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), `Usage: virtdock migrate [flags]

Without --from: import the JSON state files of an older virtdock (users.json,
nodes.json, jobs.json, placement.json, notifications.json, session.key and the
SSH key) from the data directory into the database. virtdock also does this by
itself on first start.

With --from: copy everything (state and metric history) from one database to
another, e.g. from sqlite to postgres:

  virtdock migrate --from ~/.local/share/virtdock/virtdock.db \
                   --to postgres://virtdock:secret@db:5432/virtdock

Stop virtdock before copying, so nothing changes meanwhile. The target is the
configured database unless --to is given.

Flags:
`)
		fs.PrintDefaults()
	}
	cfgPath := fs.String("config", envOr("VIRTDOCK_CONFIG", "virtdock.yaml"), "config file")
	dataDir := fs.String("data-dir", os.Getenv("VIRTDOCK_DATA_DIR"), "data directory (overrides config)")
	from := fs.String("from", "", "copy from this database (URL or sqlite path)")
	fromDriver := fs.String("from-driver", "", "driver of --from (default: from the URL)")
	to := fs.String("to", os.Getenv("VIRTDOCK_DATABASE_URL"), "target database (default: the configured one)")
	toDriver := fs.String("to-driver", os.Getenv("VIRTDOCK_DATABASE_DRIVER"), "driver of --to (default: from the URL)")
	overwrite := fs.Bool("overwrite", false, "copy into a target database that already has data")
	force := fs.Bool("force", false, "import the data directory again even though it was imported before")
	keep := fs.Bool("keep-files", false, "don't rename imported files to *.imported")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *dataDir != "" {
		cfg.DataDir = config.ExpandHome(*dataDir)
	}
	if *to != "" {
		cfg.Database.URL, cfg.Database.Driver = *to, *toDriver
	}
	ctx := context.Background()
	dstDriver, dstURL := databaseURL(cfg)
	dst, err := store.Open(ctx, dstDriver, dstURL)
	if err != nil {
		return fmt.Errorf("target database: %w", err)
	}
	defer func() { _ = dst.Close() }()
	fmt.Printf("target: %s %s\n", dstDriver, store.Redact(dstURL))

	if *from == "" {
		if _, err := os.Stat(cfg.DataDir); err != nil {
			return fmt.Errorf("data directory: %w", err)
		}
		rep, err := store.ImportDataDir(ctx, dst, cfg.DataDir, *force, !*keep)
		if err != nil {
			return err
		}
		if rep.Skipped {
			fmt.Printf("nothing imported from %s (no state files, or imported before: use --force)\n", cfg.DataDir)
			return nil
		}
		fmt.Printf("imported from %s: %s\n", cfg.DataDir, rep)
		return nil
	}

	srcURL := *from
	srcDriver := *fromDriver
	if srcDriver == "" {
		srcDriver = store.GuessDriver(srcURL)
	}
	if srcDriver == "sqlite" {
		srcURL = config.ExpandHome(srcURL)
		if _, err := os.Stat(srcURL); err != nil {
			return fmt.Errorf("source database: %w", err) // don't create an empty one
		}
	}
	if srcDriver == dstDriver && srcURL == dstURL {
		return errors.New("--from and the target are the same database")
	}
	src, err := store.Open(ctx, srcDriver, srcURL)
	if err != nil {
		return fmt.Errorf("source database: %w", err)
	}
	defer func() { _ = src.Close() }()
	fmt.Printf("source: %s %s\n", srcDriver, store.Redact(srcURL))
	rep, err := store.Copy(ctx, src, dst, *overwrite)
	if err != nil {
		return err
	}
	for c, n := range rep.Docs {
		fmt.Printf("  %-16s %d\n", c, n)
	}
	fmt.Printf("  %-16s %d\n", "metric samples", rep.Samples)
	fmt.Println("done; point virtdock at the target database (database.url) and start it")
	return nil
}
