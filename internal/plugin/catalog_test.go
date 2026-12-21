package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
)

func TestOfficialCatalog(t *testing.T) {
	var hits atomic.Int32
	status := atomic.Int32{}
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_, _ = w.Write([]byte(`{"plugins":[
			{"source":"virtdock/alerts","name":"Alerts","description":"Tells you"},
			{"source":"https://github.com/virtdock/backups","name":"Backups"},
			{"source":"not a repo","name":"Bad"},
			{"source":"github.com/virtdock/noname","name":""}
		]}`))
	}))
	defer srv.Close()

	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.Plugins.CatalogURL = srv.URL
	rt := NewRuntime(cfg, nil, nil, "dev")
	ctx := context.Background()

	got := rt.official(ctx)
	if len(got) != 2 || got[0].Source != "github.com/virtdock/alerts" || got[1].Source != "github.com/virtdock/backups" {
		t.Fatalf("remote list: %+v", got)
	}
	rt.official(ctx)
	if hits.Load() != 1 {
		t.Errorf("the list should be cached, fetched %d times", hits.Load())
	}

	// The server fails: the last good list stays.
	status.Store(http.StatusInternalServerError)
	rt.mu.Lock()
	rt.remote.checked = time.Now().Add(-2 * catalogMaxAge)
	rt.mu.Unlock()
	if got := rt.official(ctx); len(got) != 2 {
		t.Fatalf("after a failure: %+v", got)
	}

	// Never read successfully: the built-in list.
	rt2 := NewRuntime(cfg, nil, nil, "dev")
	if got := rt2.official(ctx); len(got) != len(officialCatalog) {
		t.Fatalf("fallback: %+v", got)
	}

	// "none" doesn't fetch at all.
	cfg2 := &config.Config{DataDir: t.TempDir()}
	cfg2.Plugins.CatalogURL = "none"
	before := hits.Load()
	if got := NewRuntime(cfg2, nil, nil, "dev").official(ctx); len(got) != len(officialCatalog) || hits.Load() != before {
		t.Fatalf("none: %+v", got)
	}
}
