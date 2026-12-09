// Package hostcfg reads and changes host configuration that libvirt does
// not manage (firewall, host interfaces) by running commands on the node.
package hostcfg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/virtdock/virtdock/internal/transport"
)

// fwPrelude defines a shell function fw that runs firewall-cmd as root when
// possible: directly when the session is root, through passwordless sudo
// when sudo allows firewall-cmd, and as the SSH user otherwise. The sudo
// probe asks for firewall-cmd itself (not `sudo -n true`), so a sudoers
// rule limited to firewall-cmd is enough. It prints @WRITABLE when fw runs
// as root, and @USER / @PATH so error messages can name the sudoers rule.
const fwPrelude = `command -v firewall-cmd >/dev/null 2>&1 || { echo "@NOFW"; exit 0; }
echo "@USER $(id -un)"; echo "@PATH $(command -v firewall-cmd)"
if [ "$(id -u)" = 0 ]; then fw() { firewall-cmd "$@"; }; echo "@WRITABLE"
elif sudo -n firewall-cmd --version >/dev/null 2>&1; then fw() { sudo -n firewall-cmd "$@"; }; echo "@WRITABLE"
else fw() { firewall-cmd "$@"; }; fi
`

// sudoersHint is the narrowest rule that lets virtdock manage firewalld.
func sudoersHint(user, path string) string {
	if user == "" {
		user = "<ssh-user>"
	}
	if path == "" {
		path = "/usr/bin/firewall-cmd"
	}
	return fmt.Sprintf("%s ALL=(root) NOPASSWD: %s", user, path)
}

// ---- Host interfaces ----

type HostInterface struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"` // ethernet, bridge, bond, vlan, tun, loopback, ...
	State  string   `json:"state"`
	MAC    string   `json:"mac,omitempty"`
	MTU    int      `json:"mtu"`
	Master string   `json:"master,omitempty"`
	Addrs  []string `json:"addrs"`
}

func Interfaces(ctx context.Context, t transport.Transport) ([]HostInterface, error) {
	out, err := t.Exec(ctx, "ip -j -d addr show")
	if err != nil {
		return nil, fmt.Errorf("ip addr: %w", err)
	}
	var raw []struct {
		IfName    string   `json:"ifname"`
		Flags     []string `json:"flags"`
		MTU       int      `json:"mtu"`
		OperState string   `json:"operstate"`
		LinkType  string   `json:"link_type"`
		Address   string   `json:"address"`
		Master    string   `json:"master"`
		LinkInfo  *struct {
			Kind string `json:"info_kind"`
		} `json:"linkinfo"`
		AddrInfo []struct {
			Family    string `json:"family"`
			Local     string `json:"local"`
			PrefixLen int    `json:"prefixlen"`
			Scope     string `json:"scope"`
		} `json:"addr_info"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse ip output: %w", err)
	}
	res := make([]HostInterface, 0, len(raw))
	for _, r := range raw {
		i := HostInterface{Name: r.IfName, State: strings.ToLower(r.OperState), MAC: r.Address, MTU: r.MTU, Master: r.Master, Addrs: []string{}}
		switch {
		case r.LinkType == "loopback":
			i.Kind = "loopback"
		case r.LinkInfo != nil && r.LinkInfo.Kind != "":
			i.Kind = r.LinkInfo.Kind
		default:
			i.Kind = "ethernet"
		}
		if i.State == "unknown" {
			for _, f := range r.Flags {
				if f == "UP" {
					i.State = "up"
				}
			}
		}
		for _, a := range r.AddrInfo {
			if a.Scope == "link" && a.Family == "inet6" {
				continue
			}
			i.Addrs = append(i.Addrs, fmt.Sprintf("%s/%d", a.Local, a.PrefixLen))
		}
		res = append(res, i)
	}
	return res, nil
}

// ---- Firewall (firewalld) ----

type Zone struct {
	Name       string   `json:"name"`
	Active     bool     `json:"active"`
	Default    bool     `json:"default"`
	Target     string   `json:"target"`
	Interfaces []string `json:"interfaces"`
	Sources    []string `json:"sources"`
	Services   []string `json:"services"`
	Ports      []string `json:"ports"`
	Masquerade bool     `json:"masquerade"`
	Forward    bool     `json:"forward"`
	RichRules  []string `json:"richRules"`
}

type Firewall struct {
	Backend  string   `json:"backend"` // firewalld, none
	Running  bool     `json:"running"`
	Writable bool     `json:"writable"` // root or passwordless sudo
	Message  string   `json:"message,omitempty"`
	Zones    []Zone   `json:"zones"`
	Services []string `json:"services"` // known service names
}

// fwScript lists the default zone and every active zone. It has to work
// with every firewalld still in use (0.4 on EL7 to 2.x on Fedora), so it
// relies only on the zone name being the first word of each unindented
// --get-active-zones line: 2.x appends " (default)", older ones do not.
// LC_ALL=C keeps firewall-cmd from translating the --list-all keys.
const fwScript = fwPrelude + `export LC_ALL=C
st=$(fw --state 2>&1); echo "@STATE $st"
[ "$st" = running ] || exit 0
echo "@DEFAULT $(fw --get-default-zone)"
echo "@SERVICES $(fw --get-services)"
for z in $( (fw --get-active-zones | grep -v '^[[:space:]]' | sed 's/[[:space:]].*//'; fw --get-default-zone) | sort -u); do
  echo "@ZONE $z"; fw --zone="$z" --list-all
done`

func GetFirewall(ctx context.Context, t transport.Transport) (Firewall, error) {
	out, err := t.Exec(ctx, fwScript)
	if err != nil {
		return Firewall{Backend: "none", Zones: []Zone{}, Services: []string{}}, fmt.Errorf("firewall query: %w", err)
	}
	return parseFirewall(out), nil
}

// parseFirewall reads the output of fwScript. It is lenient about the
// firewall-cmd format: unknown keys are ignored, and every list is
// de-duplicated because the UI keys on zone names and list values.
func parseFirewall(out []byte) Firewall {
	fw := Firewall{Backend: "none", Zones: []Zone{}, Services: []string{}}
	var def, user, path string
	var cur *Zone
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		indented := trimmed != "" && line[0] != trimmed[0]
		switch {
		case line == "@NOFW":
			fw.Message = "firewalld is not installed on this node"
			return fw
		case line == "@WRITABLE":
			fw.Writable = true
		case strings.HasPrefix(line, "@USER "):
			user = strings.TrimPrefix(line, "@USER ")
		case strings.HasPrefix(line, "@PATH "):
			path = strings.TrimPrefix(line, "@PATH ")
		case strings.HasPrefix(line, "@STATE "):
			fw.Backend = "firewalld"
			st := strings.TrimPrefix(line, "@STATE ")
			fw.Running = st == "running"
			switch {
			case fw.Running:
			case !fw.Writable && isAuthError(st):
				// polkit only lets active local sessions query firewalld;
				// an SSH session needs root.
				fw.Message = fmt.Sprintf("firewalld refused the SSH user %q (%s). virtdock needs root or passwordless sudo for firewall-cmd, for example this sudoers rule: %s", user, st, sudoersHint(user, path))
			default:
				fw.Message = "firewalld: " + st
			}
		case strings.HasPrefix(line, "@DEFAULT "):
			def = strings.TrimSpace(strings.TrimPrefix(line, "@DEFAULT "))
		case strings.HasPrefix(line, "@SERVICES "):
			fw.Services = uniqFields(strings.TrimPrefix(line, "@SERVICES "))
		case strings.HasPrefix(line, "@ZONE "):
			cur = nil
			name := strings.TrimSpace(strings.TrimPrefix(line, "@ZONE "))
			if name == "" || strings.ContainsAny(name, "() \t") || seen[name] {
				continue
			}
			seen[name] = true
			fw.Zones = append(fw.Zones, Zone{Name: name, Interfaces: []string{}, Sources: []string{}, Services: []string{}, Ports: []string{}, RichRules: []string{}})
			cur = &fw.Zones[len(fw.Zones)-1]
			cur.Default = cur.Name == def
		case cur == nil || trimmed == "":
		case !indented:
			// Zone header: "public", "public (active)" or
			// "public (default, active)" depending on version and state.
			if name, flags, _ := strings.Cut(trimmed, " "); name == cur.Name {
				cur.Active = strings.Contains(flags, "active")
				if strings.Contains(flags, "default") {
					cur.Default = true
				}
			}
		case strings.HasPrefix(trimmed, "rule "):
			// Rich rules are listed one per line below "rich rules:".
			if !slices.Contains(cur.RichRules, trimmed) {
				cur.RichRules = append(cur.RichRules, trimmed)
			}
		default:
			k, v, ok := strings.Cut(trimmed, ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch strings.TrimSpace(k) {
			case "target":
				cur.Target = v
			case "interfaces":
				cur.Interfaces = uniqFields(v)
			case "sources":
				cur.Sources = uniqFields(v)
			case "services":
				cur.Services = uniqFields(v)
			case "ports":
				cur.Ports = uniqFields(v)
			case "masquerade":
				cur.Masquerade = v == "yes"
			case "forward":
				cur.Forward = v == "yes"
			}
		}
	}
	return fw
}

// uniqFields splits s on whitespace and drops repeated values, keeping order.
func uniqFields(s string) []string {
	out := []string{}
	for _, f := range strings.Fields(s) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func isAuthError(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "authorization failed") || strings.Contains(s, "not authorized") || strings.Contains(s, "access denied")
}

var (
	zoneRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	serviceRe = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,64}$`)
	portRe    = regexp.MustCompile(`^\d{1,5}(-\d{1,5})?/(tcp|udp|sctp|dccp)$`)
)

// FirewallChange adds or removes a service or port in a zone, both at
// runtime and permanently.
type FirewallChange struct {
	Zone  string `json:"zone"`
	Op    string `json:"op"`   // add, remove
	Kind  string `json:"kind"` // service, port
	Value string `json:"value"`
}

func ChangeFirewall(ctx context.Context, t transport.Transport, c FirewallChange) error {
	if !zoneRe.MatchString(c.Zone) {
		return fmt.Errorf("invalid zone")
	}
	if c.Op != "add" && c.Op != "remove" {
		return fmt.Errorf("op must be add or remove")
	}
	switch c.Kind {
	case "service":
		if !serviceRe.MatchString(c.Value) {
			return fmt.Errorf("invalid service name")
		}
	case "port":
		if !portRe.MatchString(c.Value) {
			return fmt.Errorf("port must look like 8080/tcp or 6000-6010/udp")
		}
	default:
		return fmt.Errorf("kind must be service or port")
	}
	arg := fmt.Sprintf("--zone=%s --%s-%s=%s", c.Zone, c.Op, c.Kind, c.Value)
	cmd := fwPrelude + "fw " + arg + " && fw --permanent " + arg
	out, err := t.Exec(ctx, cmd)
	if err != nil {
		var user, path string
		writable := false
		for _, l := range strings.Split(string(out), "\n") {
			switch {
			case l == "@WRITABLE":
				writable = true
			case strings.HasPrefix(l, "@USER "):
				user = strings.TrimPrefix(l, "@USER ")
			case strings.HasPrefix(l, "@PATH "):
				path = strings.TrimPrefix(l, "@PATH ")
			}
		}
		if !writable {
			return fmt.Errorf("firewall-cmd needs root or passwordless sudo, for example this sudoers rule: %s (%w)", sudoersHint(user, path), err)
		}
		return fmt.Errorf("firewall-cmd failed: %w", err)
	}
	if strings.Contains(string(out), "@NOFW") {
		return fmt.Errorf("firewalld is not installed on this node")
	}
	return nil
}
