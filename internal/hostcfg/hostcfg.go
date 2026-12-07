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
	"strings"

	"github.com/virtdock/virtdock/internal/transport"
)

// asRoot wraps a command so it runs as root when possible: directly when
// the session is root, through passwordless sudo otherwise, falling back
// to the unprivileged user (enough for read-only queries via polkit).
func asRoot(cmd string) string {
	return fmt.Sprintf(`if [ "$(id -u)" = 0 ]; then %[1]s; elif sudo -n true 2>/dev/null; then sudo -n %[1]s; else %[1]s; fi`, cmd)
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

const fwScript = `fw() { %s; }
command -v firewall-cmd >/dev/null 2>&1 || { echo "@NOFW"; exit 0; }
if [ "$(id -u)" = 0 ] || sudo -n true 2>/dev/null; then echo "@WRITABLE"; fi
st=$(fw --state 2>&1); echo "@STATE $st"
[ "$st" = running ] || exit 0
echo "@DEFAULT $(fw --get-default-zone)"
echo "@SERVICES $(fw --get-services)"
for z in $( (fw --get-active-zones | grep -v '^[[:space:]]'; fw --get-default-zone) | sort -u); do
  echo "@ZONE $z"; fw --zone="$z" --list-all
done`

func GetFirewall(ctx context.Context, t transport.Transport) (Firewall, error) {
	fw := Firewall{Backend: "none", Zones: []Zone{}, Services: []string{}}
	out, err := t.Exec(ctx, fmt.Sprintf(fwScript, asRoot(`firewall-cmd "$@"`)))
	if err != nil {
		return fw, fmt.Errorf("firewall query: %w", err)
	}
	var def string
	var cur *Zone
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "@NOFW":
			fw.Message = "firewalld is not installed on this node"
			return fw, nil
		case line == "@WRITABLE":
			fw.Writable = true
		case strings.HasPrefix(line, "@STATE "):
			fw.Backend = "firewalld"
			st := strings.TrimPrefix(line, "@STATE ")
			fw.Running = st == "running"
			if !fw.Running {
				fw.Message = "firewalld: " + st
			}
		case strings.HasPrefix(line, "@DEFAULT "):
			def = strings.TrimPrefix(line, "@DEFAULT ")
		case strings.HasPrefix(line, "@SERVICES "):
			fw.Services = strings.Fields(strings.TrimPrefix(line, "@SERVICES "))
		case strings.HasPrefix(line, "@ZONE "):
			fw.Zones = append(fw.Zones, Zone{Name: strings.TrimPrefix(line, "@ZONE "), Interfaces: []string{}, Sources: []string{}, Services: []string{}, Ports: []string{}, RichRules: []string{}})
			cur = &fw.Zones[len(fw.Zones)-1]
			cur.Default = cur.Name == def
		case cur != nil && strings.HasPrefix(line, cur.Name):
			cur.Active = strings.Contains(line, "(active)") || strings.Contains(line, "active)")
		case cur != nil && strings.HasPrefix(line, "\t") && strings.HasPrefix(strings.TrimSpace(line), "rule "):
			cur.RichRules = append(cur.RichRules, strings.TrimSpace(line))
		case cur != nil:
			k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch k {
			case "target":
				cur.Target = v
			case "interfaces":
				cur.Interfaces = strings.Fields(v)
			case "sources":
				cur.Sources = strings.Fields(v)
			case "services":
				cur.Services = strings.Fields(v)
			case "ports":
				cur.Ports = strings.Fields(v)
			case "masquerade":
				cur.Masquerade = v == "yes"
			case "forward":
				cur.Forward = v == "yes"
			}
		}
	}
	return fw, nil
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
	cmd := asRoot("firewall-cmd "+arg) + " && " + asRoot("firewall-cmd --permanent "+arg)
	if out, err := t.Exec(ctx, cmd); err != nil {
		return fmt.Errorf("firewall-cmd failed (needs root or passwordless sudo): %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
