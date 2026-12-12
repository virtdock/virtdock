package hv

import (
	"slices"
	"testing"
)

const ivyDomCaps = `<domainCapabilities><cpu>
<mode name="host-passthrough" supported="yes"/>
<mode name="host-model" supported="yes"><model fallback="forbid">IvyBridge-IBRS</model><vendor>Intel</vendor>
<feature policy="require" name="ss"/><feature policy="require" name="pcid"/><feature policy="disable" name="rtm"/></mode>
<mode name="custom" supported="yes">
<model usable="yes" vendor="Intel">Nehalem</model><model usable="yes" vendor="Intel">SandyBridge</model>
<model usable="yes" vendor="Intel">IvyBridge-IBRS</model><model usable="yes" vendor="Intel">IvyBridge</model>
<model usable="no" vendor="Intel">Haswell-noTSX-IBRS</model><model usable="no" vendor="AMD">EPYC</model>
<model usable="yes" vendor="Intel" deprecated="yes">Conroe</model>
</mode></cpu></domainCapabilities>`

func TestParseHostCPU(t *testing.T) {
	c, err := ParseHostCPU(ivyDomCaps)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Passthrough || c.Model != "IvyBridge-IBRS" || c.Vendor != "Intel" || !slices.Equal(c.Features, []string{"ss", "pcid"}) {
		t.Errorf("host: %+v", c)
	}
	if u, ok := c.Usable("Haswell-noTSX-IBRS"); !ok || u != "no" {
		t.Errorf("Haswell: %q %v", u, ok)
	}
	if _, ok := c.Usable("Skylake-Client"); ok {
		t.Error("unknown model reported as known")
	}
	var usable []CPUModel
	for _, m := range c.Models {
		if m.Usable == "yes" {
			usable = append(usable, m)
		}
	}
	if b := BestCPU(usable); b != "IvyBridge-IBRS" {
		t.Errorf("BestCPU of the usable models = %s", b)
	}
}

func TestCPURank(t *testing.T) {
	order := []string{"x86-64-v2", "Nehalem", "SandyBridge", "IvyBridge", "IvyBridge-IBRS", "Haswell-noTSX-IBRS", "Skylake-Client-IBRS", "Icelake-Server-v2"}
	for i := 1; i < len(order); i++ {
		if CPURank(order[i-1]) >= CPURank(order[i]) {
			t.Errorf("%s (%d) should rank below %s (%d)", order[i-1], CPURank(order[i-1]), order[i], CPURank(order[i]))
		}
	}
	if CPURank("EPYC-Rome") <= CPURank("EPYC-IBPB") || CPURank("EPYC-Milan") <= CPURank("EPYC-Rome") {
		t.Error("EPYC generations out of order")
	}
	if CPURank("host") != 0 || CPURank("max") != 0 {
		t.Error("non-models should rank 0")
	}
	if BestCPU([]CPUModel{{Name: "Conroe", Deprecated: true}, {Name: "Nehalem"}, {Name: "qemu64"}}) != "Nehalem" {
		t.Error("BestCPU picked a deprecated or older model")
	}
	// Intel hosts can run old AMD models (fedora and virt2 both list
	// Opteron_G2 as usable); they offer far less than the Intel ones.
	intel := []CPUModel{{Name: "Opteron_G2-v1"}, {Name: "Opteron_G1"}, {Name: "IvyBridge-IBRS"}, {Name: "SandyBridge"}, {Name: "x86-64-v2"}}
	if b := BestCPUFor(intel, "Intel"); b != "IvyBridge-IBRS" {
		t.Errorf("Intel hosts: %s", b)
	}
	if CPURankFor("Opteron_G2", "Intel") >= CPURankFor("x86-64-v2", "Intel") || CPURankFor("Opteron_G2", "Intel") == 0 {
		t.Error("the other vendor's models rank below the generic ones, but aren't unknown")
	}
	if b := BestCPUFor([]CPUModel{{Name: "EPYC-Rome"}, {Name: "Skylake-Client"}}, "AMD"); b != "EPYC-Rome" {
		t.Errorf("AMD hosts: %s", b)
	}
}

func TestParseDomainCPU(t *testing.T) {
	for x, want := range map[string]DomainCPU{
		`<domain><cpu mode="host-passthrough" check="none"/></domain>`:                                            {Mode: "host-passthrough"},
		`<domain><cpu mode="custom" match="exact"><model fallback="forbid">IvyBridge-IBRS</model></cpu></domain>`: {Mode: "custom", Model: "IvyBridge-IBRS"},
		`<domain><cpu match="exact"><model>Nehalem</model></cpu></domain>`:                                        {Mode: "custom", Model: "Nehalem"},
		`<domain/>`: {},
	} {
		got, err := ParseDomainCPU(x)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", x, got, err)
		}
	}
}
