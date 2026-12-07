package transport

import "testing"

func TestParseURI(t *testing.T) {
	cases := []struct {
		in   string
		want Spec
	}{
		{"local", Spec{Kind: "local"}},
		{"", Spec{Kind: "local"}},
		{"unix:///run/libvirt/virtqemud-sock", Spec{Kind: "local", Socket: "/run/libvirt/virtqemud-sock"}},
		{"ssh://root@hv1:2222", Spec{Kind: "ssh", Host: "hv1", Port: "2222", User: "root"}},
		{"my-alias", Spec{Kind: "ssh", Host: "my-alias"}},
		{"bob@hv2", Spec{Kind: "ssh", Host: "hv2", User: "bob"}},
		{"qemu+ssh://bob@hv3/system", Spec{Kind: "ssh", Host: "hv3", User: "bob"}},
		{"qemu+ssh://hv3/system?socket=/x.sock", Spec{Kind: "ssh", Host: "hv3", Socket: "/x.sock"}},
		{"tcp://10.0.0.5", Spec{Kind: "tcp", Host: "10.0.0.5", Port: "16509"}},
		{"qemu+tcp://lab:1234/system", Spec{Kind: "tcp", Host: "lab", Port: "1234"}},
		{"mock://demo", Spec{Kind: "mock", Host: "demo"}},
	}
	for _, c := range cases {
		got, err := ParseURI(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("%q: got %+v want %+v", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"ftp://x", "tcp://"} {
		if _, err := ParseURI(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestMigrationURI(t *testing.T) {
	cases := map[Endpoint]string{
		{Kind: "ssh", Host: "hv1", User: "root", Port: "22"}: "qemu+ssh://root@hv1/system",
		{Kind: "ssh", Host: "hv1", Port: "2222"}:             "qemu+ssh://hv1:2222/system",
		{Kind: "tcp", Host: "lab", Port: "16509"}:            "qemu+tcp://lab:16509/system",
	}
	for ep, want := range cases {
		got, err := ep.MigrationURI()
		if err != nil || got != want {
			t.Errorf("%+v: got %q, %v want %q", ep, got, err, want)
		}
	}
	if _, err := (Endpoint{Kind: "local"}).MigrationURI(); err == nil {
		t.Error("local endpoint should require an explicit migrationURI")
	}
}
