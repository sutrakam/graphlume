package config

import (
	"path/filepath"
	"testing"
)

// TestRemovedKeysInAUserConfigAreIgnored: a switch that was deleted because
// the behaviour it chose is now the only one must not turn an old user config
// into an error. The user config is decoded without KnownFields, so such a
// key is dropped; this pins that, one row per deleted key.
func TestRemovedKeysInAUserConfigAreIgnored(t *testing.T) {
	removed := map[string]string{
		"freshness.background_bulk_rebuild": "freshness:\n  background_bulk_rebuild: true\n",
		"storage.checkpoint_fullfsync":      "storage:\n  checkpoint_fullfsync: true\n",
		"storage.resolve_before_publish":    "storage:\n  resolve_before_publish: true\n",
		"storage.bulk_checkpoint":           "storage:\n  bulk_checkpoint: deferred\n",
		"freshness.governor_slots":          "freshness:\n  governor_slots: 4\n",
	}
	for name, body := range removed {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("GRAPHLUME_CONFIG_HOME", home)
			writeFile(t, filepath.Join(home, "config.yml"), body)
			if _, err := Load(t.TempDir()); err != nil {
				t.Fatalf("a user config naming the removed key %s fails to load: %v", name, err)
			}
		})
	}
}
