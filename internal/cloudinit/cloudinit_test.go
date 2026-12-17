package cloudinit

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/ssh"
)

// Vectors from https://www.akkadia.org/drepper/SHA-crypt.txt.
func TestSHA512Crypt(t *testing.T) {
	for _, c := range []struct {
		pw, salt string
		rounds   int
		explicit bool
		want     string
	}{
		{"Hello world!", "saltstring", 5000, false, "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"Hello world!", "saltstringsaltstring", 10000, true, "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
		{"This is just a test", "toolongsaltstring", 5000, true, "$6$rounds=5000$toolongsaltstrin$lQ8jolhgVRVhY4b5pZKaysCLi0QBxGoNeKQzQ3glMhwllF7oGDZxUhx1yxdYcz/e1JSbq3y6JMxxl8audkUEm0"},
		{"we have a short salt string but not a short password", "short", 77777, true, "$6$rounds=77777$short$WuQyW2YR.hBNpjjRhpYD/ifIw05xdfeEyQoMxIXbkvr0gge1a1x3yRULJ5CCaUeOxFmtlcGZelFl5CxtgfiAc0"},
	} {
		if got := sha512Crypt(c.pw, c.salt, c.rounds, c.explicit); got != c.want {
			t.Errorf("sha512Crypt(%q, %q)\n got %s\nwant %s", c.pw, c.salt, got, c.want)
		}
	}
	h, err := HashPassword("secret password")
	if err != nil || !strings.HasPrefix(h, "$6$") || len(h) != 3+16+1+86 {
		t.Fatalf("HashPassword: %q, %v", h, err)
	}
	salt := strings.Split(h, "$")[2]
	if sha512Crypt("secret password", salt, 5000, false) != h {
		t.Error("HashPassword doesn't verify")
	}
}

func TestValidateUserData(t *testing.T) {
	for _, c := range []struct {
		name, text string
		kind       Kind
		valid      bool
		want       []string // substrings of issues, "line:message"
	}{
		{"ok", "#cloud-config\nhostname: web\npackages: [nginx]\nssh_pwauth: yes\nusers:\n  - default\n  - name: a\n    ssh_authorized_keys: [ssh-ed25519 AAAA x]\n", KindCloudConfig, true, nil},
		{"empty", "  \n", KindEmpty, true, nil},
		{"typo at top", "#cloud-config\npackage: [nginx]\nssh_authorized_keys: [k]\n", KindCloudConfig, false, []string{`2:Unknown key "package"`, `2:Did you mean "packages"`}},
		{"nested typo", "#cloud-config\nusers:\n  - name: a\n    shel: /bin/sh\n    passwd: x\n", KindCloudConfig, false, []string{`4:users.0: unknown key "shel". Did you mean "shell"?`}},
		{"yaml 1.1 octal", "#cloud-config\nwrite_files:\n  - path: /x\n    permissions: 0644\nssh_authorized_keys: [k]\n", KindCloudConfig, false, []string{"4:write_files.0.permissions: must be text, not a number (put the mode in quotes"}},
		{"bool as text", "#cloud-config\npackage_upgrade: \"yes\"\nssh_authorized_keys: [k]\n", KindCloudConfig, false, []string{"2:package_upgrade: must be true or false, not text"}},
		{"tab", "#cloud-config\nruncmd:\n\t- ls\n", KindCloudConfig, false, []string{"3:Not valid YAML", "3:tabs"}},
		{"no header", "hostname: a\nssh_authorized_keys: [k]\n", KindCloudConfig, false, []string{"1:Add #cloud-config as the first line"}},
		{"bad header", "# cloud-config\nhostname: a\nssh_authorized_keys: [k]\n", KindCloudConfig, false, []string{"1:The first line must be exactly #cloud-config"}},
		{"script", "#!/bin/sh\necho hi\n", KindScript, true, []string{"1:A script"}},
		{"talos", "version: v1alpha1\nmachine:\n  type: worker\ncluster:\n  id: x\n", KindTalos, true, []string{"0:A Talos machine config"}},
		{"talos bad type", "version: v1alpha1\nmachine:\n  type: master\ncluster: {}\n", KindTalos, false, []string{`3:machine.type is "master"`}},
		{"no login", "#cloud-config\nhostname: a\n", KindCloudConfig, true, []string{"0:No SSH key or password"}},
		{"duplicate", "#cloud-config\nhostname: a\nhostname: b\nssh_authorized_keys: [k]\n", KindCloudConfig, true, []string{`3:"hostname" appears twice`}},
		{"deprecated", "#cloud-config\napt_update: true\nssh_authorized_keys: [k]\n", KindCloudConfig, true, []string{"2:apt_update is deprecated"}},
		{"list", "#cloud-config\n- a\n", KindCloudConfig, false, []string{"2:must be a set of key: value settings"}},
		{"unknown", "just some text\n", KindUnknown, false, []string{"1:cloud-init doesn't recognise this"}},
		{"merge keys", "#cloud-config\nx: &k {ssh_authorized_keys: [k]}\n", KindCloudConfig, false, []string{`2:Unknown key "x"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := ValidateUserData(c.text)
			if r.Kind != c.kind || r.Valid != c.valid {
				t.Errorf("kind %s valid %v, want %s %v: %+v", r.Kind, r.Valid, c.kind, c.valid, r.Issues)
			}
			for _, w := range c.want {
				line, msg, _ := strings.Cut(w, ":")
				found := false
				for _, is := range r.Issues {
					if strconv.Itoa(is.Line) == line && strings.Contains(is.Message, msg) {
						found = true
					}
				}
				if !found {
					t.Errorf("no issue %q in %+v", w, r.Issues)
				}
			}
			if c.want == nil && len(r.Issues) > 0 && c.kind != KindEmpty {
				t.Errorf("unexpected issues: %+v", r.Issues)
			}
		})
	}
}

func TestValidateNetworkConfig(t *testing.T) {
	ok := ValidateNetworkConfig("version: 2\nethernets:\n  eth0:\n    dhcp4: yes\n")
	if !ok.Valid || ok.Kind != KindNetworkV2 || len(ok.Issues) != 0 {
		t.Errorf("dhcp: %+v", ok)
	}
	wrapped := ValidateNetworkConfig("network:\n  version: 2\n  ethernets:\n    eth0:\n      adresses: [10.0.0.2/24]\n")
	if len(wrapped.Issues) != 1 || wrapped.Issues[0].Line != 5 || !strings.Contains(wrapped.Issues[0].Message, `Did you mean "addresses"`) {
		t.Errorf("typo: %+v", wrapped)
	}
	bad := ValidateNetworkConfig("version: 2\nethernets:\n  eth0:\n    dhcp4: maybe\n")
	if bad.Valid {
		t.Errorf("dhcp4: maybe passed: %+v", bad)
	}
	nov := ValidateNetworkConfig("ethernets: {}\n")
	if nov.Valid || !strings.Contains(nov.Issues[0].Message, "version: 2") {
		t.Errorf("no version: %+v", nov)
	}
	if r := ValidateNetworkConfig(""); !r.Valid || r.Kind != KindEmpty {
		t.Errorf("empty: %+v", r)
	}
}

func TestSimpleRender(t *testing.T) {
	s := Simple{
		Hostname: "web-01", User: "roger", SSHKeys: []string{testKey(t)},
		Password: "correct horse", SSHPassword: true, Timezone: "Europe/Oslo", Packages: []string{"nginx", "yes"},
		Upgrade: true, GuestAgent: true, Commands: []string{"echo 'hi: there' > /tmp/x"},
		Network: &StaticNetwork{Address: "192.168.1.50/24", Gateway: "192.168.1.1", DNS: []string{"1.1.1.1"}, MAC: "52:54:00:AA:bb:cc"},
	}
	ud, nc, err := s.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ud, "correct horse") {
		t.Error("the password is in the user-data")
	}
	for _, want := range []string{"#cloud-config\n", "hostname: web-01", "- name: roger", "hashed_passwd: $6$", "ssh_pwauth: true", "timezone: Europe/Oslo", "- qemu-guest-agent", `- "yes"`, "package_upgrade: true", "systemctl start qemu-guest-agent"} {
		if !strings.Contains(ud, want) {
			t.Errorf("user-data lacks %q:\n%s", want, ud)
		}
	}
	if r := ValidateUserData(ud); !r.Valid || len(r.Issues) != 0 {
		t.Errorf("rendered user-data doesn't validate: %+v\n%s", r.Issues, ud)
	}
	if !strings.Contains(nc, "macaddress: 52:54:00:aa:bb:cc") || !strings.Contains(nc, "via: 192.168.1.1") {
		t.Errorf("network-config:\n%s", nc)
	}
	if r := ValidateNetworkConfig(nc); !r.Valid || len(r.Issues) != 0 {
		t.Errorf("rendered network-config doesn't validate: %+v\n%s", r.Issues, nc)
	}
}

func TestSimpleCheck(t *testing.T) {
	errs := Simple{
		Hostname: "bad_host", User: "Root", SSHKeys: []string{"-----BEGIN OPENSSH PRIVATE KEY-----"}, Password: "short",
		Timezone: "Europe Oslo", Packages: []string{"ng inx"},
		Network: &StaticNetwork{Address: "192.168.1.50", Gateway: "10.0.0.1", DNS: []string{"dns.google"}},
	}.Check()
	fields := map[string]string{}
	for _, e := range errs {
		fields[e.Field] += e.Message + ";"
	}
	for _, f := range []string{"hostname", "user", "sshKeys", "password", "timezone", "packages", "network.address", "network.dns"} {
		if fields[f] == "" {
			t.Errorf("no error for %s: %v", f, errs)
		}
	}
	if !strings.Contains(fields["sshKeys"], "private key") {
		t.Errorf("sshKeys: %s", fields["sshKeys"])
	}
	if errs := (Simple{User: "a"}).Check(); len(errs) != 1 || !strings.Contains(errs[0].Message, "SSH key or a password") {
		t.Errorf("no login: %v", errs)
	}
	if errs := (Simple{User: "a", Password: "longenough", Network: &StaticNetwork{Address: "10.0.0.5/24", Gateway: "10.0.1.1"}}).Check(); len(errs) != 1 || errs[0].Field != "network.gateway" {
		t.Errorf("gateway outside: %v", errs)
	}
}

func TestPrepare(t *testing.T) {
	f, err := Spec{Mode: "custom", UserData: "#cloud-config\nssh_authorized_keys: [k]\n"}.Prepare("my_vm.1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.MetaData, "local-hostname: my-vm-1\n") || !strings.Contains(f.MetaData, "instance-id: ") {
		t.Errorf("meta-data: %q", f.MetaData)
	}
	_, err = Spec{Mode: "custom", UserData: "#cloud-config\npackage: [x]\n"}.Prepare("a")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("invalid custom: %v", err)
	}
	_, err = Spec{Mode: "simple", Simple: &Simple{}}.Prepare("a")
	if err == nil || !strings.Contains(err.Error(), "user") {
		t.Errorf("invalid simple: %v", err)
	}
}

// TestSeedISO reads the image back the way a reader would: volume
// descriptors, the Joliet root directory, then each file.
func TestSeedISO(t *testing.T) {
	files := Files{MetaData: "instance-id: x\n", UserData: "#cloud-config\n" + strings.Repeat("# padding\n", 400), NetworkConfig: "version: 2\n"}
	img, err := files.Seed()
	if err != nil {
		t.Fatal(err)
	}
	if len(img)%sector != 0 {
		t.Fatalf("size %d", len(img))
	}
	pvd := img[16*sector:]
	if pvd[0] != 1 || string(pvd[1:6]) != "CD001" || strings.TrimRight(string(pvd[40:72]), " ") != "cidata" {
		t.Fatalf("primary descriptor: %q", pvd[:72])
	}
	if binary.LittleEndian.Uint32(pvd[80:]) != uint32(len(img)/sector) {
		t.Error("volume size")
	}
	svd := img[17*sector:]
	if svd[0] != 2 || string(svd[88:91]) != "%/E" || decodeUCS2(svd[40:72]) != "cidata" {
		t.Fatalf("Joliet descriptor")
	}
	if img[18*sector] != 255 {
		t.Error("terminator")
	}
	got := map[string]string{}
	for _, tree := range []struct {
		vd     []byte
		joliet bool
	}{{pvd, false}, {svd, true}} {
		root := binary.LittleEndian.Uint32(tree.vd[156+2:])
		dir := img[int(root)*sector : int(root+1)*sector]
		for off := 0; off < len(dir) && dir[off] != 0; off += int(dir[off]) {
			r := dir[off:]
			name := r[33 : 33+int(r[32])]
			if len(name) == 1 && name[0] <= 1 {
				continue
			}
			loc, size := binary.LittleEndian.Uint32(r[2:]), binary.LittleEndian.Uint32(r[10:])
			if binary.BigEndian.Uint32(r[6:]) != loc || binary.BigEndian.Uint32(r[14:]) != size {
				t.Error("both-endian fields differ")
			}
			n := string(name)
			if tree.joliet {
				n = decodeUCS2(name)
			}
			got[n] = string(img[int(loc)*sector : int(loc)*sector+int(size)])
		}
	}
	want := map[string]string{
		"meta-data": files.MetaData, "user-data": files.UserData, "network-config": files.NetworkConfig,
		"META_DATA.;1": files.MetaData, "USER_DATA.;1": files.UserData, "NETWORK_CONFIG.;1": files.NetworkConfig,
	}
	for n, w := range want {
		if got[n] != w {
			t.Errorf("%s: got %d bytes, want %d", n, len(got[n]), len(w))
		}
	}
	if !bytes.Equal(img[:16*sector], make([]byte, 16*sector)) {
		t.Error("system area isn't empty")
	}
	img2, _ := buildISO("cidata", []isoFile{{"user-data", nil}}, time.Unix(0, 0))
	if len(img2) != 25*sector {
		t.Errorf("empty file: %d sectors", len(img2)/sector)
	}
}

func decodeUCS2(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), " \x00")
}

func testKey(t *testing.T) string {
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " me@host"
}
