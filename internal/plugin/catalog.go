package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/virtdock/virtdock/internal/config"
)

const (
	catalogMaxAge   = time.Hour
	catalogRetry    = 10 * time.Minute
	catalogMaxBytes = 256 << 10
	catalogMax      = 200
)

// catalogFile is the format of the official plugin list:
//
//	{"plugins": [{"source": "github.com/virtdock/alerts", "name": "Alerts", "description": "…"}]}
type catalogFile struct {
	Plugins []config.PluginCatalogEntry `json:"plugins"`
}

// official returns the official plugins: the list at CatalogURL, read at
// most once an hour, or the built-in list when it can't be read.
func (r *Runtime) official(ctx context.Context) []config.PluginCatalogEntry {
	url := strings.TrimSpace(r.cfg.Plugins.CatalogURL)
	if url == "" {
		url = DefaultCatalogURL
	}
	if strings.EqualFold(url, "none") {
		return officialCatalog
	}
	r.mu.Lock()
	rc := r.remote
	r.mu.Unlock()
	age := time.Since(rc.checked)
	if rc.entries != nil && age < catalogMaxAge || rc.err != "" && age < catalogRetry {
		return pick(rc.entries)
	}

	entries, err := r.fetchCatalog(ctx, url)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.remote.checked = time.Now()
	if err != nil {
		slog.Warn("plugin catalog: using the last known list", "url", url, "err", err)
		r.remote.err = err.Error()
		return pick(r.remote.entries)
	}
	r.remote.entries, r.remote.err = entries, ""
	return entries
}

// pick is the remote list when there is one, else the built-in list.
func pick(remote []config.PluginCatalogEntry) []config.PluginCatalogEntry {
	if remote != nil {
		return remote
	}
	return officialCatalog
}

func (r *Runtime) fetchCatalog(ctx context.Context, url string) ([]config.PluginCatalogEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "virtdock")
	req.Header.Set("Accept", "application/json")
	resp, err := r.gh.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answered %s", resp.Status)
	}
	var f catalogFile
	if err := json.NewDecoder(io.LimitReader(resp.Body, catalogMaxBytes)).Decode(&f); err != nil {
		return nil, fmt.Errorf("not a plugin list: %w", err)
	}
	out := []config.PluginCatalogEntry{}
	for _, e := range f.Plugins {
		src, err := NormalizeSource(e.Source)
		e.Name, e.Description = strings.TrimSpace(e.Name), strings.TrimSpace(e.Description)
		if err != nil || e.Name == "" || len(e.Name) > 80 || len(e.Description) > 400 {
			continue
		}
		e.Source = src
		out = append(out, e)
		if len(out) == catalogMax {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the list has no valid plugins")
	}
	return out, nil
}
