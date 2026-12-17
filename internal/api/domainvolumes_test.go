package api

import (
	"context"
	"testing"

	"libvirt.org/go/libvirtxml"
)

// Deleting a VM with its storage takes its disks and its cloud-init seed,
// but never an install ISO that other VMs may use.
func TestDomainVolumesSeed(t *testing.T) {
	d := &libvirtxml.Domain{Devices: &libvirtxml.DomainDeviceList{Disks: []libvirtxml.DomainDisk{
		{Device: "disk", Source: &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: "p", Volume: "vm1.qcow2"}}},
		{Device: "cdrom", Source: &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: "p", Volume: "vm1-cidata.iso"}}},
		{Device: "cdrom", Source: &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: "iso", Volume: "debian-13.iso"}}},
		{Device: "cdrom"},
	}}}
	got := domainVolumes(context.Background(), nil, d)
	want := [][2]string{{"p", "vm1.qcow2"}, {"p", "vm1-cidata.iso"}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
