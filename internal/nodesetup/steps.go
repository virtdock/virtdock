package nodesetup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

// Runner does things on the machine. Query only reads and always runs;
// Run and WriteFile change things and only pretend in a dry run.
type Runner interface {
	Query(ctx context.Context, args ...string) (string, error)
	Run(ctx context.Context, args ...string) (string, error)
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm fs.FileMode) error
	Exists(path string) bool
}

// Options are what the person running virtdock-node chose.
type Options struct {
	User     string // the account virtdock logs in as
	Key      string // virtdock's public key, an authorized_keys line
	Sudoers  bool   // let the user run firewall-cmd and reboot/poweroff
	SudoUser string // who ran sudo: added to the libvirt group too
}

// Step is one part of the setup.
type Step struct {
	ID, Title string
	// Check reports whether the step is done already.
	Check func(ctx context.Context, r Runner) (bool, error)
	// Apply does it.
	Apply func(ctx context.Context, r Runner) error
}

// errNeedsYou marks a step only a person can do (the BIOS).
var errNeedsYou = errors.New("needs you")

const virshURI = "qemu:///system"

func virsh(args ...string) []string { return append([]string{"virsh", "-c", virshURI}, args...) }

// virshInfo reads "Key: value" lines of virsh net-info / pool-info.
func virshInfo(out string) map[string]string {
	m := map[string]string{}
	for l := range strings.SplitSeq(out, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

// JournalGroup is the group that may read the system journal.
func journalGroup(ctx context.Context, r Runner) string {
	if _, err := r.Query(ctx, "getent", "group", "systemd-journal"); err == nil {
		return "systemd-journal"
	}
	return "adm"
}

// Plan is the setup of a machine, in order.
func Plan(o OS, opt Options) []Step {
	steps := []Step{
		packagesStep(o),
		servicesStep(o),
		networkStep(),
		poolStep(),
		userStep(opt),
	}
	if opt.Key != "" {
		steps = append(steps, keyStep(opt))
	}
	steps = append(steps, sshdStep(o))
	if opt.Sudoers {
		steps = append(steps, sudoersStep(opt))
	}
	if opt.SudoUser != "" && opt.SudoUser != "root" && opt.SudoUser != opt.User {
		steps = append(steps, ownAccountStep(opt.SudoUser))
	}
	steps = append(steps, selinuxStep(), verifyStep(opt))
	return steps
}

func packagesStep(o OS) Step {
	req, opt := o.Packages()
	installed := func(ctx context.Context, r Runner, p string) bool {
		out, err := r.Query(ctx, o.installedCmd(p)...)
		return err == nil && (o.Family != Debian || strings.HasSuffix(strings.TrimSpace(out), " installed"))
	}
	return Step{
		ID: "packages", Title: "Install QEMU, libvirt, UEFI and TPM support, and the NFS client",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			for _, p := range append(slices.Clone(req), opt...) {
				if !installed(ctx, r, p) {
					return false, nil
				}
			}
			return true, nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			if o.Family == Debian {
				if out, err := r.Run(ctx, "apt-get", "update"); err != nil {
					return cmdErr("apt-get update", out, err)
				}
			}
			// Only what's missing: asking for something another installed
			// package provides can make the package manager ask questions.
			var need []string
			for _, p := range req {
				if !installed(ctx, r, p) {
					need = append(need, p)
				}
			}
			if len(need) > 0 {
				if out, err := o.install(ctx, r, need...); err != nil {
					return cmdErr("installing "+strings.Join(need, " "), out, err)
				}
			}
			var missing []string
			for _, p := range opt {
				if installed(ctx, r, p) {
					continue
				}
				if _, err := o.install(ctx, r, p); err != nil {
					missing = append(missing, p)
				}
			}
			if len(missing) > 0 {
				return fmt.Errorf("%w: these optional packages aren't available here: %s (VMs can't use what they provide)", errPartly, strings.Join(missing, ", "))
			}
			return nil
		},
	}
}

// errPartly: the step did what it could; the rest is in the report.
var errPartly = errors.New("partly")

func cmdErr(what, out string, err error) error {
	out = strings.TrimSpace(out)
	if lines := strings.Split(out, "\n"); len(lines) > 8 {
		out = strings.Join(lines[len(lines)-8:], "\n")
	}
	if out != "" {
		return fmt.Errorf("%s: %w\n%s", what, err, out)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func servicesStep(o OS) Step {
	var units []string
	if o.Modular() {
		for _, d := range modularDrivers {
			units = append(units, "virt"+d+"d.socket", "virt"+d+"d-ro.socket", "virt"+d+"d-admin.socket")
		}
	}
	enabled := func(ctx context.Context, r Runner, u string) bool {
		out, _ := r.Query(ctx, "systemctl", "is-enabled", u)
		return strings.TrimSpace(out) == "enabled"
	}
	return Step{
		ID: "services", Title: "Start libvirt, and start it at boot",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			if !o.Modular() {
				// Enabled is enough: a socket-activated libvirtd may exit when
				// idle. The last step checks that libvirt answers.
				return enabled(ctx, r, "libvirtd"), nil
			}
			for _, u := range append(slices.Clone(units), "virtqemud.service") {
				if !enabled(ctx, r, u) {
					return false, nil
				}
			}
			return true, nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			if !o.Modular() {
				if out, err := r.Run(ctx, "systemctl", "enable", "--now", "libvirtd"); err != nil {
					return cmdErr("starting libvirtd", out, err)
				}
				return nil
			}
			// One daemon per driver, started on demand through its sockets.
			// The QEMU daemon also starts at boot itself, so VMs marked to
			// start automatically do.
			if out, err := r.Run(ctx, append([]string{"systemctl", "enable", "--now"}, units...)...); err != nil {
				return cmdErr("starting the libvirt sockets", out, err)
			}
			if out, err := r.Run(ctx, "systemctl", "enable", "virtqemud.service"); err != nil {
				return cmdErr("enabling virtqemud", out, err)
			}
			return nil
		},
	}
}

// defaultNetworkXML is libvirt's own default NAT network, for when the
// package didn't install /usr/share/libvirt/networks/default.xml.
const defaultNetworkXML = `<network>
  <name>default</name>
  <forward mode="nat"/>
  <bridge name="virbr0" stp="on" delay="0"/>
  <ip address="192.168.122.1" netmask="255.255.255.0">
    <dhcp><range start="192.168.122.2" end="192.168.122.254"/></dhcp>
  </ip>
</network>
`

func networkStep() Step {
	return Step{
		ID: "network", Title: "Create the NAT network \"default\" and start it at boot",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			out, err := r.Query(ctx, virsh("net-info", "default")...)
			info := virshInfo(out)
			return err == nil && info["Active"] == "yes" && info["Autostart"] == "yes", nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			out, err := r.Query(ctx, virsh("net-info", "default")...)
			if err != nil {
				file := "/usr/share/libvirt/networks/default.xml"
				if !r.Exists(file) {
					file = "/tmp/virtdock-default-network.xml"
					if err := r.WriteFile(file, []byte(defaultNetworkXML), 0o644); err != nil {
						return err
					}
				}
				if out, err := r.Run(ctx, virsh("net-define", file)...); err != nil {
					return cmdErr("defining the network", out, err)
				}
			}
			info := virshInfo(out)
			if info["Autostart"] != "yes" {
				if out, err := r.Run(ctx, virsh("net-autostart", "default")...); err != nil {
					return cmdErr("net-autostart", out, err)
				}
			}
			if info["Active"] != "yes" {
				if out, err := r.Run(ctx, virsh("net-start", "default")...); err != nil {
					return cmdErr("starting the network (is 192.168.122.0/24 in use on your LAN already?)", out, err)
				}
			}
			return nil
		},
	}
}

const imagesDir = "/var/lib/libvirt/images"

func poolStep() Step {
	return Step{
		ID: "pool", Title: "Create the storage pool \"default\" (" + imagesDir + ") and start it at boot",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			out, err := r.Query(ctx, virsh("pool-info", "default")...)
			info := virshInfo(out)
			return err == nil && info["State"] == "running" && info["Autostart"] == "yes", nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			out, err := r.Query(ctx, virsh("pool-info", "default")...)
			if err != nil {
				for _, c := range [][]string{
					virsh("pool-define-as", "default", "dir", "--target", imagesDir),
					virsh("pool-build", "default"),
				} {
					if out, err := r.Run(ctx, c...); err != nil {
						return cmdErr(strings.Join(c[3:], " "), out, err)
					}
				}
			}
			info := virshInfo(out)
			if info["State"] != "running" {
				if out, err := r.Run(ctx, virsh("pool-start", "default")...); err != nil {
					return cmdErr("starting the pool", out, err)
				}
			}
			if info["Autostart"] != "yes" {
				if out, err := r.Run(ctx, virsh("pool-autostart", "default")...); err != nil {
					return cmdErr("pool-autostart", out, err)
				}
			}
			return nil
		},
	}
}

func userStep(opt Options) Step {
	return Step{
		ID: "user", Title: fmt.Sprintf("Create the user %s (libvirt and system logs, no password)", opt.User),
		Check: func(ctx context.Context, r Runner) (bool, error) {
			out, err := r.Query(ctx, "id", "-nG", opt.User)
			g := strings.Fields(out)
			return err == nil && slices.Contains(g, "libvirt") && slices.Contains(g, journalGroup(ctx, r)), nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			groups := "libvirt," + journalGroup(ctx, r)
			if _, err := r.Query(ctx, "id", opt.User); err != nil {
				if out, err := r.Run(ctx, "useradd", "--create-home", "--shell", "/bin/bash", "--groups", groups, opt.User); err != nil {
					return cmdErr("useradd", out, err)
				}
				return nil
			}
			if out, err := r.Run(ctx, "usermod", "-aG", groups, opt.User); err != nil {
				return cmdErr("usermod", out, err)
			}
			return nil
		},
	}
}

// homeOf is a user's home directory.
func homeOf(ctx context.Context, r Runner, user string) (string, error) {
	out, err := r.Query(ctx, "getent", "passwd", user)
	f := strings.Split(strings.TrimSpace(out), ":")
	if err != nil || len(f) < 6 || f[5] == "" {
		return "", fmt.Errorf("no home directory for %s", user)
	}
	return f[5], nil
}

// keyBody is the type and base64 part of an authorized_keys line.
func keyBody(line string) string {
	f := strings.Fields(line)
	if len(f) < 2 {
		return line
	}
	return f[0] + " " + f[1]
}

func keyStep(opt Options) Step {
	return Step{
		ID: "ssh-key", Title: "Let virtdock log in as " + opt.User + " with its SSH key",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			home, err := homeOf(ctx, r, opt.User)
			if err != nil {
				return false, nil // the user step comes first; a dry run has none yet
			}
			b, err := r.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
			return err == nil && strings.Contains(string(b), keyBody(opt.Key)), nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			home, err := homeOf(ctx, r, opt.User)
			if err != nil {
				return err
			}
			dir := filepath.Join(home, ".ssh")
			file := filepath.Join(dir, "authorized_keys")
			old, _ := r.ReadFile(file)
			content := string(old)
			if content != "" && !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			content += strings.TrimSpace(opt.Key) + "\n"
			if out, err := r.Run(ctx, "install", "-d", "-m", "0700", dir); err != nil {
				return cmdErr("creating "+dir, out, err)
			}
			if err := r.WriteFile(file, []byte(content), 0o600); err != nil {
				return err
			}
			// "user:" is the user and its login group, whatever that's called.
			if out, err := r.Run(ctx, "chown", opt.User+":", dir, file); err != nil {
				return cmdErr("chown", out, err)
			}
			if r.Exists("/usr/sbin/restorecon") {
				_, _ = r.Run(ctx, "restorecon", "-R", dir) // SELinux label for sshd
			}
			return nil
		},
	}
}

func sshdStep(o OS) Step {
	unit, pkg := o.sshd()
	return Step{
		ID: "sshd", Title: "Make sure the SSH server runs",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			out, _ := r.Query(ctx, "systemctl", "is-active", unit)
			return strings.TrimSpace(out) == "active", nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			if out, err := o.install(ctx, r, pkg); err != nil {
				return cmdErr("installing "+pkg, out, err)
			}
			if out, err := r.Run(ctx, "systemctl", "enable", "--now", unit); err != nil {
				return cmdErr("starting "+unit, out, err)
			}
			return nil
		},
	}
}

const sudoersFile = "/etc/sudoers.d/virtdock"

// SudoersContent lets the user change the firewall and restart or shut
// down the host, and nothing else.
func sudoersContent(ctx context.Context, r Runner, user string) string {
	path := func(name, fallback string) string {
		if out, err := r.Query(ctx, "sh", "-c", "command -v "+name); err == nil && strings.HasPrefix(strings.TrimSpace(out), "/") {
			return strings.TrimSpace(out)
		}
		return fallback
	}
	systemctl := path("systemctl", "/usr/bin/systemctl")
	return fmt.Sprintf("# Written by virtdock-node: lets virtdock change the firewall and restart or\n# shut down this host. Nothing else.\n%s ALL=(root) NOPASSWD: %s, %s reboot, %s poweroff\n",
		user, path("firewall-cmd", "/usr/bin/firewall-cmd"), systemctl, systemctl)
}

func sudoersStep(opt Options) Step {
	return Step{
		ID: "sudo", Title: "Let " + opt.User + " use the firewall and restart or shut down the host (sudo, those commands only)",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			b, err := r.ReadFile(sudoersFile)
			return err == nil && string(b) == sudoersContent(ctx, r, opt.User), nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			tmp := "/etc/sudoers.d/.virtdock.new"
			if err := r.WriteFile(tmp, []byte(sudoersContent(ctx, r, opt.User)), 0o440); err != nil {
				return err
			}
			// A broken sudoers file locks everyone out of sudo: check first.
			if out, err := r.Run(ctx, "visudo", "-cf", tmp); err != nil {
				_, _ = r.Run(ctx, "rm", "-f", tmp)
				return cmdErr("checking the sudoers rule", out, err)
			}
			if out, err := r.Run(ctx, "mv", "-f", tmp, sudoersFile); err != nil {
				return cmdErr("installing the sudoers rule", out, err)
			}
			return nil
		},
	}
}

func ownAccountStep(user string) Step {
	return Step{
		ID: "your-account", Title: "Add your account (" + user + ") to the libvirt group, so you can use virsh without sudo",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			out, err := r.Query(ctx, "id", "-nG", user)
			return err == nil && slices.Contains(strings.Fields(out), "libvirt"), nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			if out, err := r.Run(ctx, "usermod", "-aG", "libvirt", user); err != nil {
				return cmdErr("usermod", out, err)
			}
			return nil
		},
	}
}

// selinuxStep lets QEMU use disks on NFS shares. Only where SELinux is on.
func selinuxStep() Step {
	on := func(ctx context.Context, r Runner) bool {
		out, err := r.Query(ctx, "getenforce")
		return err == nil && strings.TrimSpace(out) != "Disabled"
	}
	return Step{
		ID: "selinux", Title: "Let VMs use disks on NFS shares (SELinux)",
		Check: func(ctx context.Context, r Runner) (bool, error) {
			if !on(ctx, r) {
				return true, nil
			}
			out, err := r.Query(ctx, "getsebool", "virt_use_nfs")
			return err == nil && strings.HasSuffix(strings.TrimSpace(out), "on"), nil
		},
		Apply: func(ctx context.Context, r Runner) error {
			if out, err := r.Run(ctx, "setsebool", "-P", "virt_use_nfs", "on"); err != nil {
				return cmdErr("setsebool", out, err)
			}
			return nil
		},
	}
}

// verifyStep checks what virtdock will do: reach libvirt as the user.
func verifyStep(opt Options) Step {
	return Step{
		ID: "verify", Title: "Check that " + opt.User + " can reach libvirt and that /dev/kvm exists",
		Check: func(context.Context, Runner) (bool, error) { return false, nil },
		Apply: func(ctx context.Context, r Runner) error {
			if !r.Exists("/dev/kvm") {
				return fmt.Errorf("%w: /dev/kvm is missing: hardware virtualization is off (VT-x / AMD-V in the BIOS or UEFI setup)", errNeedsYou)
			}
			if out, err := r.Query(ctx, "runuser", "-u", opt.User, "--", "virsh", "-c", virshURI, "list", "--all"); err != nil {
				return cmdErr(opt.User+" can't reach libvirt", out, err)
			}
			return nil
		},
	}
}
