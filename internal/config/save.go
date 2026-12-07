package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// nodeID is the id a node entry gets after normalize().
func nodeID(n NodeConfig) string {
	if n.ID != "" {
		return n.ID
	}
	if n.Name == "" {
		n.Name = n.URI
	}
	return Slug(n.Name)
}

// SaveNodes rewrites the nodes: list in the config file at path so that it
// holds exactly the given nodes, in order. Everything else in the file is
// kept as written, including comments. Entries that are already in the file
// are kept verbatim (so ${ENV} references are not replaced by their
// values); new nodes are appended. A missing or empty file is created.
//
// Used when the config file is writable (virtdock --writable-config, as
// `make dev` does), instead of storing UI-added nodes in <dataDir>.
func SaveNodes(path string, nodes []NodeConfig) error {
	raw, err := os.ReadFile(path) // #nosec G304 -- the config file named on the command line
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level must be a mapping", path)
	}

	var seq *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "nodes" {
			seq = root.Content[i+1]
		}
	}
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "nodes"}, seq)
	}
	if seq.Kind != yaml.SequenceNode { // e.g. "nodes:" with no value
		*seq = yaml.Node{Kind: yaml.SequenceNode, HeadComment: seq.HeadComment, LineComment: seq.LineComment}
	}

	existing := map[string]*yaml.Node{}
	for _, item := range seq.Content {
		var nc NodeConfig
		if item.Decode(&nc) == nil {
			existing[nodeID(nc)] = item
		}
	}
	items := make([]*yaml.Node, 0, len(nodes))
	for _, nc := range nodes {
		if item, ok := existing[nodeID(nc)]; ok {
			items = append(items, item)
			continue
		}
		var item yaml.Node
		if err := item.Encode(nc); err != nil {
			return err
		}
		items = append(items, &item)
	}
	seq.Content = items
	seq.Style = 0 // block style, also when the file had "nodes: []"

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}

	mode := fs.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	if err := os.WriteFile(tmp, buf.Bytes(), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
