// Command virtdock-node sets a Linux machine up as a virtdock node: KVM,
// libvirt, the default network and storage pool, a virtdock user with
// virtdock's SSH key, and optionally sudo for the firewall and power. Then
// it adds the machine to virtdock and leaves a report of what's left to do.
//
// The usual way to run it is the command virtdock shows under Nodes → Add
// node, which downloads it from virtdock with a one-time code.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/virtdock/virtdock/internal/nodesetup"
)

var version = "dev"

const usage = `virtdock-node sets this machine up as a virtdock node.

Usage:
  virtdock-node setup [options]   install and configure, then add the node to virtdock
  virtdock-node check [options]   show what setup would do, change nothing
  virtdock-node version

The command virtdock shows under Nodes → Add node runs setup with --virtdock
and --token, which fetch virtdock's SSH key and add the node when done.
Without them, pass virtdock's public key with --key and add the node in
virtdock yourself.

Options:
`

type options struct {
	virtdock, token, pin, key, user, name, report string
	yes, dryRun, noSudoers                        bool
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		flags(&options{}).PrintDefaults()
		os.Exit(2)
	}
	var o options
	fs := flags(&o)
	switch os.Args[1] {
	case "setup":
	case "check":
		o.dryRun = true
	case "version", "--version":
		fmt.Println("virtdock-node", version)
		return
	case "help", "-h", "--help":
		fmt.Print(usage)
		fs.SetOutput(os.Stdout)
		fs.PrintDefaults()
		return
	default:
		fmt.Fprintf(os.Stderr, "virtdock-node: unknown command %q (setup, check, version)\n", os.Args[1])
		os.Exit(2)
	}
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code, err := run(ctx, o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "virtdock-node:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func flags(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("virtdock-node", flag.ContinueOnError)
	fs.StringVar(&o.virtdock, "virtdock", "", "virtdock's address, e.g. https://virtdock.lan:8080")
	fs.StringVar(&o.token, "token", "", "the one-time code from Nodes → Add node")
	fs.StringVar(&o.pin, "pin", "", "a self-signed virtdock's certificate key (sha256//...), from the setup command")
	fs.StringVar(&o.key, "key", "", "virtdock's public SSH key (ssh-ed25519 AAAA...), instead of fetching it with --token")
	fs.StringVar(&o.user, "user", "virtdock", "the user virtdock logs in as")
	fs.StringVar(&o.name, "name", "", "the node's name in virtdock (default: the host name)")
	fs.StringVar(&o.report, "report", "", "where to write the report (default: virtdock-node-setup.md in your home directory)")
	fs.BoolVar(&o.yes, "yes", false, "don't ask before making changes")
	fs.BoolVar(&o.dryRun, "dry-run", false, "show what would be done, change nothing")
	fs.BoolVar(&o.noSudoers, "no-sudoers", false, "don't let the user run firewall-cmd and reboot/poweroff with sudo")
	return fs
}

var stdin = bufio.NewReader(os.Stdin)

// ask asks a yes/no question; Enter means yes.
func ask(q string) bool {
	fmt.Printf("%s [Y/n] ", q)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		fmt.Println()
		return false
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "" || a == "y" || a == "yes"
}

func run(ctx context.Context, o options) (int, error) {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return 1, fmt.Errorf("can't tell which Linux this is: %w", err)
	}
	osi, err := nodesetup.ParseOSRelease(string(b), runtime.GOARCH)
	if err != nil {
		return 1, err
	}
	if os.Geteuid() != 0 && !o.dryRun {
		return 0, asRoot(o)
	}
	if o.virtdock != "" && !strings.HasPrefix(o.virtdock, "http://") && !strings.HasPrefix(o.virtdock, "https://") {
		o.virtdock = "http://" + o.virtdock
	}
	o.virtdock = strings.TrimRight(o.virtdock, "/")
	if o.token != "" && o.virtdock == "" {
		return 2, errors.New("--token needs --virtdock")
	}
	client := &nodesetup.Client{Base: o.virtdock, Token: o.token, Pin: o.pin}

	if o.key == "" && o.token != "" {
		fmt.Printf("Fetching virtdock's SSH key from %s...\n", o.virtdock)
		if o.key, err = client.Key(ctx); err != nil {
			return 1, fmt.Errorf("fetching virtdock's key: %w", err)
		}
	}
	if o.key != "" && !strings.HasPrefix(o.key, "ssh-") && !strings.HasPrefix(o.key, "ecdsa-") {
		if kb, err := os.ReadFile(o.key); err == nil { // #nosec G703 -- a .pub file the user named with --key
			o.key = strings.TrimSpace(string(kb))
		}
	}

	host := &nodesetup.Host{DryRun: o.dryRun}
	opt := nodesetup.Options{User: o.user, Key: o.key, Sudoers: !o.noSudoers, SudoUser: os.Getenv("SUDO_USER")}
	steps := nodesetup.Plan(osi, opt)

	fmt.Printf("\nvirtdock-node %s on %s (%s)\n\n", version, osi.Name, osi.Arch)
	if o.key == "" {
		fmt.Println("No SSH key given (--key or --token): the virtdock user is created, but you add virtdock's key yourself.")
	}
	if !o.dryRun {
		fmt.Println("This will:")
		for _, s := range steps {
			fmt.Println("  -", s.Title)
		}
		if o.token != "" {
			fmt.Println("  - Add this machine to virtdock at", o.virtdock)
		}
		fmt.Println()
		if !o.yes && !ask("Go ahead?") {
			return 1, errors.New("nothing changed")
		}
		logf, err := os.OpenFile("/var/log/virtdock-node.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			defer func() { _ = logf.Close() }()
			_, _ = fmt.Fprintf(logf, "\n=== virtdock-node %s, %s ===\n", version, time.Now().Format(time.RFC3339))
			host.Log = logf
		}
	} else {
		fmt.Println("Dry run: checking what's done already, changing nothing. Some checks need root to be exact.")
	}
	fmt.Println()

	res := nodesetup.Execute(ctx, host, steps, o.dryRun, os.Stdout)

	facts := nodesetup.Gather(ctx, host, osi)
	facts.User, facts.Sudoers = o.user, !o.noSudoers
	facts.Hostname, _ = os.Hostname()
	facts.SSHPort = sshPort(ctx, host)
	if o.virtdock != "" {
		facts.Address, _ = nodesetup.LocalAddress(o.virtdock)
	}

	var en nodesetup.EnrollResult
	if o.token != "" {
		en.Tried = true
		switch {
		case o.dryRun:
		case blocking(res) != "":
			en.Err = fmt.Errorf("not added to virtdock, because %q failed", blocking(res))
		default:
			name := o.name
			if name == "" {
				name, _, _ = strings.Cut(facts.Hostname, ".")
			}
			fmt.Printf("Adding this machine to virtdock as %s... ", name)
			en.Node, en.Err = client.Enroll(ctx, nodesetup.Enrollment{
				Name: name, Address: facts.Address, Port: facts.SSHPort, User: o.user,
				HostKeys: nodesetup.HostKeys("/etc/ssh"), OS: osi.Name,
			})
			if en.Err != nil {
				fmt.Println("failed")
				fmt.Println("     ", en.Err)
			} else {
				fmt.Println("done")
			}
		}
	}

	report := nodesetup.Report(facts, res, en, o.dryRun, time.Now())
	path := o.report
	if path == "" {
		path = filepath.Join(reportDir(), "virtdock-node-setup.md")
	}
	if err := writeReport(path, report); err != nil {
		fmt.Fprintln(os.Stderr, "virtdock-node: writing the report:", err)
		fmt.Println(report)
	}

	fmt.Println()
	failed := nodesetup.Failures(res)
	switch {
	case o.dryRun:
		fmt.Println("Nothing was changed. Run `sudo virtdock-node setup` to do it.")
	case en.Tried && en.Err == nil:
		fmt.Printf("✓ %s is in virtdock: %s\n", en.Node.Name, en.Node.URL)
	case failed > 0:
		fmt.Printf("✗ %d step(s) failed.\n", failed)
	default:
		fmt.Println("✓ This machine is ready for virtdock.")
	}
	fmt.Printf("What was done and what's left to do: %s\n", path)
	if failed > 0 || en.Err != nil {
		return 1, nil
	}
	return 0, nil
}

// blocking is the first failed step virtdock can't do without.
func blocking(res []nodesetup.Result) string {
	for _, r := range res {
		switch r.Step.ID {
		case "packages", "services", "user", "ssh-key", "sshd":
			if r.Status == nodesetup.Failed {
				return r.Step.Title
			}
		}
	}
	return ""
}

// asRoot runs virtdock-node again with sudo.
func asRoot(o options) error {
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return errors.New("run this as root (setup installs packages and creates a user)")
	}
	if !o.yes && !ask("Setting up needs root. Run it with sudo?") {
		return errors.New("nothing changed. `virtdock-node check` shows what setup would do without root")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(sudo, append([]string{"sudo", self}, os.Args[1:]...), os.Environ()) // #nosec G204 G702 -- runs this same program again, with the arguments the user gave it
}

// sshPort is the port sshd listens on.
func sshPort(ctx context.Context, r nodesetup.Runner) int {
	if out, err := r.Query(ctx, "sshd", "-T"); err == nil {
		for l := range strings.SplitSeq(out, "\n") {
			if p, ok := strings.CutPrefix(l, "port "); ok {
				if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
					return n
				}
			}
		}
	}
	b, _ := os.ReadFile("/etc/ssh/sshd_config")
	return nodesetup.SSHPort(string(b))
}

// reportDir is the home directory of whoever ran sudo, else the current
// directory.
func reportDir() string {
	if u := os.Getenv("SUDO_USER"); u != "" {
		if pw, err := user.Lookup(u); err == nil {
			return pw.HomeDir
		}
	}
	if d, err := os.Getwd(); err == nil {
		return d
	}
	return os.TempDir()
}

// writeReport writes the report, owned by whoever ran sudo.
func writeReport(path, content string) error {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { // #nosec G306 G703 -- the path the user chose with --report; a report, no secrets
		return err
	}
	uid, err1 := strconv.Atoi(os.Getenv("SUDO_UID"))
	gid, err2 := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err1 == nil && err2 == nil && os.Geteuid() == 0 {
		_ = os.Chown(path, uid, gid)
	}
	return nil
}
