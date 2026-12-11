package config

import (
	"slices"
	"testing"
)

// The example config is what people copy; it must keep loading.
func TestExampleConfigLoads(t *testing.T) {
	c, err := Load("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.Plugins.AllowedSources, "github.com/virtdock/*") {
		t.Errorf("allowedSources = %v", c.Plugins.AllowedSources)
	}
}
