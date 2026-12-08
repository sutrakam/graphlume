package config

import (
	"path/filepath"
	"testing"
)

// TestContainerLimitsDefaultAndUserConfig checks the indexer container
// limits: 4g and 2 CPUs by default, the user config's values when it sets
// them, and a value docker would not take refused.
func TestContainerLimitsDefaultAndUserConfig(t *testing.T) {
	if d := Defaults(); d.IndexerContainerMemory != "4g" || d.IndexerContainerCPUs != "2" {
		t.Fatalf("defaults = %q %q", d.IndexerContainerMemory, d.IndexerContainerCPUs)
	}
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), `
accuracy:
  indexers:
    container_memory: 8g
    container_cpus: "1.5"
`)
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IndexerContainerMemory != "8g" || cfg.IndexerContainerCPUs != "1.5" {
		t.Fatalf("user config not applied: %q %q", cfg.IndexerContainerMemory, cfg.IndexerContainerCPUs)
	}
	for _, c := range []Config{
		func() Config { c := Defaults(); c.IndexerContainerMemory = "4g --privileged"; return c }(),
		func() Config { c := Defaults(); c.IndexerContainerCPUs = "all"; return c }(),
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("accepted %q %q", c.IndexerContainerMemory, c.IndexerContainerCPUs)
		}
	}
}
