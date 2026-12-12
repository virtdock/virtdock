package hv

import (
	"strings"
	"testing"
)

const twoDisks = `<domain type='kvm'>
  <name>vm1</name>
  <devices>
    <disk type='file' device='disk'>
      <driver name='qemu' type='qcow2'/>
      <source file='/var/lib/libvirt/images/vm1.qcow2' index='2'>
        <seclabel model='dac' relabel='no'/>
      </source>
      <backingStore/>
      <target dev='vda' bus='virtio'/>
    </disk>
    <disk type='volume' device='disk'>
      <source pool='default' volume='data.qcow2'/>
      <target dev='vdb' bus='virtio'/>
    </disk>
    <disk type='file' device='cdrom'>
      <source file='/srv/iso/netboot.iso'/>
      <target dev='sda' bus='sata'/>
    </disk>
  </devices>
</domain>`

func TestRewriteDisks(t *testing.T) {
	out, changed, err := RewriteDisks(twoDisks, map[string]DiskMove{
		"vda": {Path: "/mnt/raspnas/vm1.qcow2"},
		"vdb": {Pool: "rpinas"},
	})
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	for _, want := range []string{
		`<source file='/mnt/raspnas/vm1.qcow2' index='2'>`,
		`<seclabel model='dac' relabel='no'/>`,
		`<source pool='rpinas' volume='data.qcow2'/>`,
		`<source file='/srv/iso/netboot.iso'/>`, // not named: untouched
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "/var/lib/libvirt/images/vm1.qcow2") {
		t.Error("old path still there")
	}
}

func TestRewriteDisksNothingToDo(t *testing.T) {
	out, changed, err := RewriteDisks(twoDisks, map[string]DiskMove{"vdz": {Path: "/x"}})
	if err != nil || changed || out != twoDisks {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if out, changed, _ := RewriteDisks(twoDisks, nil); changed || out != twoDisks {
		t.Fatal("nil moves changed the XML")
	}
}

func TestRewriteDisksEscapes(t *testing.T) {
	out, _, err := RewriteDisks(twoDisks, map[string]DiskMove{"vda": {Path: "/mnt/a&b/it's.qcow2"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `file='/mnt/a&amp;b/it&#39;s.qcow2'`) {
		t.Errorf("not escaped:\n%s", out)
	}
}
