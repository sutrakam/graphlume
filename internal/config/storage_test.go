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
		[]byte("storage:\n  ofd_locking: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := LoadStorageSettings()
	if !s.OFDLocking || s.Fdatasync {
		t.Fatalf("from config.yml: %+v, want ofd_locking only", s)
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

func TestStorageBatchMaxAge(t *testing.T) {
	if d := (StorageUserConfig{}).BatchMaxAgeDuration(); d != 0 {
		t.Fatalf("unset = %v, want 0", d)
	}
	if d := (StorageUserConfig{BatchMaxAge: "250ms"}).BatchMaxAgeDuration(); d.Milliseconds() != 250 {
		t.Fatalf("250ms = %v", d)
	}
	for _, bad := range []string{"fast", "-1s"} {
		if err := (StorageUserConfig{BatchMaxAge: bad}).Validate(); err == nil {
			t.Fatalf("storage.batch_max_age %q accepted", bad)
		}
	}
}

func TestStorageFileTextValues(t *testing.T) {
	for _, ok := range []string{"", "inline", "compressed"} {
		if err := (StorageUserConfig{FileText: ok}).Validate(); err != nil {
			t.Fatalf("storage.file_text %q: %v", ok, err)
		}
	}
	if err := (StorageUserConfig{FileText: "zstd"}).Validate(); err == nil {
		t.Fatal("storage.file_text zstd accepted")
	}
}

// A new revision is published by a flip unless the user asks for the atomic
// publish: with no setting, the publishing transaction must not grow with
// the revision it replaces.
func TestStoragePublishDefaultsToFlip(t *testing.T) {
	for publish, want := range map[string]bool{"": true, "flip": true, "atomic": false} {
		s := StorageUserConfig{Publish: publish}
		if err := s.Validate(); err != nil {
			t.Errorf("storage.publish %q: %v", publish, err)
		}
		if got := s.PublishFlip(); got != want {
			t.Errorf("storage.publish %q: PublishFlip = %v, want %v", publish, got, want)
		}
	}
	if err := (StorageUserConfig{Publish: "swap"}).Validate(); err == nil {
		t.Error("storage.publish \"swap\" was accepted")
	}
}
