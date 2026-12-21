package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// When the runtime starts this test binary as a plugin backend, it serves
// a tiny plugin API instead of running the tests.
func TestMain(m *testing.M) {
	if addr := os.Getenv("VIRTDOCK_PLUGIN_ADDR"); addr != "" {
		secret := os.Getenv("VIRTDOCK_PLUGIN_SECRET")
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(SecretHeader) != secret {
				http.Error(w, "bad secret", http.StatusForbidden)
				return
			}
			raw, _ := base64.RawURLEncoding.DecodeString(r.Header.Get(UserHeader))
			_ = json.NewEncoder(w).Encode(map[string]string{
				"path": r.URL.Path, "user": string(raw), "cookie": r.Header.Get("Cookie"),
				"version": os.Getenv("VIRTDOCK_PLUGIN_VERSION"), "token": os.Getenv("VIRTDOCK_API_TOKEN"),
			})
		})
		_ = http.ListenAndServe(addr, nil) // #nosec G114 -- test helper
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestNormalizeSource(t *testing.T) {
	for in, want := range map[string]string{
		"virtdock/maintenance":                             "github.com/virtdock/maintenance",
		"github.com/virtdock/maintenance":                  "github.com/virtdock/maintenance",
		"https://github.com/virtdock/maintenance.git":      "github.com/virtdock/maintenance",
		"https://github.com/virtdock/maintenance/releases": "github.com/virtdock/maintenance",
	} {
		got, err := NormalizeSource(in)
		if err != nil || got != want {
			t.Errorf("NormalizeSource(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "maintenance", "gitlab.com/a/b", "github.com/a b/c"} {
		if _, err := NormalizeSource(bad); err == nil {
			t.Errorf("NormalizeSource(%q) should fail", bad)
		}
	}
	if !allowedSource("github.com/VirtDock/maintenance", []string{"github.com/virtdock/*"}) {
		t.Error("owner wildcard should match, ignoring case")
	}
	if allowedSource("github.com/evil/maintenance", []string{"github.com/virtdock/*"}) {
		t.Error("another owner must not match")
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0}, {"1.0.1", "1.0.0", 1}, {"1.2.0", "1.10.0", -1},
		{"v2.0.0", "1.9.9", 1}, {"1.0.0-rc.1", "1.0.0", -1}, {"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.1", "1.0.0-rc.2", -1},
	} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

type file struct {
	name string
	body string
	mode int64
	typ  byte
}

func targz(t *testing.T, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: f.typ}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if h.Typeflag == tar.TypeSymlink {
			h.Linkname, h.Size = f.body, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(f.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestExtractRejectsUnsafePackages(t *testing.T) {
	for name, f := range map[string]file{
		"parent":   {name: "../evil", body: "x"},
		"absolute": {name: "/etc/evil", body: "x"},
		"nested":   {name: "ui/../../evil", body: "x"},
		"symlink":  {name: "ui/link", body: "/etc/passwd", typ: tar.TypeSymlink},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "pkg")
			if err := extract(bytes.NewReader(targz(t, f)), dir); err == nil {
				t.Fatal("extract accepted an unsafe entry")
			}
		})
	}
	dir := filepath.Join(t.TempDir(), "pkg")
	if err := extract(bytes.NewReader(targz(t, file{name: "./ui/index.js", body: "export {}"}, file{name: "bin/x", body: "#!", mode: 0o755})), dir); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "bin", "x"))
	if err != nil || st.Mode()&0o100 == 0 {
		t.Fatalf("executable bit lost: %v %v", st, err)
	}
}

// fakeGitHub serves releases of one repository; set publishes a version.
type fakeGitHub struct {
	srv    *httptest.Server
	mu     sync.Mutex
	ver    string
	pkg    []byte
	tamper bool // serve a package that doesn't match checksums.txt
}

func (g *fakeGitHub) set(ver string, pkg []byte) {
	g.mu.Lock()
	g.ver, g.pkg = ver, pkg
	g.mu.Unlock()
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{}
	asset := fmt.Sprintf("demo_%%s_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		ver, pkg, tamper := g.ver, g.pkg, g.tamper
		g.mu.Unlock()
		name := fmt.Sprintf(asset, ver)
		switch r.URL.Path {
		case "/repos/virtdock/demo/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v" + ver, "html_url": "https://example.invalid",
				"assets": []map[string]string{
					{"name": name, "browser_download_url": g.srv.URL + "/dl/" + name},
					{"name": "checksums.txt", "browser_download_url": g.srv.URL + "/dl/checksums.txt"},
				},
			})
		case "/dl/" + name:
			_, _ = w.Write(pkg)
			if tamper {
				_, _ = w.Write([]byte("!"))
			}
		case "/dl/checksums.txt":
			sum := sha256.Sum256(pkg)
			_, _ = fmt.Fprintf(w, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

// demoPackage builds a package whose backend is this test binary.
func demoPackage(t *testing.T, ver string) []byte {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(self) // #nosec G304 -- the test binary
	if err != nil {
		t.Fatal(err)
	}
	man := fmt.Sprintf(`{"id":"demo","name":"Demo","version":"%s","backend":{"command":"bin/demo"},
		"ui":{"module":"ui/index.js","nav":[{"id":"demo","label":"Demo","path":"demo"}],"pages":[{"path":"demo","title":"Demo"}]}}`, ver)
	return targz(t,
		file{name: "plugin.json", body: man},
		file{name: "ui/index.js", body: "export default {mount(){}}"},
		file{name: "bin/demo", body: string(bin), mode: 0o755},
	)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitJob(t *testing.T, mgr *node.Manager, id string) node.Job {
	t.Helper()
	var job node.Job
	waitFor(t, "job "+id, func() bool {
		for _, j := range mgr.Jobs() {
			if j.ID == id && j.Status != "running" {
				job = j
				return true
			}
		}
		return false
	})
	return job
}

func TestInstallProxyUpdateRemove(t *testing.T) {
	gh := newFakeGitHub(t)
	gh.set("1.0.0", demoPackage(t, "1.0.0"))

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Plugins.AllowedSources = []string{"github.com/virtdock/*"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := storetest.New(t)
	mgr := node.NewManager(cfg, events.New(100), db)
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(cfg, mgr, db, "dev")
	rt.gh.api = gh.srv.URL
	if err := rt.Start("http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	defer rt.Stop()
	user := node.JobUser{ID: "u1", Name: "admin"}

	if _, err := rt.Install("github.com/evil/demo", user); err == nil {
		t.Fatal("a source outside allowedSources was accepted")
	}
	job, err := rt.Install("virtdock/demo", user)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, mgr, job.ID); j.Status != "done" {
		t.Fatalf("install failed: %s", j.Error)
	}
	waitFor(t, "the backend", func() bool { return rt.List()[0].State == "running" })

	// Proxied requests reach the backend with the user, without cookies.
	call := func() map[string]string {
		req := httptest.NewRequest(http.MethodGet, "/api/plugins/demo/status", nil)
		req.Header.Set("Cookie", "virtdock_session=secret")
		rec := httptest.NewRecorder()
		if !rt.ServeProxy(rec, req, "demo", ProxyUser{ID: "u1", Login: "admin", Role: "admin"}) {
			t.Fatal("plugin not found")
		}
		var out map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out
	}
	out := call()
	if out["path"] != "/status" || !strings.Contains(out["user"], `"login":"admin"`) || out["cookie"] != "" || out["version"] != "1.0.0" {
		t.Fatalf("proxied request: %+v", out)
	}
	if id, _, ok := rt.PluginForToken(out["token"]); !ok || id != "demo" {
		t.Fatal("the plugin's API token isn't recognised")
	}

	// UI files are served; the backend isn't.
	rec := httptest.NewRecorder()
	rt.ServeAsset(rec, httptest.NewRequest(http.MethodGet, "/x", nil), "demo", "1.0.0", "ui/index.js")
	if rec.Code != http.StatusOK {
		t.Fatalf("ui module: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	rt.ServeAsset(rec, httptest.NewRequest(http.MethodGet, "/x", nil), "demo", "1.0.0", "bin/demo")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("backend served as an asset: %d", rec.Code)
	}

	// A new release shows up as an update and replaces the running one.
	gh.set("1.1.0", demoPackage(t, "1.1.0"))
	rt.CheckUpdates(ctx)
	if s := rt.List()[0]; !s.UpdateAvailable || s.Latest.Version != "1.1.0" {
		t.Fatalf("update not detected: %+v", s)
	}
	jobs, err := rt.Update([]string{"demo"}, user)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, mgr, jobs[0].ID); j.Status != "done" {
		t.Fatalf("update failed: %s", j.Error)
	}
	waitFor(t, "the new backend", func() bool { s := rt.List()[0]; return s.State == "running" && s.Version == "1.1.0" })
	if out := call(); out["version"] != "1.1.0" {
		t.Fatalf("still the old backend: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "plugins", "demo", "1.0.0")); !os.IsNotExist(err) {
		t.Error("the old version wasn't cleaned up")
	}

	// The installed list survives a restart.
	saved, err := store.GetJSON[installed](ctx, db, store.Plugins, "demo")
	if err != nil || saved.Version != "1.1.0" || saved.Manifest == nil || saved.Manifest.Version != "1.1.0" {
		t.Fatalf("state not saved: %+v, %v", saved, err)
	}

	if err := rt.Remove([]string{"demo"}, user); err != nil {
		t.Fatal(err)
	}
	if len(rt.List()) != 0 {
		t.Fatal("plugin still listed")
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "plugins", "demo")); !os.IsNotExist(err) {
		t.Error("plugin files left behind")
	}
}

func TestChecksumMismatchIsRefused(t *testing.T) {
	gh := newFakeGitHub(t)
	gh.set("1.0.0", demoPackage(t, "1.0.0"))
	gh.tamper = true
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := storetest.New(t)
	mgr := node.NewManager(cfg, events.New(100), db)
	if err := mgr.Start(ctx); err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(cfg, mgr, db, "dev")
	rt.gh.api = gh.srv.URL
	if err := rt.Start("http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	defer rt.Stop()
	job, err := rt.Install("virtdock/demo", node.JobUser{})
	if err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, mgr, job.ID)
	if j.Status != "failed" || !strings.Contains(j.Error, "checksum") {
		t.Fatalf("tampered package: status %s, error %q", j.Status, j.Error)
	}
	if len(rt.List()) != 0 {
		t.Fatal("a package that failed verification was installed")
	}
}
