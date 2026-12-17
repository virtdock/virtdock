package cloudinit

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// cloud-init reads its YAML with PyYAML, which follows YAML 1.1: yes, no,
// on and off are booleans and 0644 is an octal number. yaml.v3 parses
// YAML 1.2, so the decoding here walks yaml.v3's node tree and resolves
// plain scalars the 1.1 way. Along the way it records where every value
// sits, so a schema error can name its line.

// position is where a value, or the key it's under, starts.
type position struct {
	line, col       int // of the value
	keyLine, keyCol int // of its key, for values in a mapping
}

type decoded struct {
	value any
	at    map[string]position // by JSON pointer: "", "/users/0/name"
	notes []Issue             // duplicate keys and other oddities
}

var (
	yaml11Null  = regexp.MustCompile(`^(~|null|Null|NULL|)$`)
	yaml11True  = regexp.MustCompile(`^(yes|Yes|YES|true|True|TRUE|on|On|ON)$`)
	yaml11False = regexp.MustCompile(`^(no|No|NO|false|False|FALSE|off|Off|OFF)$`)
	yaml11Dec   = regexp.MustCompile(`^[-+]?(0|[1-9][0-9_]*)$`)
	yaml11Oct   = regexp.MustCompile(`^[-+]?0[0-7_]+$`)
	yaml11Hex   = regexp.MustCompile(`^[-+]?0x[0-9a-fA-F_]+$`)
	yaml11Bin   = regexp.MustCompile(`^[-+]?0b[01_]+$`)
	yaml11Float = regexp.MustCompile(`^[-+]?([0-9][0-9_]*)?\.[0-9_]*([eE][-+][0-9]+)?$`)
	yaml11Inf   = regexp.MustCompile(`^[-+]?\.(inf|Inf|INF)$`)
	yaml11NaN   = regexp.MustCompile(`^\.(nan|NaN|NAN)$`)
)

// decodeYAML11 parses one YAML document.
func decodeYAML11(text string) (decoded, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return decoded{}, err
	}
	d := decoded{at: map[string]position{}}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return d, nil // empty document
	}
	v, err := d.node(doc.Content[0], "", position{}, 0)
	d.value = v
	return d, err
}

func (d *decoded) node(n *yaml.Node, ptr string, key position, depth int) (any, error) {
	if depth > 200 {
		return nil, fmt.Errorf("line %d: nested too deeply", n.Line)
	}
	pos := key
	pos.line, pos.col = n.Line, n.Column
	if _, ok := d.at[ptr]; !ok {
		d.at[ptr] = pos
	}
	switch n.Kind {
	case yaml.AliasNode:
		return d.node(n.Alias, ptr, key, depth+1)
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return d.node(n.Content[0], ptr, key, depth+1)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for i, c := range n.Content {
			v, err := d.node(c, ptr+"/"+strconv.Itoa(i), position{}, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := map[string]any{}
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind == yaml.ScalarNode && k.Value == "<<" && k.Tag == "!!merge" {
				// Merge keys: keys already present win.
				if err := d.merge(out, v, ptr, depth); err != nil {
					return nil, err
				}
				continue
			}
			kv, err := d.node(k, ptr+"/~key", position{}, depth+1)
			if err != nil {
				return nil, err
			}
			name := keyString(kv)
			if first, dup := seen[name]; dup {
				d.notes = append(d.notes, Issue{Severity: Warning, Line: k.Line, Column: k.Column, Path: pathOf(ptr, name),
					Message: fmt.Sprintf("%q appears twice (first on line %d); cloud-init uses only this last one", name, first)})
			}
			seen[name] = k.Line
			cp := ptr + "/" + escapePtr(name)
			delete(d.at, cp)
			val, err := d.node(v, cp, position{keyLine: k.Line, keyCol: k.Column}, depth+1)
			if err != nil {
				return nil, err
			}
			out[name] = val
		}
		delete(d.at, ptr+"/~key")
		return out, nil
	}
	return scalar11(n)
}

func (d *decoded) merge(out map[string]any, v *yaml.Node, ptr string, depth int) error {
	var srcs []*yaml.Node
	if v.Kind == yaml.SequenceNode {
		srcs = v.Content
	} else {
		srcs = []*yaml.Node{v}
	}
	for _, s := range srcs {
		mv, err := d.node(s, ptr+"/~merge", position{}, depth+1)
		if err != nil {
			return err
		}
		m, ok := mv.(map[string]any)
		if !ok {
			return fmt.Errorf("line %d: << must merge a mapping", s.Line)
		}
		for k, x := range m {
			if _, ok := out[k]; !ok {
				out[k] = x
			}
		}
	}
	for p := range d.at {
		if strings.HasPrefix(p, ptr+"/~merge") {
			delete(d.at, p)
		}
	}
	return nil
}

// scalar11 resolves a scalar the way PyYAML does.
func scalar11(n *yaml.Node) (any, error) {
	s := n.Value
	tag := n.ShortTag()
	explicit := n.Style&yaml.TaggedStyle != 0
	if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return s, nil
	}
	if explicit {
		switch tag {
		case "!!str", "!!binary", "!!timestamp":
			return s, nil
		}
	}
	switch {
	case yaml11Null.MatchString(s):
		return nil, nil
	case yaml11True.MatchString(s):
		return true, nil
	case yaml11False.MatchString(s):
		return false, nil
	}
	clean := strings.ReplaceAll(s, "_", "")
	sign := int64(1)
	body := clean
	if strings.HasPrefix(body, "-") {
		sign, body = -1, body[1:]
	} else {
		body = strings.TrimPrefix(body, "+")
	}
	parseInt := func(digits string, base int) (any, error) {
		v, err := strconv.ParseInt(digits, base, 64)
		if err != nil {
			return s, nil // too big: PyYAML would make a long; a string is close enough here
		}
		return json.Number(strconv.FormatInt(sign*v, 10)), nil
	}
	switch {
	case yaml11Hex.MatchString(s):
		return parseInt(body[2:], 16)
	case yaml11Bin.MatchString(s):
		return parseInt(body[2:], 2)
	case yaml11Oct.MatchString(s):
		return parseInt(body[1:], 8)
	case yaml11Dec.MatchString(s):
		return parseInt(body, 10)
	case yaml11Float.MatchString(s) && s != "." && s != "-." && s != "+.":
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil || math.IsInf(f, 0) {
			return s, nil
		}
		return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
	case yaml11Inf.MatchString(s), yaml11NaN.MatchString(s):
		return s, nil // no JSON form; no cloud-init key wants one
	}
	return s, nil
}

func keyString(v any) string {
	switch k := v.(type) {
	case string:
		return k
	case nil:
		return "null"
	case bool:
		if k {
			return "True"
		}
		return "False"
	}
	return fmt.Sprint(v)
}

func escapePtr(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func unescapePtr(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

// pathOf is the dotted path shown to people: users.0.name.
func pathOf(ptr string, more ...string) string {
	var parts []string
	for p := range strings.SplitSeq(strings.TrimPrefix(ptr, "/"), "/") {
		if p != "" {
			parts = append(parts, unescapePtr(p))
		}
	}
	parts = append(parts, more...)
	return strings.Join(parts, ".")
}
