package virt

import (
	"fmt"
	"strings"

	"libvirt.org/go/libvirtxml"
)

// CloneDisk is the new volume for one disk of the source VM.
type CloneDisk struct {
	Target    string `json:"target"`
	Pool      string `json:"pool"`
	Name      string `json:"name"`             // new volume name
	SizeBytes uint64 `json:"sizeBytes"`        // filled by the server
	Format    string `json:"format"`           // filled by the server
	Source    string `json:"source,omitempty"` // source path, informational
}

// CloneRequest is what the clone dialog submits.
type CloneRequest struct {
	Name         string      `json:"name"`
	Title        string      `json:"title"`
	Disks        []CloneDisk `json:"disks"`
	KeepHostdevs bool        `json:"keepHostdevs"`
	Start        bool        `json:"start"`
}

// ClonePlan is the clone's definition and the volumes to create for it.
type ClonePlan struct {
	XML     string      `json:"xml"`
	Volumes []NewVolume `json:"volumes"`
	Disks   []CloneDisk `json:"disks"`
	// Hostdevs is the number of passthrough devices of the source.
	Hostdevs int `json:"hostdevs"`
	// Title is the source's title.
	Title string `json:"title"`
}

// SourceDisk is a disk of the source VM that gets a new volume in a clone.
type SourceDisk struct {
	Target, Path, Pool, Volume, Format string
}

// SourceDisks lists the disks of d that a clone gives new volumes:
// device="disk" with a file, block or pool volume source. A network or
// other disk source has no size libvirt can tell, so it is an error.
func SourceDisks(d *libvirtxml.Domain) ([]SourceDisk, error) {
	var out []SourceDisk
	if d.Devices == nil {
		return out, nil
	}
	for _, disk := range d.Devices.Disks {
		if disk.Device != "" && disk.Device != "disk" {
			continue
		}
		s := SourceDisk{}
		if disk.Target != nil {
			s.Target = disk.Target.Dev
		}
		if disk.Driver != nil {
			s.Format = disk.Driver.Type
		}
		src := disk.Source
		switch {
		case src == nil:
			continue // an empty drive: nothing to create
		case src.File != nil:
			s.Path = src.File.File
		case src.Block != nil:
			s.Path = src.Block.Dev
		case src.Volume != nil:
			s.Pool, s.Volume = src.Volume.Pool, src.Volume.Volume
		default:
			return nil, fmt.Errorf("disk %s: only file, block and pool volume disks can be cloned", s.Target)
		}
		if s.Format == "" {
			s.Format = guessFormat(s.Path + s.Volume)
		}
		out = append(out, s)
	}
	return out, nil
}

// SuggestVolumeName names a clone's volume after the source volume, with
// the source VM's name swapped for the new one when the volume is named
// after the VM (src.qcow2 → dst.qcow2, src-1.qcow2 → dst-1.qcow2), else
// <newVM>-<target>.<ext>.
func SuggestVolumeName(srcVolume, srcVM, newVM, target, format string) string {
	if rest, ok := strings.CutPrefix(srcVolume, srcVM); ok && srcVM != "" && (rest == "" || strings.ContainsRune(".-_", rune(rest[0]))) {
		return newVM + rest
	}
	ext := "." + format
	switch format {
	case "", "raw":
		ext = ".img"
	}
	return newVM + "-" + target + ext
}

// CloneDomain makes the definition of a new VM like src: everything is
// kept except what must be unique (name, UUID, MACs, host tap names, fixed
// console ports, the UEFI variable store), and each disk points at a new
// empty volume from req.Disks. Passthrough devices go unless
// req.KeepHostdevs. src is modified.
func CloneDomain(src *libvirtxml.Domain, req CloneRequest) (ClonePlan, error) {
	plan := ClonePlan{Title: src.Title, Disks: req.Disks}
	if !ValidName(req.Name) {
		return plan, fmt.Errorf("invalid VM name %q", req.Name)
	}
	d := src
	d.Name, d.UUID, d.ID, d.Title = req.Name, "", nil, req.Title
	if os := d.OS; os != nil && os.NVRam != nil {
		os.NVRam.NVRam, os.NVRam.Source = "", nil
		if os.NVRam.Template == "" {
			os.NVRam = nil // libvirt makes a fresh store for the new name
		}
	}
	if d.Devices == nil {
		return plan, marshalPlan(d, &plan)
	}
	dev := d.Devices
	for i := range dev.Interfaces {
		dev.Interfaces[i].MAC, dev.Interfaces[i].Target = nil, nil
	}
	for i := range dev.Graphics {
		if v := dev.Graphics[i].VNC; v != nil && v.Socket == "" {
			v.Port, v.AutoPort = 0, "yes"
			if v.WebSocket > 0 {
				v.WebSocket = -1
			}
		}
		if s := dev.Graphics[i].Spice; s != nil {
			s.Port, s.TLSPort, s.AutoPort = 0, 0, "yes"
		}
	}
	plan.Hostdevs = len(dev.Hostdevs)
	if !req.KeepHostdevs {
		dev.Hostdevs = nil
	}
	byTarget := map[string]CloneDisk{}
	for _, cd := range req.Disks {
		byTarget[cd.Target] = cd
	}
	for i := range dev.Disks {
		disk := &dev.Disks[i]
		if (disk.Device != "" && disk.Device != "disk") || disk.Source == nil {
			continue
		}
		target := ""
		if disk.Target != nil {
			target = disk.Target.Dev
		}
		cd, ok := byTarget[target]
		if !ok {
			return plan, fmt.Errorf("disk %s: no new volume given", target)
		}
		if cd.Pool == "" || cd.Name == "" {
			return plan, fmt.Errorf("disk %s: choose a pool and a volume name", target)
		}
		vx, err := VolumeXML(cd.Name, cd.SizeBytes, cd.Format)
		if err != nil {
			return plan, fmt.Errorf("disk %s: %w", target, err)
		}
		plan.Volumes = append(plan.Volumes, NewVolume{Pool: cd.Pool, Name: cd.Name, XML: vx})
		// Keep encryption, reservations etc. off: they belong to the old image.
		disk.Source = &libvirtxml.DomainDiskSource{Volume: &libvirtxml.DomainDiskSourceVolume{Pool: cd.Pool, Volume: cd.Name}}
		disk.BackingStore = nil
		if disk.Driver == nil {
			disk.Driver = &libvirtxml.DomainDiskDriver{Name: "qemu"}
		}
		if cd.Format != "" {
			disk.Driver.Type = cd.Format
		}
	}
	return plan, marshalPlan(d, &plan)
}

func marshalPlan(d *libvirtxml.Domain, plan *ClonePlan) error {
	x, err := d.Marshal()
	plan.XML = x
	return err
}
