package virt

import (
	"strings"
	"testing"
)

func TestPoolXMLNFSVersion(t *testing.T) {
	base := PoolSpec{Name: "nas", Type: "netfs", Host: "192.168.1.30", SourcePath: "/volume1/virtdock", Path: "/mnt/nas"}

	x, err := PoolXML(base)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(x, "<protocol") {
		t.Errorf("no version requested, but got a protocol element:\n%s", x)
	}

	v3 := base
	v3.NFSVersion = "3"
	x, err = PoolXML(v3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(x, `<protocol ver="3"></protocol>`) {
		t.Errorf("expected NFSv3 protocol element:\n%s", x)
	}

	bad := base
	bad.NFSVersion = "2"
	if _, err := PoolXML(bad); err == nil {
		t.Error("NFS version 2 should be rejected")
	}

	cifs := base
	cifs.Format, cifs.NFSVersion = "cifs", "3"
	if _, err := PoolXML(cifs); err == nil {
		t.Error("an NFS version on a CIFS share should be rejected")
	}
}
