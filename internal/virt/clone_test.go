package virt

import (
	"strings"
	"testing"
)

const cloneSrcXML = `<domain type="kvm">
  <name>src</name>
  <uuid>8f1c1a52-6b1e-4c37-9a1f-0c8d6c1e1a01</uuid>
  <title>Source VM</title>
  <description>keep me</description>
  <memory unit="KiB">1048576</memory>
  <vcpu>2</vcpu>
  <os>
    <type arch="x86_64" machine="q35">hvm</type>
    <loader readonly="yes" type="pflash">/usr/share/OVMF/OVMF_CODE.fd</loader>
    <nvram template="/usr/share/OVMF/OVMF_VARS.fd">/var/lib/libvirt/qemu/nvram/src_VARS.fd</nvram>
  </os>
  <devices>
    <disk type="file" device="disk">
      <driver name="qemu" type="qcow2"/>
      <source file="/pool/src.qcow2"/>
      <backingStore type="file"><format type="qcow2"/><source file="/pool/base.qcow2"/></backingStore>
      <target dev="vda" bus="virtio"/>
      <boot order="1"/>
    </disk>
    <disk type="file" device="cdrom">
      <driver name="qemu" type="raw"/>
      <source file="/iso/debian.iso"/>
      <target dev="sda" bus="sata"/>
      <readonly/>
    </disk>
    <interface type="network">
      <mac address="52:54:00:aa:bb:01"/>
      <source network="default"/>
      <target dev="vnet3"/>
      <model type="virtio"/>
    </interface>
    <interface type="network">
      <mac address="52:54:00:aa:bb:02"/>
      <source network="lan"/>
      <model type="virtio"/>
    </interface>
    <graphics type="vnc" port="5901" autoport="no" websocket="5701" listen="127.0.0.1"/>
    <hostdev mode="subsystem" type="pci" managed="yes">
      <source><address domain="0x0000" bus="0x01" slot="0x00" function="0x0"/></source>
    </hostdev>
  </devices>
</domain>`

func cloneSrc(t *testing.T) *ClonePlan {
	t.Helper()
	d, err := ParseDomain(cloneSrcXML)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := CloneDomain(d, CloneRequest{
		Name:  "dst",
		Title: "T",
		Disks: []CloneDisk{{Target: "vda", Pool: "p", Name: "dst.qcow2", SizeBytes: 10 << 30, Format: "qcow2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &plan
}

func TestCloneDomain(t *testing.T) {
	plan := cloneSrc(t)
	d, err := ParseDomain(plan.XML)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "dst" || d.UUID != "" || d.Title != "T" || d.Description != "keep me" {
		t.Errorf("identity: name %q uuid %q title %q desc %q", d.Name, d.UUID, d.Title, d.Description)
	}
	for i, nic := range d.Devices.Interfaces {
		if nic.MAC != nil || nic.Target != nil {
			t.Errorf("interface %d keeps MAC %v or target %v", i, nic.MAC, nic.Target)
		}
	}
	if len(d.Devices.Interfaces) != 2 {
		t.Errorf("interfaces: %d", len(d.Devices.Interfaces))
	}
	vnc := d.Devices.Graphics[0].VNC
	if vnc.AutoPort != "yes" || vnc.Port > 0 || vnc.WebSocket != -1 || vnc.Listen != "127.0.0.1" {
		t.Errorf("vnc: %+v", vnc)
	}
	nv := d.OS.NVRam
	if nv == nil || nv.NVRam != "" || nv.Template != "/usr/share/OVMF/OVMF_VARS.fd" {
		t.Errorf("nvram: %+v", nv)
	}
	disk := d.Devices.Disks[0]
	if disk.Source == nil || disk.Source.Volume == nil || disk.Source.Volume.Pool != "p" || disk.Source.Volume.Volume != "dst.qcow2" {
		t.Errorf("disk source: %+v", disk.Source)
	}
	if disk.BackingStore != nil || disk.Driver.Type != "qcow2" || disk.Boot == nil || disk.Boot.Order != 1 {
		t.Errorf("disk: backing %v driver %+v boot %v", disk.BackingStore, disk.Driver, disk.Boot)
	}
	if cd := d.Devices.Disks[1]; cd.Source == nil || cd.Source.File == nil || cd.Source.File.File != "/iso/debian.iso" {
		t.Errorf("cdrom changed: %+v", cd.Source)
	}
	if len(d.Devices.Hostdevs) != 0 {
		t.Errorf("hostdevs kept: %d", len(d.Devices.Hostdevs))
	}
	if plan.Hostdevs != 1 || plan.Title != "Source VM" {
		t.Errorf("plan hostdevs %d title %q", plan.Hostdevs, plan.Title)
	}
	if len(plan.Volumes) != 1 || plan.Volumes[0].Pool != "p" || plan.Volumes[0].Name != "dst.qcow2" || !strings.Contains(plan.Volumes[0].XML, "qcow2") {
		t.Errorf("volumes: %+v", plan.Volumes)
	}
}

func TestCloneNVRamWithoutTemplate(t *testing.T) {
	d, _ := ParseDomain(strings.Replace(cloneSrcXML, ` template="/usr/share/OVMF/OVMF_VARS.fd"`, "", 1))
	plan, err := CloneDomain(d, CloneRequest{Name: "dst", Disks: []CloneDisk{{Target: "vda", Pool: "p", Name: "v", SizeBytes: 1, Format: "qcow2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plan.XML, "src_VARS") || strings.Contains(plan.XML, "<nvram") {
		t.Errorf("nvram left in clone:\n%s", plan.XML)
	}
}

func TestCloneKeepHostdevs(t *testing.T) {
	d, _ := ParseDomain(cloneSrcXML)
	plan, err := CloneDomain(d, CloneRequest{Name: "dst", KeepHostdevs: true, Disks: []CloneDisk{{Target: "vda", Pool: "p", Name: "v", SizeBytes: 1, Format: "qcow2"}}})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := ParseDomain(plan.XML)
	if len(out.Devices.Hostdevs) != 1 || plan.Hostdevs != 1 {
		t.Errorf("hostdevs: %d, plan %d", len(out.Devices.Hostdevs), plan.Hostdevs)
	}
}

func TestCloneMissingDisk(t *testing.T) {
	d, _ := ParseDomain(cloneSrcXML)
	if _, err := CloneDomain(d, CloneRequest{Name: "dst"}); err == nil || !strings.Contains(err.Error(), "vda") {
		t.Errorf("want error naming vda, got %v", err)
	}
}

func TestCloneBadName(t *testing.T) {
	d, _ := ParseDomain(cloneSrcXML)
	if _, err := CloneDomain(d, CloneRequest{Name: "bad name", Disks: []CloneDisk{{Target: "vda", Pool: "p", Name: "v", SizeBytes: 1}}}); err == nil {
		t.Error("want error for invalid name")
	}
}

func TestSuggestVolumeName(t *testing.T) {
	for _, c := range []struct{ vol, src, dst, target, format, want string }{
		{"src.qcow2", "src", "dst", "vda", "qcow2", "dst.qcow2"},
		{"src-1.qcow2", "src", "dst", "vdb", "qcow2", "dst-1.qcow2"},
		{"disk0.img", "src", "dst", "vdb", "raw", "dst-vdb.img"},
		{"", "src", "dst", "vda", "qcow2", "dst-vda.qcow2"},
	} {
		if got := SuggestVolumeName(c.vol, c.src, c.dst, c.target, c.format); got != c.want {
			t.Errorf("SuggestVolumeName(%q, %q, %q, %q, %q) = %q, want %q", c.vol, c.src, c.dst, c.target, c.format, got, c.want)
		}
	}
}

func TestSourceDisks(t *testing.T) {
	d, _ := ParseDomain(cloneSrcXML)
	disks, err := SourceDisks(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 1 || disks[0].Target != "vda" || disks[0].Path != "/pool/src.qcow2" || disks[0].Format != "qcow2" {
		t.Errorf("disks: %+v", disks)
	}
	net := strings.Replace(cloneSrcXML, `<disk type="file" device="disk">
      <driver name="qemu" type="qcow2"/>
      <source file="/pool/src.qcow2"/>`, `<disk type="network" device="disk">
      <driver name="qemu" type="raw"/>
      <source protocol="rbd" name="pool/img"><host name="ceph"/></source>`, 1)
	d, _ = ParseDomain(net)
	if _, err := SourceDisks(d); err == nil || !strings.Contains(err.Error(), "vda") {
		t.Errorf("want error naming vda for a network disk, got %v", err)
	}
}
