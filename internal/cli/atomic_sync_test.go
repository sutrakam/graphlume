package cli

import (
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// TestWriteFileAtomicModeSyncs: an agent config rewritten by install or
// clean is synced before the rename and its directory after it.
func TestWriteFileAtomicModeSyncs(t *testing.T) {
	var synced []string
	restore := safefile.SetSyncHookForTest(func(name string) { synced = append(synced, filepath.Base(name)) })
	defer restore()
	dir := t.TempDir()
	if err := writeFileAtomicMode(filepath.Join(dir, "settings.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 2 || synced[1] != filepath.Base(dir) {
		t.Fatalf("want temp file then directory synced, got %v", synced)
	}
}

// TestExportWriteAtomicSyncs: an export artifact's directory entry is synced
// after the rename, as well as its data before it.
func TestExportWriteAtomicSyncs(t *testing.T) {
	var synced []string
	restore := safefile.SetSyncHookForTest(func(name string) { synced = append(synced, filepath.Base(name)) })
	defer restore()
	dir := t.TempDir()
	if err := writeAtomic(filepath.Join(dir, "graph.json"), []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if len(synced) != 2 || synced[1] != filepath.Base(dir) {
		t.Fatalf("want temp file then directory synced, got %v", synced)
	}
}
