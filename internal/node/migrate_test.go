package node

import "testing"

func TestValidateDestURI(t *testing.T) {
	ok := map[string]string{
		"qemu+ssh://root@192.0.2.16/system":               "192.0.2.16",
		"qemu+ssh://root@host.lan:2222/system?keyfile=/k": "host.lan",
		"qemu+tls://host.example/system":                  "host.example",
		"qemu+tcp://[2001:db8::1]:16509/system":           "2001:db8::1",
		"mock://beta":                                     "beta",
	}
	for in, want := range ok {
		got, err := ValidateDestURI(in)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"",
		"host",
		"qemu+ssh://root@host",               // no /system
		"qemu+ext:///system?command=/bin/sh", // runs a program
		"qemu+ssh://host/system?command=/tmp/evil", // ditto
		"qemu+ssh://host/system?netcat=/tmp/evil",
		"http://host/system",
		"qemu:///system", // no host: would migrate to itself
	} {
		if _, err := ValidateDestURI(in); err == nil {
			t.Errorf("%q: expected an error", in)
		}
	}
}
