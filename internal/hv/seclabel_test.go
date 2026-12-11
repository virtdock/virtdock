package hv

import (
	"slices"
	"strings"
	"testing"
)

func TestSecModels(t *testing.T) {
	caps := `<capabilities><host><cpu/>
  <secmodel><model>selinux</model><doi>0</doi></secmodel>
  <secmodel><model>dac</model><doi>0</doi></secmodel>
</host></capabilities>`
	got, err := SecModels(caps)
	if err != nil || !slices.Equal(got, []string{"selinux", "dac"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, _ := SecModels(`<capabilities><host><secmodel><model>none</model></secmodel></host></capabilities>`); len(got) != 0 {
		t.Fatalf("none should be ignored: %v", got)
	}
}

func TestStripSecLabels(t *testing.T) {
	dom := `<domain type='kvm' id='3'>
  <name>test</name>
  <devices>
    <disk type='file' device='disk'>
      <source file='/mnt/nas/test.qcow2'>
        <seclabel model='apparmor' relabel='no'/>
      </source>
    </disk>
  </devices>
  <seclabel type='dynamic' model='apparmor' relabel='yes'>
    <label>libvirt-1234</label>
    <imagelabel>libvirt-1234</imagelabel>
  </seclabel>
  <seclabel type='dynamic' model='dac' relabel='yes'>
    <label>+64055:+994</label>
  </seclabel>
</domain>`
	out, changed, err := StripSecLabels(dom, []string{"selinux", "dac"})
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if strings.Contains(out, "apparmor") {
		t.Errorf("apparmor labels left:\n%s", out)
	}
	if !strings.Contains(out, "model='dac'") || !strings.Contains(out, "<source file='/mnt/nas/test.qcow2'>") || !strings.Contains(out, "<name>test</name>") {
		t.Errorf("removed too much:\n%s", out)
	}
	// Same drivers on both sides: untouched.
	if out, changed, _ := StripSecLabels(dom, []string{"apparmor", "dac"}); changed || out != dom {
		t.Error("nothing should change when the target has the drivers")
	}
}
