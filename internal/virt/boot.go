package virt

import (
	"fmt"
	"sort"

	"libvirt.org/go/libvirtxml"
)

// bootDev is a device that can carry a per-device <boot order>.
type bootDev struct {
	id   string // disk target or interface MAC
	boot **libvirtxml.DomainDeviceBoot
}

// BootFirst makes the disk with the given target the first boot device.
//
// libvirt has two mutually exclusive ways to set the boot order: by device
// type in <os><boot dev=.../></os>, or per device with <boot order=N/>. Only
// the latter can pick one particular disk (e.g. a USB stick among several
// disks), so the domain is converted to per-device order, keeping the
// existing order for the other devices.
func BootFirst(d *libvirtxml.Domain, target string) error {
	if d.Devices == nil {
		return fmt.Errorf("no device %s", target)
	}
	var disks, cdroms, floppies, nics []bootDev
	for i := range d.Devices.Disks {
		x := &d.Devices.Disks[i]
		if x.Target == nil {
			continue
		}
		bd := bootDev{x.Target.Dev, &x.Boot}
		switch x.Device {
		case "cdrom":
			cdroms = append(cdroms, bd)
		case "floppy":
			floppies = append(floppies, bd)
		default:
			disks = append(disks, bd)
		}
	}
	for i := range d.Devices.Interfaces {
		x := &d.Devices.Interfaces[i]
		if x.MAC != nil {
			nics = append(nics, bootDev{x.MAC.Address, &x.Boot})
		}
	}
	all := append(append(append(append([]bootDev{}, disks...), cdroms...), floppies...), nics...)

	var order []bootDev
	perDevice := false
	for _, b := range all {
		if *b.boot != nil && (*b.boot).Order > 0 {
			perDevice = true
		}
	}
	if perDevice {
		for _, b := range all {
			if *b.boot != nil && (*b.boot).Order > 0 {
				order = append(order, b)
			}
		}
		sort.SliceStable(order, func(i, j int) bool { return (*order[i].boot).Order < (*order[j].boot).Order })
	} else {
		devs := []libvirtxml.DomainBootDevice{{Dev: "hd"}} // libvirt's default
		if d.OS != nil && len(d.OS.BootDevices) > 0 {
			devs = d.OS.BootDevices
		}
		for _, bd := range devs {
			switch bd.Dev {
			case "hd":
				order = append(order, disks...)
			case "cdrom":
				order = append(order, cdroms...)
			case "fd":
				order = append(order, floppies...)
			case "network":
				order = append(order, nics...)
			}
		}
	}

	var first *bootDev
	for i := range all {
		if all[i].id == target {
			first = &all[i]
		}
	}
	if first == nil {
		return fmt.Errorf("no disk %s", target)
	}
	rest := order[:0:0]
	for _, b := range order {
		if b.id != target {
			rest = append(rest, b)
		}
	}
	for _, b := range all {
		*b.boot = nil
	}
	*first.boot = &libvirtxml.DomainDeviceBoot{Order: 1}
	for i, b := range rest {
		*b.boot = &libvirtxml.DomainDeviceBoot{Order: uint(i + 2)}
	}
	if d.OS != nil {
		d.OS.BootDevices = nil
	}
	return nil
}
