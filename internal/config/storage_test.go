package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadStorageSettingsReadsUserConfigAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "")
	if err := os.WriteFile(filepath.Join(home, "config.yml"),
		[]byte("storage:\n  ofd_locking: true\n  checkpoint_fullfsync: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := LoadStorageSettings()
	if !s.OFDLocking || s.Fdatasync || !s.CheckpointFullFsync {
		t.Fatalf("from config.yml: %+v, want ofd_locking and checkpoint_fullfsync only", s)
	}

	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "0")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "1")
	s = LoadStorageSettings()
	if s.OFDLocking || !s.Fdatasync {
		t.Fatalf("environment must win over config.yml: %+v", s)
	}
}

func TestLoadStorageSettingsIgnoresABrokenUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "")
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("storage: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := LoadStorageSettings(); s != (StorageUserConfig{}) {
		t.Fatalf("a config that does not parse must give the defaults, got %+v", s)
	}
}

func TestStorageBlockReachesConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yml"),
		[]byte("storage:\n  fdatasync: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Storage.Fdatasync {
		t.Fatalf("cfg.Storage = %+v, want fdatasync from the user config", cfg.Storage)
	}
}
