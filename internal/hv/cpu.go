package hv

import (
	"encoding/xml"
	"regexp"
	"slices"
	"strings"
)

// HostCPU is what a host's QEMU can offer a VM, from its domain
// capabilities (<cpu> in virConnectGetDomainCapabilities).
type HostCPU struct {
	// Passthrough: host-passthrough is supported.
	Passthrough bool
	// Model is the named model closest to the host's CPU (host-model),
	// e.g. "IvyBridge-IBRS"; Vendor "Intel" or "AMD".
	Model, Vendor string
	// Features are the features host-model adds on top of Model.
	Features []string
	// Models are the named models QEMU knows, with whether this host can
	// run them.
	Models []CPUModel
}

// CPUModel is a named CPU model and whether a host can run it.
type CPUModel struct {
	Name string
	// Usable is "yes", "no" or "unknown" (libvirt's usable attribute).
	Usable     string
	Vendor     string
	Deprecated bool
}

// ParseHostCPU reads the <cpu> part of domain capabilities.
func ParseHostCPU(domCapsXML string) (HostCPU, error) {
	var dc struct {
		CPU struct {
			Modes []struct {
				Name      string `xml:"name,attr"`
				Supported string `xml:"supported,attr"`
				Model     []struct {
					Usable     string `xml:"usable,attr"`
					Vendor     string `xml:"vendor,attr"`
					Deprecated string `xml:"deprecated,attr"`
					Name       string `xml:",chardata"`
				} `xml:"model"`
				Vendor  string `xml:"vendor"`
				Feature []struct {
					Policy string `xml:"policy,attr"`
					Name   string `xml:"name,attr"`
				} `xml:"feature"`
			} `xml:"mode"`
		} `xml:"cpu"`
	}
	if err := xml.Unmarshal([]byte(domCapsXML), &dc); err != nil {
		return HostCPU{}, err
	}
	var out HostCPU
	for _, m := range dc.CPU.Modes {
		if m.Supported == "no" {
			continue
		}
		switch m.Name {
		case "host-passthrough":
			out.Passthrough = true
		case "host-model":
			if len(m.Model) > 0 {
				out.Model = strings.TrimSpace(m.Model[0].Name)
			}
			out.Vendor = m.Vendor
			for _, f := range m.Feature {
				if f.Policy != "disable" && f.Policy != "forbid" {
					out.Features = append(out.Features, f.Name)
				}
			}
		case "custom":
			for _, x := range m.Model {
				out.Models = append(out.Models, CPUModel{
					Name: strings.TrimSpace(x.Name), Usable: x.Usable, Vendor: x.Vendor, Deprecated: x.Deprecated == "yes",
				})
			}
		}
	}
	return out, nil
}

// Usable reports whether the host can run the named model.
func (h HostCPU) Usable(model string) (usable string, known bool) {
	for _, m := range h.Models {
		if m.Name == model {
			return m.Usable, true
		}
	}
	return "", false
}

// DomainCPU is a VM's <cpu> element.
type DomainCPU struct {
	// Mode is host-passthrough, host-model, maximum or custom ("" means
	// custom when Model is set).
	Mode, Model string
}

// ParseDomainCPU reads a domain's CPU mode and model.
func ParseDomainCPU(domXML string) (DomainCPU, error) {
	var d struct {
		CPU *struct {
			Mode  string `xml:"mode,attr"`
			Model string `xml:"model"`
		} `xml:"cpu"`
	}
	if err := xml.Unmarshal([]byte(domXML), &d); err != nil {
		return DomainCPU{}, err
	}
	if d.CPU == nil {
		return DomainCPU{}, nil
	}
	out := DomainCPU{Mode: d.CPU.Mode, Model: strings.TrimSpace(d.CPU.Model)}
	if out.Mode == "" && out.Model != "" {
		out.Mode = "custom"
	}
	return out, nil
}

// cpuGenerations orders x86 CPU model families from old to new: generic
// levels, then Intel's, then AMD's. The vendors' lists aren't comparable:
// old models of the other vendor (Opteron_G1, G2) run on a modern CPU too,
// but offer far less than its own vendor's models, so CPURankFor ranks
// them below those.
var cpuGenerations = []string{
	"qemu64", "kvm64", "x86-64-v1", "x86-64-v2", "x86-64-v3", "x86-64-v4",
	"486", "pentium", "pentium2", "pentium3", "coreduo", "core2duo", "n270", "Conroe", "Penryn",
	"Nehalem", "Westmere", "SandyBridge", "IvyBridge", "Haswell", "Broadwell", "Skylake-Client",
	"Skylake-Server", "Cascadelake-Server", "Cooperlake", "Icelake-Client", "Icelake-Server",
	"SapphireRapids", "GraniteRapids", "SierraForest", "ClearwaterForest",
	"Opteron_G1", "Opteron_G2", "Opteron_G3", "Opteron_G4", "Opteron_G5",
	"EPYC", "EPYC-Rome", "EPYC-Milan", "EPYC-Genoa", "EPYC-Turin",
}

var cpuVersionRe = regexp.MustCompile(`-v[0-9]+$`)

// CPURank orders CPU models by generation: higher is newer and offers the
// VM more. Variants of a generation ("Haswell-noTSX-IBRS") rank just above
// it. Unknown models rank 0.
func CPURank(model string) int {
	base := cpuVersionRe.ReplaceAllString(model, "")
	best, bestLen := -1, 0
	for i, g := range cpuGenerations {
		if (base == g || strings.HasPrefix(base, g+"-")) && len(g) > bestLen {
			best, bestLen = i, len(g)
		}
	}
	if best < 0 {
		return 0
	}
	// Room for variants: the security variants (-IBRS, -IBPB, -noTSX) add
	// mitigations, so prefer them over the plain model.
	return (best+1)*16 + min(15, len(model)-len(cpuGenerations[best]))
}

// modelVendor says whose family a model is: "Intel", "AMD", or "" for the
// generic ones (qemu64, x86-64-vN) and unknown models.
func modelVendor(model string) string {
	r := CPURank(model)
	switch {
	case r == 0 || r < CPURank("486"):
		return ""
	case r < CPURank("Opteron_G1"):
		return "Intel"
	}
	return "AMD"
}

// CPURankFor ranks a model for a host of the given vendor ("" for hosts of
// both vendors, or unknown): models of the other vendor rank below all of
// the vendor's own and the generic ones. Unknown models rank 0.
func CPURankFor(model, vendor string) int {
	r := CPURank(model)
	if r == 0 {
		return 0
	}
	if v := modelVendor(model); vendor != "" && v != "" && !strings.EqualFold(v, vendor) {
		return r - 1<<16
	}
	return r
}

// BestCPU returns the newest of the given models, skipping deprecated
// ones, or "".
func BestCPU(models []CPUModel) string { return BestCPUFor(models, "") }

// BestCPUFor returns the model of the given models that offers a host of
// vendor's the most (see CPURankFor), skipping deprecated ones, or "".
func BestCPUFor(models []CPUModel, vendor string) string {
	cands := slices.DeleteFunc(slices.Clone(models), func(m CPUModel) bool { return m.Deprecated || CPURank(m.Name) == 0 })
	if len(cands) == 0 {
		return ""
	}
	return slices.MaxFunc(cands, func(a, b CPUModel) int { return CPURankFor(a.Name, vendor) - CPURankFor(b.Name, vendor) }).Name
}
