package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
	"gopkg.in/yaml.v3"
)

// TestWriteUserDocSyncs: the user config is synced before the rename and its
// directory after it, so a power loss never leaves it empty.
func TestWriteUserDocSyncs(t *testing.T) {
	var synced []string
	restore := safefile.SetSyncHookForTest(func(name string) { synced = append(synced, filepath.Base(name)) })
	defer restore()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: 1\n"), &doc); err != nil {
		t.Fatal(err)
	}
	if err := writeUserDoc(path, &doc); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 2 || synced[1] != filepath.Base(dir) {
		t.Fatalf("want temp file then directory synced, got %v", synced)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.PathSeparator == '/' && fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v; want 0600", fi.Mode().Perm())
	}
}
