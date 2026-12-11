package hv

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// Hosts confine VMs with different security drivers: Debian and Ubuntu use
// AppArmor, Fedora and RHEL use SELinux. A running VM's XML carries the label
// of its host's driver (<seclabel type='dynamic' model='apparmor'>), and a
// target without that driver refuses it ("Security driver model 'apparmor'
// is not available"). Migrations between such hosts send an XML without the
// foreign labels, so the target applies its own default.

// SecModels returns the security drivers a host offers (<secmodel><model>
// in its capabilities), e.g. ["selinux", "dac"]. "none" is left out.
func SecModels(capsXML string) ([]string, error) {
	var caps struct {
		Host struct {
			SecModel []struct {
				Model string `xml:"model"`
			} `xml:"secmodel"`
		} `xml:"host"`
	}
	if err := xml.Unmarshal([]byte(capsXML), &caps); err != nil {
		return nil, err
	}
	out := []string{}
	for _, m := range caps.Host.SecModel {
		if m.Model != "" && m.Model != "none" {
			out = append(out, m.Model)
		}
	}
	return out, nil
}

// StripSecLabels removes <seclabel> elements whose model is not in models,
// at any depth (domain-wide and per-disk labels). It edits the text in place,
// so everything else stays byte for byte the same. It reports whether
// anything was removed.
func StripSecLabels(domXML string, models []string) (string, bool, error) {
	keep := map[string]bool{}
	for _, m := range models {
		keep[m] = true
	}
	type span struct{ from, to int64 }
	var cut []span
	dec := xml.NewDecoder(strings.NewReader(domXML))
	for {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "seclabel" {
			continue
		}
		model := ""
		for _, a := range se.Attr {
			if a.Name.Local == "model" {
				model = a.Value
			}
		}
		if err := dec.Skip(); err != nil {
			return "", false, err
		}
		// No model: libvirt applies it to the default driver, wherever it runs.
		if model != "" && model != "none" && !keep[model] {
			cut = append(cut, span{start, dec.InputOffset()})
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
