package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// OpenFunc opens a database from a driver-specific URL or path.
type OpenFunc func(ctx context.Context, url string) (Store, error)

var (
	driversMu sync.RWMutex
	drivers   = map[string]OpenFunc{}
)

// Register makes a driver available to Open. Drivers call it from init.
func Register(name string, open OpenFunc) {
	driversMu.Lock()
	defer driversMu.Unlock()
	drivers[name] = open
}

// Drivers lists the registered drivers.
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	var out []string
	for n := range drivers {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Planned drivers: recognised in the config so the error says they're not
// there yet rather than that they don't exist.
var planned = []string{"mariadb", "mysql", "mongodb"}

// Open opens a database with a registered driver. An empty driver is
// guessed from the URL: postgres:// and postgresql:// mean postgres,
// mongodb:// mongodb, mysql:// and mariadb:// mariadb, anything else is a
// sqlite file path.
func Open(ctx context.Context, driver, url string) (Store, error) {
	if driver == "" {
		driver = GuessDriver(url)
	}
	driversMu.RLock()
	open, ok := drivers[driver]
	driversMu.RUnlock()
	if !ok {
		if slices.Contains(planned, driver) {
			return nil, fmt.Errorf("database driver %q is planned but not implemented yet; use one of %s", driver, strings.Join(Drivers(), ", "))
		}
		return nil, fmt.Errorf("unknown database driver %q; use one of %s", driver, strings.Join(Drivers(), ", "))
	}
	return open(ctx, url)
}

// GuessDriver names the driver a URL is for.
func GuessDriver(url string) string {
	scheme, _, ok := strings.Cut(url, "://")
	if !ok {
		return "sqlite"
	}
	switch strings.ToLower(scheme) {
	case "postgres", "postgresql":
		return "postgres"
	case "mysql", "mariadb":
		return "mariadb"
	case "mongodb", "mongodb+srv":
		return "mongodb"
	case "sqlite", "sqlite3", "file":
		return "sqlite"
	}
	return scheme
}

// Redact hides the password in a database URL, for logs.
func Redact(url string) string {
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok {
		return url
	}
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return url
	}
	creds := rest[:at]
	if user, _, ok := strings.Cut(creds, ":"); ok {
		creds = user + ":***"
	}
	return scheme + "://" + creds + rest[at:]
}
