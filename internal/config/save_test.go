package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveNodes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	// Missing file: created with just the nodes.
	if err := SaveNodes(path, []NodeConfig{{ID: "a", Name: "a", URI: "mock://a"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || len(cfg.Nodes) != 1 || cfg.Nodes[0].URI != "mock://a" {
		t.Fatalf("after create: %+v %v", cfg.Nodes, err)
	}

	// Existing file: comments, other settings and ${ENV} in entries survive.
	orig := `# my dev config
listen: 127.0.0.1:9999 # keep me
nodes:
  # home lab
  - name: lab
    uri: ssh://${LAB_HOST}
`
	// Remove first: WriteFile keeps an existing file's mode.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	nodes := []NodeConfig{{ID: "lab", Name: "lab", URI: "ssh://expanded"}, {ID: "b", Name: "b", URI: "mock://b"}}
	if err := SaveNodes(path, nodes); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	out := string(b)
	for _, want := range []string{"# my dev config", "# keep me", "# home lab", "ssh://${LAB_HOST}", "uri: mock://b", "listen: 127.0.0.1:9999"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Errorf("mode changed to %v", st.Mode())
	}

	// Removing a node drops its entry only.
	if err := SaveNodes(path, nodes[1:]); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "LAB_HOST") || !strings.Contains(string(b), "mock://b") || !strings.Contains(string(b), "# keep me") {
		t.Errorf("after remove:\n%s", b)
	}

	// Empty file and "nodes: []".
	for _, start := range []string{"", "nodes: []\n"} {
		if err := os.WriteFile(path, []byte(start), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SaveNodes(path, nodes[1:]); err != nil {
			t.Fatal(err)
		}
		if cfg, err := Load(path); err != nil || len(cfg.Nodes) != 1 {
			t.Errorf("from %q: %+v %v", start, cfg.Nodes, err)
		}
	}
}
