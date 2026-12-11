package hv

import (
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
)

// Distributions install the same UEFI firmware (OVMF) under different paths
// and formats: Debian has /usr/share/OVMF/OVMF_CODE_4M.fd, Fedora
// /usr/share/edk2/ovmf/OVMF_CODE_4M.qcow2. A VM's XML names its host's
// files, and a target without them refuses it ("Failed to open file
// '/usr/share/OVMF/OVMF_VARS_4M.fd'"). For a VM that lets libvirt choose its
// firmware (<os firmware='efi'>), a migration to such a host leaves the paths
// out, and the target picks its own build with the same features. The
// firmware itself travels with the VM's memory, so only the size must match,
// and the 4 MB builds are the same size everywhere.

// FirmwarePaths returns the firmware images a host offers for a machine
// (<os><loader><value> in its domain capabilities).
func FirmwarePaths(domCapsXML string) ([]string, error) {
	var caps struct {
		OS struct {
			Loader struct {
				Values []string `xml:"value"`
			} `xml:"loader"`
		} `xml:"os"`
	}
	if err := xml.Unmarshal([]byte(domCapsXML), &caps); err != nil {
		return nil, err
	}
	out := []string{}
	for _, v := range caps.OS.Loader.Values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out, nil
}

// Machines returns the machine types a host's QEMU offers for an
// architecture (both names and aliases, e.g. "pc-q35-10.0" and "q35").
func Machines(capsXML, arch string) ([]string, error) {
	var caps struct {
		Guests []struct {
			Arch struct {
				Name     string `xml:"name,attr"`
				Machines []struct {
					Name      string `xml:",chardata"`
					Canonical string `xml:"canonical,attr"`
				} `xml:"machine"`
				Domains []struct {
					Machines []struct {
						Name      string `xml:",chardata"`
						Canonical string `xml:"canonical,attr"`
					} `xml:"machine"`
				} `xml:"domain"`
			} `xml:"arch"`
		} `xml:"guest"`
	}
	if err := xml.Unmarshal([]byte(capsXML), &caps); err != nil {
		return nil, err
	}
	var out []string
	add := func(names ...string) {
		for _, n := range names {
			if n = strings.TrimSpace(n); n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	for _, g := range caps.Guests {
		if g.Arch.Name != arch {
			continue
		}
		for _, m := range g.Arch.Machines {
			add(m.Name, m.Canonical)
		}
		for _, d := range g.Arch.Domains {
			for _, m := range d.Machines {
				add(m.Name, m.Canonical)
			}
		}
	}
	return out, nil
}

// OSInfo is what a domain's <os> says about its platform and firmware.
type OSInfo struct {
	Arch, Machine string
	// AutoFirmware: <os firmware='efi'> (or 'bios'): libvirt chooses the files.
	AutoFirmware bool
	// Loader is the firmware image, when one is named.
	Loader string
}

// DomainOS reads a domain's <os> element.
func DomainOS(domXML string) (OSInfo, error) {
	var d struct {
		OS struct {
			Firmware string `xml:"firmware,attr"`
			Type     struct {
				Arch    string `xml:"arch,attr"`
				Machine string `xml:"machine,attr"`
			} `xml:"type"`
			Loader string `xml:"loader"`
		} `xml:"os"`
	}
	if err := xml.Unmarshal([]byte(domXML), &d); err != nil {
		return OSInfo{}, err
	}
	return OSInfo{Arch: d.OS.Type.Arch, Machine: d.OS.Type.Machine, AutoFirmware: d.OS.Firmware != "",
		Loader: strings.TrimSpace(d.OS.Loader)}, nil
}

// AdaptFirmware removes <loader> and <nvram> from a domain that lets libvirt
// choose its firmware, when the target doesn't offer its loader (have). The
// target then picks its own firmware with the features in <os><firmware>,
// and creates the NVRAM file from its own template. Like StripSecLabels it
// cuts the elements out of the text and leaves the rest as it is. It
// reports whether anything changed.
func AdaptFirmware(domXML string, have []string) (string, bool, error) {
	info, err := DomainOS(domXML)
	if err != nil {
		return "", false, err
	}
	if !info.AutoFirmware || info.Loader == "" || slices.Contains(have, info.Loader) {
		return domXML, false, nil
	}
	type span struct{ from, to int64 }
	var cut []span
	dec := xml.NewDecoder(strings.NewReader(domXML))
	var path []string
	for {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(path) == 2 && path[0] == "domain" && path[1] == "os" && (t.Name.Local == "loader" || t.Name.Local == "nvram") {
				if err := dec.Skip(); err != nil {
					return "", false, err
				}
				cut = append(cut, span{start, dec.InputOffset()})
				continue
			}
			path = append(path, t.Name.Local)
		case xml.EndElement:
			path = path[:len(path)-1]
		}
	}
	if len(cut) == 0 {
		return domXML, false, nil
	}
	var b strings.Builder
	var at int64
	for _, c := range cut {
		b.WriteString(domXML[at:c.from])
		at = c.to
	}
	b.WriteString(domXML[at:])
	return b.String(), true, nil
}
