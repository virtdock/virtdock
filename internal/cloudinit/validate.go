package cloudinit

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"gopkg.in/yaml.v3"
)

// The schemas are cloud-init's own (cloudinit/config/schemas, release
// 26.2.1, Apache-2.0), so the checks here are the ones `cloud-init schema`
// makes in the VM. To update: download the three files from the new
// release's tag into schemas/ and run the tests.
//
//go:embed schemas/*.json
var schemaFS embed.FS

// SchemaVersion is the cloud-init release the schemas come from.
const SchemaVersion = "26.2.1"

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
	Info    Severity = "info"
)

// Issue is one finding, at a line and column (1-based; 0 when it isn't
// about one place).
type Issue struct {
	Severity Severity `json:"severity"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	// Path is where in the document: "users.0.name".
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// Kind is what user-data turned out to be. cloud-init decides by the first
// line.
type Kind string

const (
	KindEmpty       Kind = "empty"
	KindCloudConfig Kind = "cloud-config"
	KindScript      Kind = "script"
	KindTalos       Kind = "talos"
	KindOther       Kind = "other" // MIME multipart, #include, boothook, jinja: not checked
	KindNetworkV1   Kind = "network-v1"
	KindNetworkV2   Kind = "network-v2"
	KindUnknown     Kind = "unknown"
)

// Result is the outcome of a check. Valid means no errors; warnings and
// notes don't stop a VM from being created.
type Result struct {
	Kind   Kind    `json:"kind"`
	Valid  bool    `json:"valid"`
	Issues []Issue `json:"issues"`
}

func (r *Result) add(s Severity, line, col int, path, msg string) {
	r.Issues = append(r.Issues, Issue{Severity: s, Line: line, Column: col, Path: path, Message: msg})
}

func (r *Result) finish() Result {
	r.Valid = !slices.ContainsFunc(r.Issues, func(i Issue) bool { return i.Severity == Error })
	sort.SliceStable(r.Issues, func(i, j int) bool {
		a, b := r.Issues[i], r.Issues[j]
		if a.Line != b.Line {
			return a.Line != 0 && (b.Line == 0 || a.Line < b.Line)
		}
		return a.Column < b.Column
	})
	if r.Issues == nil {
		r.Issues = []Issue{}
	}
	return *r
}

// MaxSize is the most user-data or network-config virtdock accepts.
// cloud-init has no hard limit; seed disks are small, and anything bigger is
// almost certainly a mistake (a pasted image, a binary).
const MaxSize = 512 << 10

// ValidateUserData checks user-data the way cloud-init will read it.
func ValidateUserData(text string) Result {
	var r Result
	if len(text) > MaxSize {
		r.Kind = KindUnknown
		r.add(Error, 0, 0, "", fmt.Sprintf("user-data is %d KiB; at most %d KiB is allowed", len(text)>>10, MaxSize>>10))
		return r.finish()
	}
	if strings.TrimSpace(text) == "" {
		r.Kind = KindEmpty
		r.add(Info, 0, 0, "", "Empty: cloud-init only sets the hostname and does what the image does by default.")
		return r.finish()
	}
	first, _, _ := strings.Cut(strings.TrimLeft(text, "\uFEFF"), "\n")
	first = strings.TrimRight(first, "\r \t")
	switch {
	case first == "#cloud-config" || strings.HasPrefix(first, "#cloud-config "):
		r.Kind = KindCloudConfig
		checkCloudConfig(&r, text)
	case strings.HasPrefix(first, "#!"):
		r.Kind = KindScript
		r.add(Info, 1, 1, "", "A script: cloud-init runs it once, as root, at the end of the first boot. Scripts aren't checked.")
	case strings.HasPrefix(first, "## template: jinja"):
		r.Kind = KindOther
		r.add(Info, 1, 1, "", "A Jinja template: cloud-init fills in the variables in the VM, so it can't be checked here.")
	case strings.HasPrefix(first, "#include"), strings.HasPrefix(first, "#cloud-boothook"), strings.HasPrefix(first, "#part-handler"),
		strings.HasPrefix(strings.ToLower(first), "content-type:"), strings.HasPrefix(strings.ToLower(first), "mime-version:"):
		r.Kind = KindOther
		r.add(Info, 1, 1, "", "cloud-init reads this kind of user-data ("+first+"), but virtdock can't check it.")
	case strings.HasPrefix(strings.ToLower(first), "#cloud-config"), strings.HasPrefix(first, "# cloud-config"):
		r.Kind = KindCloudConfig
		r.add(Error, 1, 1, "", "The first line must be exactly #cloud-config (no space after #, lower case); otherwise cloud-init ignores the whole file.")
		checkCloudConfig(&r, text)
	default:
		checkUnmarked(&r, text)
	}
	return r.finish()
}

// checkUnmarked handles user-data without a header: Talos machine config,
// or cloud-config that's missing its first line.
func checkUnmarked(r *Result, text string) {
	d, err := decodeYAML11(text)
	m, isMap := d.value.(map[string]any)
	if err == nil && isMap {
		if _, ok := m["machine"]; ok {
			if v, _ := m["version"].(string); v != "" {
				r.Kind = KindTalos
				checkTalos(r, d, m)
				return
			}
		}
		known := 0
		for k := range m {
			if cloudConfigKeys()[k] {
				known++
			}
		}
		if known > 0 {
			r.Kind = KindCloudConfig
			r.add(Error, 1, 1, "", "Add #cloud-config as the first line. Without it cloud-init doesn't read this as cloud-config and ignores it.")
			validateCloudConfig(r, d)
			return
		}
	}
	r.Kind = KindUnknown
	r.add(Error, 1, 1, "", "cloud-init doesn't recognise this. Start cloud-config with the line #cloud-config, or a script with #!/bin/sh.")
}

func checkCloudConfig(r *Result, text string) {
	d, err := decodeYAML11(text)
	if err != nil {
		yamlError(r, err)
		return
	}
	validateCloudConfig(r, d)
}

var yamlLineRe = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

func yamlError(r *Result, err error) {
	msg := err.Error()
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msg = te.Errors[0]
	}
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		line, _ := strconv.Atoi(m[1])
		text := m[2]
		hint := ""
		switch {
		case strings.Contains(text, "found character that cannot start any token"):
			hint = " (tabs can't be used for indentation in YAML; use spaces)"
		case strings.Contains(text, "mapping values are not allowed"):
			hint = " (a value containing \": \" needs quotes)"
		case strings.Contains(text, "did not find expected key"), strings.Contains(text, "did not find expected '-'"):
			hint = " (check the indentation of this line and the one before)"
		}
		r.add(Error, line, 0, "", "Not valid YAML: "+text+hint)
		return
	}
	r.add(Error, 0, 0, "", "Not valid YAML: "+strings.TrimPrefix(msg, "yaml: "))
}

func validateCloudConfig(r *Result, d decoded) {
	r.Issues = append(r.Issues, d.notes...)
	if d.value == nil {
		r.add(Info, 0, 0, "", "No settings yet: cloud-init only sets the hostname.")
		return
	}
	if _, ok := d.value.(map[string]any); !ok {
		r.add(Error, 2, 1, "", "cloud-config must be a set of key: value settings, not a list or a single value.")
		return
	}
	sch, err := compiled("schema-cloud-config-v1.json", "")
	if err != nil {
		r.add(Warning, 0, 0, "", "The schema couldn't be loaded, so only the YAML was checked: "+err.Error())
		return
	}
	schemaIssues(r, sch, d, cloudConfigKeys())
	deprecations(r, d)
	loginCheck(r, d)
}

// NetworkKind tells which network-config version text is, and whether it
// declares one at all.
func ValidateNetworkConfig(text string) Result {
	var r Result
	if len(text) > MaxSize {
		r.Kind = KindUnknown
		r.add(Error, 0, 0, "", fmt.Sprintf("network-config is %d KiB; at most %d KiB is allowed", len(text)>>10, MaxSize>>10))
		return r.finish()
	}
	if strings.TrimSpace(text) == "" {
		r.Kind = KindEmpty
		return r.finish()
	}
	d, err := decodeYAML11(text)
	if err != nil {
		r.Kind = KindUnknown
		yamlError(&r, err)
		return r.finish()
	}
	r.Issues = append(r.Issues, d.notes...)
	m, ok := d.value.(map[string]any)
	if !ok {
		r.Kind = KindUnknown
		r.add(Error, 1, 1, "", "network-config must be a mapping with version: 2 (or 1).")
		return r.finish()
	}
	prefix := ""
	if inner, ok := m["network"].(map[string]any); ok && len(m) == 1 {
		m, prefix = inner, "/network"
	}
	ver := fmt.Sprint(m["version"])
	var file, def string
	switch ver {
	case "2":
		r.Kind, file, def = KindNetworkV2, "schema-network-config-v2.json", "network_config_version2"
	case "1":
		r.Kind, file, def = KindNetworkV1, "schema-network-config-v1.json", "network_config_version1"
	default:
		r.Kind = KindUnknown
		p := d.at[prefix]
		r.add(Error, p.line, p.col, "", "Add version: 2 (netplan style; or version: 1). cloud-init needs it to read network-config.")
		return r.finish()
	}
	sch, err := compiled(file, def)
	if err != nil {
		r.add(Warning, 0, 0, "", "The schema couldn't be loaded, so only the YAML was checked: "+err.Error())
		return r.finish()
	}
	sub := decoded{value: m, at: map[string]position{}}
	for p, pos := range d.at {
		if strings.HasPrefix(p, prefix) {
			sub.at[strings.TrimPrefix(p, prefix)] = pos
		}
	}
	schemaIssues(&r, sch, sub, nil)
	if r.Kind == KindNetworkV2 {
		netplanKeys(&r, sub)
	}
	if prefix != "" {
		for i := range r.Issues {
			if r.Issues[i].Path != "" {
				r.Issues[i].Path = "network." + r.Issues[i].Path
			}
		}
	}
	return r.finish()
}

// ---- schemas ----

var (
	schemaMu    sync.Mutex
	schemaCache = map[string]*jsonschema.Schema{}
	topKeys     map[string]bool
	deprecated  map[string]string
	keysOnce    sync.Once
)

func compiled(file, def string) (*jsonschema.Schema, error) {
	schemaMu.Lock()
	defer schemaMu.Unlock()
	loc := "mem:///" + file
	if def != "" {
		loc += "#/$defs/" + def
	}
	if s, ok := schemaCache[loc]; ok {
		return s, nil
	}
	c := jsonschema.NewCompiler()
	// cloud-init checks these formats only when optional Python packages
	// are installed, which cloud images don't have: don't be stricter.
	for _, f := range []string{"uri", "hostname"} {
		c.RegisterFormat(&jsonschema.Format{Name: f, Validate: func(any) error { return nil }})
	}
	b, err := schemaFS.ReadFile("schemas/" + file)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if err := c.AddResource("mem:///"+file, doc); err != nil {
		return nil, err
	}
	s, err := c.Compile(loc)
	if err != nil {
		return nil, err
	}
	schemaCache[loc] = s
	return s, nil
}

// cloudConfigKeys are the top-level keys cloud-config knows.
func cloudConfigKeys() map[string]bool {
	keysOnce.Do(loadKeys)
	return topKeys
}

func loadKeys() {
	topKeys, deprecated = map[string]bool{}, map[string]string{}
	b, err := schemaFS.ReadFile("schemas/schema-cloud-config-v1.json")
	if err != nil {
		return
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]struct {
			Properties map[string]struct {
				Deprecated            bool   `json:"deprecated"`
				DeprecatedVersion     string `json:"deprecated_version"`
				DeprecatedDescription string `json:"deprecated_description"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if json.Unmarshal(b, &s) != nil {
		return
	}
	for k := range s.Properties {
		topKeys[k] = true
	}
	for _, def := range s.Defs {
		for k, p := range def.Properties {
			if p.Deprecated && topKeys[k] {
				msg := fmt.Sprintf("%s is deprecated (since cloud-init %s)", k, p.DeprecatedVersion)
				if p.DeprecatedDescription != "" {
					msg += ": " + strings.NewReplacer("**", "", "``", "", "`", "").Replace(strings.TrimSpace(p.DeprecatedDescription))
				}
				deprecated[k] = msg
			}
		}
	}
}

func deprecations(r *Result, d decoded) {
	keysOnce.Do(loadKeys)
	m, _ := d.value.(map[string]any)
	for k := range m {
		if msg, ok := deprecated[k]; ok {
			p := d.at["/"+escapePtr(k)]
			r.add(Warning, p.keyLine, p.keyCol, k, msg)
		}
	}
}

// ---- schema errors to issues ----

var printer = message.NewPrinter(language.English)

type leaf struct {
	loc []string
	err *jsonschema.ValidationError
}

func schemaIssues(r *Result, sch *jsonschema.Schema, d decoded, known map[string]bool) {
	err := sch.Validate(d.value)
	if err == nil {
		return
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		r.add(Error, 0, 0, "", err.Error())
		return
	}
	seen := map[string]bool{}
	for _, l := range leaves(ve) {
		is := describe(l, d, known)
		k := fmt.Sprint(is.Line, is.Column, is.Message)
		if seen[k] {
			continue
		}
		seen[k] = true
		r.Issues = append(r.Issues, is)
	}
}

// leaves flattens the error tree into the errors to show. For oneOf and
// anyOf it picks the alternative that got furthest into the value: that's
// the one the author meant, and the others' complaints would only confuse.
func leaves(e *jsonschema.ValidationError) []leaf {
	switch e.ErrorKind.(type) {
	case *kind.OneOf, *kind.AnyOf:
		if len(e.Causes) == 0 {
			return []leaf{{e.InstanceLocation, e}}
		}
		if types := typeAlternatives(e); types != "" {
			return []leaf{{e.InstanceLocation, &jsonschema.ValidationError{InstanceLocation: e.InstanceLocation, ErrorKind: &typeChoice{types}}}}
		}
		var best []leaf
		bestScore := -2
		for _, c := range e.Causes {
			ls := leaves(c)
			score := -1
			for _, l := range ls {
				score = max(score, progress(l, len(e.InstanceLocation)))
			}
			if score > bestScore || score == bestScore && len(ls) < len(best) {
				best, bestScore = ls, score
			}
		}
		return best
	}
	if len(e.Causes) == 0 {
		return []leaf{{e.InstanceLocation, e}}
	}
	var out []leaf
	for _, c := range e.Causes {
		out = append(out, leaves(c)...)
	}
	return out
}

// progress is how far into the value an alternative got before failing.
// A wrong type right where the alternative starts means it doesn't fit at
// all; complaints about an object's keys mean its type did fit.
func progress(l leaf, base int) int {
	d := len(l.loc)
	switch l.err.ErrorKind.(type) {
	case *kind.Type, *typeChoice:
		if d == base {
			return -1
		}
	case *kind.AdditionalProperties, *kind.Required, *kind.PropertyNames:
		return d + 1
	}
	return d
}

// typeAlternatives: when every alternative failed only because the value
// had the wrong type, say which types would do, once.
func typeAlternatives(e *jsonschema.ValidationError) string {
	var want []string
	for _, c := range e.Causes {
		ls := leaves(c)
		if len(ls) != 1 || len(ls[0].loc) != len(e.InstanceLocation) {
			return ""
		}
		switch k := ls[0].err.ErrorKind.(type) {
		case *kind.Type:
			for _, w := range k.Want {
				if !slices.Contains(want, w) {
					want = append(want, w)
				}
			}
		case *typeChoice:
			want = append(want, strings.Split(k.types, "|")...)
		default:
			return ""
		}
	}
	return strings.Join(want, "|")
}

// typeChoice is "must be one of these types".
type typeChoice struct{ types string }

func (*typeChoice) KeywordPath() []string { return []string{"oneOf"} }
func (t *typeChoice) LocalizedString(*message.Printer) string {
	return "must be " + orList(strings.Split(t.types, "|"))
}

// orList: "text, a list or a mapping (key: value)".
func orList(types []string) string {
	var out []string
	for _, t := range types {
		if a := article(t); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) == 1 {
		return out[0]
	}
	return strings.Join(out[:len(out)-1], ", ") + " or " + out[len(out)-1]
}

func describe(l leaf, d decoded, known map[string]bool) Issue {
	ptr := ""
	for _, p := range l.loc {
		ptr += "/" + escapePtr(p)
	}
	pos := d.at[ptr]
	path := pathOf(ptr)
	is := Issue{Severity: Error, Line: pos.line, Column: pos.col, Path: path}
	where := ""
	if path != "" {
		where = path + ": "
	}
	switch k := l.err.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		name := k.Properties[0]
		p := d.at[ptr+"/"+escapePtr(name)]
		is.Line, is.Column, is.Path = p.keyLine, p.keyCol, pathOf(ptr, name)
		if is.Line == 0 {
			is.Line, is.Column = pos.line, pos.col
		}
		if ptr == "" && known != nil {
			is.Message = fmt.Sprintf("Unknown key %q: cloud-init would ignore it", name)
		} else {
			is.Message = fmt.Sprintf("%sunknown key %q", where, name)
		}
		var cands []string
		if ptr == "" && known != nil {
			for k := range known {
				cands = append(cands, k)
			}
		} else {
			cands = schemaProps(l.err.SchemaURL)
		}
		if s := closest(name, cands); s != "" {
			is.Message += fmt.Sprintf(". Did you mean %q?", s)
		}
		if len(k.Properties) > 1 {
			is.Message += fmt.Sprintf(" (and %d more unknown keys here)", len(k.Properties)-1)
		}
	case *kind.Type:
		is.Message = fmt.Sprintf("%smust be %s, not %s", where, orList(k.Want), article(k.Got))
		if k.Got == "string" && slices.Contains(k.Want, "boolean") {
			is.Message += " (write true or false without quotes)"
		}
		if (k.Got == "integer" || k.Got == "number") && slices.Contains(k.Want, "string") && strings.Contains(path, "permissions") {
			is.Message += " (put the mode in quotes, e.g. '0644')"
		}
	case *kind.Required:
		is.Message = fmt.Sprintf("%smissing %s", where, quoteList(k.Missing))
	case *kind.Enum:
		var want []string
		for _, w := range k.Want {
			b, _ := json.Marshal(w)
			want = append(want, string(b))
		}
		is.Message = fmt.Sprintf("%smust be one of %s", where, strings.Join(want, ", "))
	case *kind.MinItems:
		is.Message = fmt.Sprintf("%sneeds at least %d item(s)", where, k.Want)
	case *kind.FalseSchema:
		is.Message = where + "not allowed here"
	default:
		is.Message = where + l.err.ErrorKind.LocalizedString(printer)
	}
	return is
}

func article(t string) string {
	switch t {
	case "object":
		return "a mapping (key: value)"
	case "array":
		return "a list"
	case "integer", "number":
		return "a number"
	case "null":
		return "empty"
	case "string":
		return "text"
	case "boolean":
		return "true or false"
	}
	return t
}

func quoteList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = strconv.Quote(x)
	}
	return strings.Join(q, ", ")
}

// closest is the candidate within a small edit distance of name, if any.
func closest(name string, cands []string) string {
	best, bestD := "", 3
	if len(name) <= 4 {
		bestD = 2
	}
	norm := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "-", "_") }
	for _, c := range cands {
		if c == name {
			continue
		}
		if norm(c) == norm(name) {
			return c
		}
		if d := editDistance(name, c); d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// ---- beyond the schema ----

// loginCheck warns when nothing lets anyone log in: the most common reason
// a cloud-init VM seems "broken".
func loginCheck(r *Result, d decoded) {
	m, _ := d.value.(map[string]any)
	has := func(v map[string]any, keys ...string) bool {
		for _, k := range keys {
			if x, ok := v[k]; ok && x != nil && x != "" {
				return true
			}
		}
		return false
	}
	if has(m, "ssh_authorized_keys", "password", "chpasswd", "ssh_import_id") {
		return
	}
	users, _ := m["users"].([]any)
	for _, u := range users {
		if um, ok := u.(map[string]any); ok && has(um, "ssh_authorized_keys", "passwd", "hashed_passwd", "plain_text_passwd", "ssh_import_id") {
			return
		}
	}
	if _, ok := m["runcmd"]; ok {
		return // maybe the script sets something up; don't nag
	}
	r.add(Warning, 0, 0, "", "No SSH key or password is set, so you probably can't log in: cloud images have no default password. Add ssh_authorized_keys or a user with a password.")
}

// schemaProps lists the property names the schema at url (mem:///file#/ptr)
// declares, for "did you mean" on nested keys.
func schemaProps(url string) []string {
	file, ptr, _ := strings.Cut(strings.TrimPrefix(url, "mem:///"), "#")
	b, err := schemaFS.ReadFile("schemas/" + file)
	if err != nil {
		return nil
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	for p := range strings.SplitSeq(strings.Trim(ptr, "/"), "/") {
		if p == "" {
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[unescapePtr(p)]
	}
	m, _ := v.(map[string]any)
	props, _ := m["properties"].(map[string]any)
	out := make([]string, 0, len(props))
	for k := range props {
		out = append(out, k)
	}
	return out
}

// checkTalos checks a Talos machine config's outline. Talos validates the
// details itself when it boots.
func checkTalos(r *Result, d decoded, m map[string]any) {
	r.Issues = append(r.Issues, d.notes...)
	r.add(Info, 0, 0, "", "A Talos machine config (talosctl gen config). Talos reads it from the seed disk with its nocloud image. virtdock checks the outline; Talos checks the rest when it boots.")
	if v, _ := m["version"].(string); v != "v1alpha1" {
		p := d.at["/version"]
		r.add(Warning, p.line, p.col, "version", fmt.Sprintf("version is %q; Talos machine configs use v1alpha1", v))
	}
	machine, ok := m["machine"].(map[string]any)
	if !ok {
		p := d.at["/machine"]
		r.add(Error, p.line, p.col, "machine", "machine must be a mapping")
		return
	}
	switch t, _ := machine["type"].(string); t {
	case "controlplane", "worker", "init":
	case "":
		p := d.at["/machine"]
		r.add(Error, p.keyLine, p.keyCol, "machine.type", "machine.type is missing: controlplane or worker")
	default:
		p := d.at["/machine/type"]
		r.add(Error, p.line, p.col, "machine.type", fmt.Sprintf("machine.type is %q; it must be controlplane or worker", t))
	}
	if _, ok := m["cluster"].(map[string]any); !ok {
		r.add(Error, 0, 0, "cluster", "cluster is missing: use the whole file talosctl gen config wrote (controlplane.yaml or worker.yaml)")
	}
}

// netplanKeys warns about keys netplan doesn't know in an interface:
// cloud-init's schema lets them through, but netplan refuses the whole
// config, and the VM comes up without the network it was meant to have.
func netplanKeys(r *Result, d decoded) {
	m, _ := d.value.(map[string]any)
	for section, def := range map[string]string{"ethernets": "mapping_physical", "bonds": "mapping_bond", "bridges": "mapping_bridge", "vlans": "mapping_vlan"} {
		devs, _ := m[section].(map[string]any)
		known := append(schemaProps("mem:///schema-network-config-v2.json#/$defs/mapping"), schemaProps("mem:///schema-network-config-v2.json#/$defs/"+def+"/allOf/1")...)
		known = append(known, schemaProps("mem:///schema-network-config-v2.json#/$defs/"+def)...)
		if len(known) == 0 {
			continue
		}
		for dev, cfg := range devs {
			cm, _ := cfg.(map[string]any)
			for k := range cm {
				if slices.Contains(known, k) {
					continue
				}
				ptr := "/" + section + "/" + escapePtr(dev) + "/" + escapePtr(k)
				p := d.at[ptr]
				msg := fmt.Sprintf("%s.%s: netplan doesn't know %q and would reject the network config", section, dev, k)
				if c := closest(k, known); c != "" {
					msg += fmt.Sprintf(". Did you mean %q?", c)
				}
				r.add(Warning, p.keyLine, p.keyCol, pathOf(ptr), msg)
			}
		}
	}
}
