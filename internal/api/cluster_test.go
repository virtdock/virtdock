package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/cluster"
	"github.com/virtdock/virtdock/internal/store/sqlstore"
)

// instance is one virtdock instance as the forwarding sees it: a cluster
// member serving a mux on a real HTTP address.
func instance(t *testing.T, hub *cluster.Hub, id string, h http.HandlerFunc) (*Server, *httptest.Server) {
	t.Helper()
	s := &Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/plugins/installed", s.leaderOnly(h))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	b := hub.Backend()
	c := cluster.New(b, cluster.Member{ID: id, URL: srv.URL}, 300*time.Millisecond)
	WithCluster(c, false)(s)
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(context.Background()); _ = b.Close() })
	return s, srv
}

func get(t *testing.T, url string, hdr http.Header) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestLeaderOnlyForwards(t *testing.T) {
	hub := cluster.NewHub()
	answer := func(who string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, who+" "+r.Header.Get(forwardedHeader)+" "+r.Header.Get("Cookie"))
		}
	}
	a, aSrv := instance(t, hub, "a", answer("a"))
	_, bSrv := instance(t, hub, "b", answer("b"))
	deadline := time.Now().Add(5 * time.Second)
	for len(a.cl.Members()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !a.cl.IsLeader() {
		t.Fatal("a started first and should lead")
	}

	cookie := http.Header{"Cookie": {"session=x"}}
	if code, body := get(t, aSrv.URL+"/api/plugins/installed", cookie); code != 200 || body != "a  session=x" {
		t.Errorf("on the leader: %d %q", code, body)
	}
	if code, body := get(t, bSrv.URL+"/api/plugins/installed", cookie); code != 200 || body != "a b session=x" {
		t.Errorf("from b: %d %q, want a's answer with the cookie", code, body)
	}
	// A request already forwarded once is never forwarded again.
	if code, _ := get(t, bSrv.URL+"/api/plugins/installed", http.Header{forwardedHeader: {"c"}}); code != http.StatusServiceUnavailable {
		t.Errorf("forwarded twice: %d, want 503", code)
	}
}

func TestPluginData(t *testing.T) {
	db, err := sqlstore.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "v.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &Server{db: db}
	mux := http.NewServeMux()
	s.pluginDataRoutes(mux)
	alerts := &auth.User{Login: "alerts", Provider: "plugin", Role: auth.RoleAdmin}
	maint := &auth.User{Login: "maintenance", Provider: "plugin", Role: auth.RoleAdmin}
	admin := &auth.User{Login: "roger", Role: auth.RoleAdmin}

	for key, v := range map[string]string{"config": `{"a":1}`, "runs/1": `[1]`, "runs/2": `"two"`} {
		if w := call(mux, "PUT", "/api/plugin-data/"+key, v, alerts); w.Code != http.StatusNoContent {
			t.Fatalf("put %s: %d %s", key, w.Code, w.Body)
		}
	}
	if w := call(mux, "GET", "/api/plugin-data/config", "", alerts); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"a":1}` {
		t.Errorf("get: %d %s", w.Code, w.Body)
	}
	w := call(mux, "GET", "/api/plugin-data?prefix=runs/", "", alerts)
	var list []pluginEntry
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 2 || list[0].Key != "runs/1" || string(list[1].Value) != `"two"` {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	// Each plugin sees only its own keys.
	if w := call(mux, "GET", "/api/plugin-data/config", "", maint); w.Code != http.StatusNotFound {
		t.Errorf("another plugin read alerts' key: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "DELETE", "/api/plugin-data/runs/1", "", alerts); w.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "GET", "/api/plugin-data/runs/1", "", alerts); w.Code != http.StatusNotFound {
		t.Errorf("after delete: %d", w.Code)
	}

	for name, c := range map[string]struct {
		method, path, body string
		user               *auth.User
		want               int
	}{
		"users have no data store": {"GET", "/api/plugin-data/config", "", admin, http.StatusForbidden},
		"not JSON":                 {"PUT", "/api/plugin-data/x", "nope", alerts, http.StatusBadRequest},
		"space":                    {"PUT", "/api/plugin-data/a%20b", "1", alerts, http.StatusBadRequest},
		"long":                     {"PUT", "/api/plugin-data/" + strings.Repeat("k", 201), "1", alerts, http.StatusBadRequest},
		// (ServeMux redirects paths with ".." or "//" before they get here.)
		"too large": {"PUT", "/api/plugin-data/big", `"` + strings.Repeat("x", maxPluginValue) + `"`, alerts, http.StatusRequestEntityTooLarge},
	} {
		if w := call(mux, c.method, c.path, c.body, c.user); w.Code != c.want {
			t.Errorf("%s: %d, want %d (%s)", name, w.Code, c.want, w.Body)
		}
	}
}
