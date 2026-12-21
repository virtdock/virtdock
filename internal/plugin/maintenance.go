package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

// maintenanceCache keeps the "Updates & maintenance" plugin's answer for a
// short while: the node watchers ask often.
type maintenanceCache struct {
	mu   sync.Mutex
	at   time.Time
	busy map[string]bool
}

// MaintenanceBusy tells whether the "Updates & maintenance" plugin is
// working on a node right now (it may be rebooting it on purpose). False
// when that plugin isn't installed or doesn't answer.
//
// The plugin runs on the leader. There the answer is asked for when it's
// older than 30 s; the leader also sends it to the other instances every
// 30 s (lead), and they use it while it's fresh.
func (r *Runtime) MaintenanceBusy(node string) bool {
	if r == nil {
		return false
	}
	c := &r.maint
	if !r.isLeading() {
		c.mu.Lock()
		defer c.mu.Unlock()
		return time.Since(c.at) < 2*time.Minute && c.busy[node]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) > 30*time.Second {
		c.busy, c.at = r.askMaintenance(), time.Now()
	}
	return c.busy[node]
}

// set stores an answer the leader sent.
func (c *maintenanceCache) set(busy map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy, c.at = busy, time.Now()
}

// askMaintenance reads the maintenance plugin's overview through the same
// proxy the browser uses (the alerts plugin reads the same endpoint).
func (r *Runtime) askMaintenance() map[string]bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/api/plugins/maintenance/overview", nil)
	if err != nil {
		return nil
	}
	rec := httptest.NewRecorder()
	if !r.ServeProxy(rec, req, "maintenance", ProxyUser{ID: "virtdock", Login: "virtdock", Name: "virtdock", Role: "viewer"}) || rec.Code != http.StatusOK {
		return nil
	}
	var out struct {
		Nodes []struct {
			ID   string `json:"id"`
			Busy bool   `json:"busy"`
		} `json:"nodes"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		return nil
	}
	busy := map[string]bool{}
	for _, n := range out.Nodes {
		busy[n.ID] = n.Busy
	}
	return busy
}
