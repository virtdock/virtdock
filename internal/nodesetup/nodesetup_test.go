package nodesetup

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseOSRelease(t *testing.T) {
	for _, c := range []struct {
		file    string
		arch    string
		family  Family
		wantErr bool
	}{
		{"ID=ubuntu\nID_LIKE=debian\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\nVERSION_ID=\"24.04\"", "amd64", Debian, false},
		{"ID=debian\nVERSION_ID=\"12\"", "arm64", Debian, false},
		{"ID=linuxmint\nID_LIKE=\"ubuntu debian\"", "amd64", Debian, false},
		{"ID=fedora\nVERSION_ID=43", "amd64", Fedora, false},
		{"ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"", "amd64", RHEL, false},
		{"ID=almalinux\nID_LIKE=\"rhel centos fedora\"", "arm64", RHEL, false},
		{"ID=arch", "amd64", Arch, false},
		{"NAME=\"CachyOS Linux\"\nPRETTY_NAME=\"CachyOS\"\nID=cachyos\nID_LIKE=arch", "amd64", Arch, false},
		{"ID=manjaro\nID_LIKE=arch", "arm64", Arch, false},
		{"ID=gentoo", "amd64", "", true},
		{"ID=debian", "riscv64", Debian, true},
	} {
		o, err := ParseOSRelease(c.file, c.arch)
		if (err != nil) != c.wantErr || o.Family != c.family {
			t.Errorf("%q: %+v, %v", c.file, o, err)
		}
	}
	o, _ := ParseOSRelease("ID=fedora\nPRETTY_NAME=\"Fedora Linux 43 (Server Edition)\"", "amd64")
	if o.Name != "Fedora Linux 43 (Server Edition)" || !o.Modular() {
		t.Errorf("%+v", o)
	}
	req, opt := OS{Family: Debian, Arch: "arm64"}.Packages()
	if !slices.Contains(req, "qemu-system-arm") || !slices.Contains(opt, "qemu-efi-aarch64") {
		t.Errorf("arm64 packages: %v %v", req, opt)
	}
}

// fakeHost answers commands from a table and records what was run.
type fakeHost struct {
	answers map[string]string // command -> output; missing = fails
	files   map[string]string
	ran     []string
	fail    map[string]bool // Run fails for commands starting with these
}

func (f *fakeHost) Query(_ context.Context, args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	if out, ok := f.answers[cmd]; ok {
		return out, nil
	}
	return "", errors.New("exit status 1")
}

func (f *fakeHost) Run(_ context.Context, args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	f.ran = append(f.ran, cmd)
	for p := range f.fail {
		if strings.HasPrefix(cmd, p) {
			return "E: Unable to locate package", errors.New("exit status 100")
		}
	}
	return "", nil
}

func (f *fakeHost) ReadFile(path string) ([]byte, error) {
	if c, ok := f.files[path]; ok {
		return []byte(c), nil
	}
	return nil, fs.ErrNotExist
}

func (f *fakeHost) WriteFile(path string, data []byte, _ fs.FileMode) error {
	f.files[path] = string(data)
	f.ran = append(f.ran, "write "+path)
	return nil
}

func (f *fakeHost) Exists(path string) bool { _, ok := f.files[path]; return ok }

func (f *fakeHost) ranAny(prefix string) bool {
	return slices.ContainsFunc(f.ran, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample virtdock"

func newFake() *fakeHost {
	return &fakeHost{answers: map[string]string{"getent group systemd-journal": "systemd-journal:x:190:"}, files: map[string]string{}, fail: map[string]bool{}}
}

func TestFreshDebianMachine(t *testing.T) {
	o, _ := ParseOSRelease("ID=debian\nPRETTY_NAME=\"Debian GNU/Linux 13\"", "amd64")
	f := newFake()
	f.fail["env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends virtiofsd"] = true
	steps := Plan(o, Options{User: "virtdock", Key: testKey, Sudoers: true, SudoUser: "roger"})
	res := Execute(context.Background(), f, steps, false, io.Discard)

	byID := map[string]Result{}
	for _, r := range res {
		byID[r.Step.ID] = r
	}
	if r := byID["packages"]; r.Status != Partly || !strings.Contains(errText(r.Err), "virtiofsd") {
		t.Errorf("packages: %s %v", r.Status, r.Err)
	}
	for _, want := range []string{
		"apt-get update",
		"env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends qemu-system-x86 qemu-utils libvirt-daemon-system",
		"systemctl enable --now libvirtd",
		"virsh -c qemu:///system net-define /tmp/virtdock-default-network.xml",
		"virsh -c qemu:///system net-autostart default",
		"virsh -c qemu:///system pool-define-as default dir --target /var/lib/libvirt/images",
		"useradd --create-home --shell /bin/bash --groups libvirt,systemd-journal virtdock",
		"visudo -cf /etc/sudoers.d/.virtdock.new",
		"mv -f /etc/sudoers.d/.virtdock.new /etc/sudoers.d/virtdock",
		"usermod -aG libvirt roger",
	} {
		if !f.ranAny(want) {
			t.Errorf("didn't run %q; ran:\n%s", want, strings.Join(f.ran, "\n"))
		}
	}
	if f.ranAny("systemctl enable --now virtqemud") {
		t.Error("Debian has one libvirtd, not modular daemons")
	}
	if !strings.Contains(f.files["/etc/sudoers.d/.virtdock.new"], "virtdock ALL=(root) NOPASSWD: /usr/bin/firewall-cmd, /usr/bin/systemctl reboot, /usr/bin/systemctl poweroff") {
		t.Errorf("sudoers: %q", f.files["/etc/sudoers.d/.virtdock.new"])
	}
	// The user doesn't exist in the fake, so the key step can't find its home.
	if r := byID["ssh-key"]; r.Status != Failed {
		t.Errorf("ssh-key without a home: %s", r.Status)
	}
	if r := byID["verify"]; r.Status != NeedsYou {
		t.Errorf("verify without /dev/kvm: %s %v", r.Status, r.Err)
	}
}

func TestArchMachine(t *testing.T) {
	o, _ := ParseOSRelease("ID=cachyos\nID_LIKE=arch", "amd64")
	if o.Modular() {
		t.Error("Arch runs one libvirtd")
	}
	f := newFake()
	f.answers["pacman -Qq qemu-system-x86"] = "qemu-system-x86"
	f.answers["pacman -Qq libvirt"] = "libvirt"
	// A stale package database: the first try fails, then a full upgrade.
	f.fail["pacman -S --needed --noconfirm qemu-img"] = true
	f.fail["pacman -S --needed --noconfirm swtpm"] = true
	f.fail["pacman -Syu --needed --noconfirm swtpm"] = true
	res := Execute(context.Background(), f, Plan(o, Options{User: "virtdock"}), false, io.Discard)
	if !f.ranAny("pacman -Syu --needed --noconfirm qemu-img dnsmasq iptables-nft nfs-utils") {
		t.Errorf("no full upgrade after a failed install; ran:\n%s", strings.Join(f.ran, "\n"))
	}
	if f.ranAny("pacman -Sy ") || f.ranAny("pacman -S --needed --noconfirm qemu-system-x86") {
		t.Errorf("partial upgrade or reinstall; ran:\n%s", strings.Join(f.ran, "\n"))
	}
	if res[0].Status != Partly || !strings.Contains(errText(res[0].Err), "swtpm") {
		t.Errorf("packages: %s %v", res[0].Status, res[0].Err)
	}
	for _, want := range []string{"systemctl enable --now libvirtd", "pacman -S --needed --noconfirm openssh", "systemctl enable --now sshd"} {
		if !f.ranAny(want) {
			t.Errorf("didn't run %q", want)
		}
	}
}

func TestSetUpMachineIsLeftAlone(t *testing.T) {
	o, _ := ParseOSRelease("ID=fedora", "amd64")
	f := newFake()
	f.answers["id -nG virtdock"] = "virtdock libvirt systemd-journal"
	f.answers["id virtdock"] = "uid=1001(virtdock)"
	f.answers["getent passwd virtdock"] = "virtdock:x:1001:1001::/home/virtdock:/bin/bash"
	f.files["/home/virtdock/.ssh/authorized_keys"] = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample other-comment\n"
	f.files["/dev/kvm"] = ""
	req, opt := o.Packages()
	for _, p := range append(req, opt...) {
		f.answers[strings.Join(o.installedCmd(p), " ")] = p + "-1.0"
	}
	for _, d := range modularDrivers {
		for _, s := range []string{"d.socket", "d-ro.socket", "d-admin.socket"} {
			f.answers["systemctl is-enabled virt"+d+s] = "enabled"
		}
	}
	f.answers["systemctl is-enabled virtqemud.service"] = "enabled"
	f.answers["virsh -c qemu:///system net-info default"] = "Name: default\nActive: yes\nAutostart: yes\n"
	f.answers["virsh -c qemu:///system pool-info default"] = "Name: default\nState: running\nAutostart: yes\n"
	f.answers["systemctl is-active sshd"] = "active"
	f.answers["getenforce"] = "Enforcing"
	f.answers["getsebool virt_use_nfs"] = "virt_use_nfs --> off"
	f.answers["runuser -u virtdock -- virsh -c qemu:///system list --all"] = " Id   Name   State\n"

	res := Execute(context.Background(), f, Plan(o, Options{User: "virtdock", Key: testKey}), false, io.Discard)
	for _, r := range res {
		want := Already
		switch r.Step.ID {
		case "selinux":
			want = Done
		case "verify":
			want = Done
		}
		if r.Status != want {
			t.Errorf("%s: %s (%v), want %s", r.Step.ID, r.Status, r.Err, want)
		}
	}
	if len(f.ran) != 1 || f.ran[0] != "setsebool -P virt_use_nfs on" {
		t.Errorf("changed things on a set-up machine: %v", f.ran)
	}
}

func TestKeyIsAppended(t *testing.T) {
	f := newFake()
	f.answers["getent passwd virtdock"] = "virtdock:x:1001:1001::/home/virtdock:/bin/bash"
	f.files["/home/virtdock/.ssh/authorized_keys"] = "ssh-ed25519 AAAAother laptop"
	s := keyStep(Options{User: "virtdock", Key: testKey})
	if done, _ := s.Check(context.Background(), f); done {
		t.Fatal("key reported present")
	}
	if err := s.Apply(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	if got := f.files["/home/virtdock/.ssh/authorized_keys"]; got != "ssh-ed25519 AAAAother laptop\n"+testKey+"\n" {
		t.Errorf("authorized_keys:\n%s", got)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	o, _ := ParseOSRelease("ID=ubuntu\nID_LIKE=debian", "amd64")
	f := newFake()
	res := Execute(context.Background(), f, Plan(o, Options{User: "virtdock", Key: testKey, Sudoers: true}), true, io.Discard)
	if len(f.ran) != 0 {
		t.Errorf("a dry run ran %v", f.ran)
	}
	for _, r := range res {
		if r.Status != WouldDo && r.Step.ID != "selinux" { // no SELinux: nothing to do
			t.Errorf("%s: %s", r.Step.ID, r.Status)
		}
	}
}

func TestReport(t *testing.T) {
	o, _ := ParseOSRelease("ID=debian\nPRETTY_NAME=\"Debian 13\"", "amd64")
	f := Facts{Hostname: "hv3", OS: o, User: "virtdock", Address: "192.0.2.10", SSHPort: 2222, FreeBytes: 20 << 30}
	res := []Result{
		{Step: Step{ID: "packages", Title: "Install"}, Status: Partly, Err: errors.New("partly: these optional packages aren't available here: virtiofsd")},
		{Step: Step{ID: "user", Title: "Create the user"}, Status: Failed, Err: errors.New("useradd: exit status 9\nuseradd: user exists")},
	}
	r := Report(f, res, EnrollResult{Tried: true, Err: errors.New("this setup command has expired")}, false, time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	for _, want := range []string{
		"# virtdock node setup: hv3",
		"| Create the user | **failed** |",
		"| Add this node to virtdock | **failed** |",
		"these optional packages aren't available here: virtiofsd",
		"useradd: user exists",
		"address `ssh://virtdock@192.0.2.10:2222`",
		"Turn on hardware virtualization",
		"bridge to the LAN",
		"sudo apt install -y firewalld",
		"20 GB free",
		"no_root_squash",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("report misses %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "partly:") {
		t.Errorf("internal marker in the report:\n%s", r)
	}
}

func TestHasLANBridge(t *testing.T) {
	libvirtOnly := "4: virbr0: <NO-CARRIER,BROADCAST> mtu 1500\n5: docker0: <BROADCAST> mtu 1500\n6: br-1a2b3c: <BROADCAST>\n"
	if hasLANBridge(libvirtOnly) {
		t.Error("libvirt's and Docker's bridges aren't a LAN bridge")
	}
	if !hasLANBridge(libvirtOnly + "7: br0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500\n") {
		t.Error("br0 not found")
	}
}

func TestSSHPort(t *testing.T) {
	if p := SSHPort("# Port 2200\nPort 2222\n"); p != 2222 {
		t.Errorf("port %d", p)
	}
	if p := SSHPort(""); p != 22 {
		t.Errorf("default port %d", p)
	}
}

func TestClient(t *testing.T) {
	var got Enrollment
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/node-setup/key":
			if r.URL.Query().Get("token") != "T" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"this setup command has expired"}`))
				return
			}
			_, _ = w.Write([]byte(testKey + "\n"))
		case "/api/node-setup/enroll":
			if r.Header.Get("X-Requested-With") == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"n1","name":"hv3","uri":"ssh://virtdock@192.0.2.10","url":"https://v/nodes/n1"}`))
		}
	}))
	defer srv.Close()
	pin := PinOf(srv.Certificate())
	c := &Client{Base: srv.URL, Token: "T", Pin: pin}
	key, err := c.Key(context.Background())
	if err != nil || key != testKey {
		t.Fatalf("key %q %v", key, err)
	}
	n, err := c.Enroll(context.Background(), Enrollment{Name: "hv3", Port: 22, User: "virtdock", HostKeys: []string{"ssh-ed25519 AAAA"}})
	if err != nil || n.ID != "n1" || got.Token != "T" || got.Name != "hv3" {
		t.Fatalf("enroll %+v %v (sent %+v)", n, err, got)
	}

	if _, err := (&Client{Base: srv.URL, Token: "old", Pin: pin}).Key(context.Background()); err == nil || err.Error() != "this setup command has expired" {
		t.Errorf("expired code: %v", err)
	}
	// Another certificate than the pinned one: someone in between.
	key2, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key2.PublicKey, key2)
	other, _ := x509.ParseCertificate(der)
	if _, err := (&Client{Base: srv.URL, Token: "T", Pin: PinOf(other)}).Key(context.Background()); err == nil || !strings.Contains(err.Error(), "isn't the one in the setup command") {
		t.Errorf("wrong certificate accepted: %v", err)
	}
	// No pin: the test server's certificate isn't trusted.
	if _, err := (&Client{Base: srv.URL, Token: "T"}).Key(context.Background()); err == nil {
		t.Error("an untrusted certificate was accepted without a pin")
	}
}
