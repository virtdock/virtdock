package cloudinit

import (
	"crypto/rand"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

// Spec is how a new VM is set up on its first boot. Either Simple, for
// people who'd rather fill in a form, or the user-data and network-config
// themselves.
type Spec struct {
	// Mode: "simple" or "custom".
	Mode   string  `json:"mode"`
	Simple *Simple `json:"simple,omitempty"`
	// UserData and NetworkConfig are the files as written ("custom").
	UserData      string `json:"userData,omitempty"`
	NetworkConfig string `json:"networkConfig,omitempty"`
	// Pool holds the seed disk; empty means the pool of the first new disk.
	Pool string `json:"pool,omitempty"`
}

// Simple are the settings most VMs need.
type Simple struct {
	Hostname string `json:"hostname,omitempty"`
	// User is the account to create; it may use sudo without a password.
	User  string `json:"user"`
	Shell string `json:"shell,omitempty"` // default /bin/bash
	// SSHKeys are public keys in authorized_keys format.
	SSHKeys []string `json:"sshKeys,omitempty"`
	// Password is hashed before it's written; empty means none (key only).
	Password string `json:"password,omitempty"`
	// SSHPassword allows logging in over SSH with the password.
	SSHPassword bool     `json:"sshPassword,omitempty"`
	Timezone    string   `json:"timezone,omitempty"`
	Packages    []string `json:"packages,omitempty"`
	Upgrade     bool     `json:"upgrade,omitempty"`
	// GuestAgent installs and starts qemu-guest-agent.
	GuestAgent bool `json:"guestAgent,omitempty"`
	// Commands run as root at the end of the first boot, in order.
	Commands []string `json:"commands,omitempty"`
	// Network is a fixed address for the first interface; nil means DHCP.
	Network *StaticNetwork `json:"network,omitempty"`
}

// StaticNetwork is a fixed IPv4 or IPv6 address.
type StaticNetwork struct {
	Address string   `json:"address"` // with prefix: 192.168.1.50/24
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
	// MAC of the interface to configure; empty matches any e* interface.
	MAC string `json:"mac,omitempty"`
}

// FieldError is a problem with one field of Simple.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string { return e.Field + ": " + e.Message }

var (
	hostLabelRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	userRe      = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	packageRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:@/=-]*$`)
	tzRe        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$`)
	shellRe     = regexp.MustCompile(`^/[A-Za-z0-9/_.-]+$`)
)

// Check reports every field that's wrong, so a form can mark them all.
func (s Simple) Check() []FieldError {
	var errs []FieldError
	bad := func(f, m string) { errs = append(errs, FieldError{f, m}) }
	if h := s.Hostname; h != "" {
		if len(h) > 253 {
			bad("hostname", "at most 253 characters")
		}
		for l := range strings.SplitSeq(h, ".") {
			if !hostLabelRe.MatchString(l) {
				bad("hostname", "letters, digits and -, separated by dots (no _ or spaces)")
				break
			}
		}
	}
	switch {
	case s.User == "":
		bad("user", "required")
	case s.User == "root":
		bad("user", "use another name: root can't log in over SSH on most images")
	case !userRe.MatchString(s.User):
		bad("user", "lower-case letters, digits, _ and -, starting with a letter (at most 32)")
	}
	if s.Shell != "" && !shellRe.MatchString(s.Shell) {
		bad("shell", "a path such as /bin/bash")
	}
	for i, k := range s.SSHKeys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k)); err != nil {
			if strings.HasPrefix(k, "-----BEGIN") {
				bad("sshKeys", fmt.Sprintf("key %d is a private key; paste the public key (the .pub file)", i+1))
			} else {
				bad("sshKeys", fmt.Sprintf("key %d isn't an SSH public key (it should look like ssh-ed25519 AAAA... you@host)", i+1))
			}
		}
	}
	if len(nonEmpty(s.SSHKeys)) == 0 && s.Password == "" {
		bad("sshKeys", "add an SSH key or a password, or you can't log in")
	}
	if s.Password != "" && len(s.Password) < 8 {
		bad("password", "at least 8 characters")
	}
	if s.SSHPassword && s.Password == "" {
		bad("password", "set a password to allow password login over SSH")
	}
	if s.Timezone != "" && !tzRe.MatchString(s.Timezone) {
		bad("timezone", "a zone such as Europe/Oslo or UTC")
	}
	for _, p := range s.Packages {
		if p = strings.TrimSpace(p); p != "" && !packageRe.MatchString(p) {
			bad("packages", fmt.Sprintf("%q isn't a package name", p))
		}
	}
	for i, c := range s.Commands {
		if strings.ContainsAny(c, "\n\r") {
			bad("commands", fmt.Sprintf("command %d: one line per command", i+1))
		}
	}
	if n := s.Network; n != nil {
		pfx, err := netip.ParsePrefix(strings.TrimSpace(n.Address))
		if err != nil || pfx.Addr() == pfx.Masked().Addr() && pfx.Bits() < pfx.Addr().BitLen()-1 {
			bad("network.address", "an address with its prefix length, such as 192.168.1.50/24")
		}
		if g := strings.TrimSpace(n.Gateway); g != "" {
			ga, err := netip.ParseAddr(g)
			switch {
			case err != nil:
				bad("network.gateway", "an IP address, such as 192.168.1.1")
			case pfx.IsValid() && !pfx.Contains(ga):
				bad("network.gateway", fmt.Sprintf("%s isn't in %s", g, pfx.Masked()))
			}
		}
		for _, d := range n.DNS {
			if d = strings.TrimSpace(d); d != "" {
				if _, err := netip.ParseAddr(d); err != nil {
					bad("network.dns", fmt.Sprintf("%q isn't an IP address", d))
				}
			}
		}
		if n.MAC != "" && !macRe.MatchString(n.MAC) {
			bad("network.mac", "a MAC address such as 52:54:00:12:34:56")
		}
	}
	return errs
}

var macRe = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

func nonEmpty(xs []string) []string {
	var out []string
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// Render turns the settings into user-data and, for a fixed address,
// network-config. The password is hashed here; the result never holds it.
// It doesn't refuse settings Check would, so a form can show what it makes
// while it's being filled in.
func (s Simple) Render() (userData, networkConfig string, err error) {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	q := quote
	w("#cloud-config\n")
	w("# Written by virtdock from the simple settings. cloud-init runs it once,\n")
	w("# on the first boot. Reference: https://docs.cloud-init.io/en/latest/reference/examples.html\n")
	if s.Hostname != "" {
		w("\nhostname: %s\n", q(s.Hostname))
	}

	w("\n# The account to log in with; sudo works without a password.\n")
	w("users:\n  - name: %s\n", q(s.User))
	w("    sudo: %s\n", q("ALL=(ALL) NOPASSWD:ALL"))
	shell := s.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	w("    shell: %s\n", q(shell))
	if s.Password != "" {
		h, err := HashPassword(s.Password)
		if err != nil {
			return "", "", err
		}
		w("    lock_passwd: false\n")
		w("    hashed_passwd: %s\n", q(h))
	}
	if keys := nonEmpty(s.SSHKeys); len(keys) > 0 {
		w("    ssh_authorized_keys:\n")
		for _, k := range keys {
			w("      - %s\n", q(k))
		}
	}
	if s.SSHPassword {
		w("\n# Allow logging in over SSH with the password, not only with a key.\nssh_pwauth: true\n")
	}
	if s.Timezone != "" {
		w("\ntimezone: %s\n", q(s.Timezone))
	}

	pkgs := nonEmpty(s.Packages)
	if s.GuestAgent && !contains(pkgs, "qemu-guest-agent") {
		pkgs = append([]string{"qemu-guest-agent"}, pkgs...)
	}
	if len(pkgs) > 0 || s.Upgrade {
		w("\n# Packages, from the distribution's own repositories.\n")
		w("package_update: true\n")
		if s.Upgrade {
			w("package_upgrade: true\n")
		}
		if len(pkgs) > 0 {
			w("packages:\n")
			for _, p := range pkgs {
				w("  - %s\n", q(p))
			}
		}
	}

	cmds := nonEmpty(s.Commands)
	if s.GuestAgent {
		// Installing the agent doesn't start it on every distribution: its
		// unit is started by udev, which already ran before the install.
		cmds = append([]string{"systemctl start qemu-guest-agent || true"}, cmds...)
	}
	if len(cmds) > 0 {
		w("\n# Run as root at the end of the first boot, in this order.\n")
		w("runcmd:\n")
		for _, c := range cmds {
			w("  - %s\n", q(c))
		}
	}

	if n := s.Network; n != nil {
		networkConfig, err = n.render()
		if err != nil {
			return "", "", err
		}
	}
	return b.String(), networkConfig, nil
}

func (n StaticNetwork) render() (string, error) {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	w("# Written by virtdock: a fixed address for the first network interface.\n")
	w("# Reference: https://docs.cloud-init.io/en/latest/reference/network-config-format-v2.html\n")
	w("version: 2\nethernets:\n  primary:\n    match:\n")
	if n.MAC != "" {
		w("      macaddress: %s\n", quote(strings.ToLower(n.MAC)))
	} else {
		w("      name: %s\n", quote("e*"))
	}
	w("    addresses:\n      - %s\n", quote(strings.TrimSpace(n.Address)))
	if g := strings.TrimSpace(n.Gateway); g != "" {
		w("    routes:\n      - to: default\n        via: %s\n", quote(g))
	}
	if dns := nonEmpty(n.DNS); len(dns) > 0 {
		w("    nameservers:\n      addresses:\n")
		for _, d := range dns {
			w("        - %s\n", quote(d))
		}
	}
	return b.String(), nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// quote writes s as a YAML scalar, quoted only when it has to be: plain
// where that's safe keeps the file readable for people learning the format.
func quote(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%q", s)
	}
	v := strings.TrimSuffix(string(out), "\n")
	// yaml.v3 leaves YAML 1.1 booleans (yes, on) plain; PyYAML would read
	// them as true/false.
	if yaml11True.MatchString(v) || yaml11False.MatchString(v) || yaml11Null.MatchString(v) {
		return `"` + v + `"`
	}
	return v
}

// ---- the seed disk ----

// Files are the NoCloud files for a VM.
type Files struct {
	MetaData      string
	UserData      string
	NetworkConfig string
}

// Prepare checks the spec and returns the files for the seed disk. name is
// the VM's name, the hostname unless the settings give one. Validation
// errors come back as *Invalid.
func (sp Spec) Prepare(name string) (Files, error) {
	var f Files
	hostname := name
	switch sp.Mode {
	case "simple":
		if sp.Simple == nil {
			return f, fmt.Errorf("cloud-init: no settings")
		}
		if errs := sp.Simple.Check(); len(errs) > 0 {
			return f, &Invalid{Fields: errs}
		}
		ud, nc, err := sp.Simple.Render()
		if err != nil {
			return f, err
		}
		f.UserData, f.NetworkConfig = ud, nc
		if sp.Simple.Hostname != "" {
			hostname = sp.Simple.Hostname
		}
	case "custom":
		ur := ValidateUserData(sp.UserData)
		nr := ValidateNetworkConfig(sp.NetworkConfig)
		if !ur.Valid || !nr.Valid {
			return f, &Invalid{UserData: ur, NetworkConfig: nr}
		}
		f.UserData, f.NetworkConfig = sp.UserData, sp.NetworkConfig
	default:
		return f, fmt.Errorf("cloud-init: unknown mode %q", sp.Mode)
	}
	if !hostLabelRe.MatchString(strings.Split(hostname, ".")[0]) {
		// VM names may contain _ + . which hostnames can't.
		hostname = strings.Trim(regexp.MustCompile(`[^A-Za-z0-9-]+`).ReplaceAllString(hostname, "-"), "-")
	}
	f.MetaData = fmt.Sprintf("instance-id: %s\nlocal-hostname: %s\n", newInstanceID(), hostname)
	return f, nil
}

// Invalid is a spec that can't be used, with what's wrong.
type Invalid struct {
	Fields        []FieldError
	UserData      Result
	NetworkConfig Result
}

func (e *Invalid) Error() string {
	if len(e.Fields) > 0 {
		return "cloud-init: " + e.Fields[0].Error()
	}
	for _, r := range []struct {
		name string
		res  Result
	}{{"user-data", e.UserData}, {"network-config", e.NetworkConfig}} {
		for _, is := range r.res.Issues {
			if is.Severity == Error {
				where := ""
				if is.Line > 0 {
					where = fmt.Sprintf(" line %d:", is.Line)
				}
				return fmt.Sprintf("cloud-init %s:%s %s", r.name, where, is.Message)
			}
		}
	}
	return "cloud-init settings are not valid"
}

// Seed builds the NoCloud seed disk: an ISO labelled "cidata".
func (f Files) Seed() ([]byte, error) {
	files := []isoFile{{"meta-data", []byte(f.MetaData)}, {"user-data", []byte(f.UserData)}}
	if strings.TrimSpace(f.NetworkConfig) != "" {
		files = append(files, isoFile{"network-config", []byte(f.NetworkConfig)})
	}
	return buildISO("cidata", files, time.Now())
}

// newInstanceID is a fresh id: cloud-init runs its first-boot work once
// per instance id.
func newInstanceID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
