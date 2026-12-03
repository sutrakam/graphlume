package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBulkCheckpointDeferredLeavesNoWAL(t *testing.T) {
	root := seedMixedRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  bulk_checkpoint: deferred\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	fi, err := os.Stat(filepath.Join(root, IndexDir, IndexFile) + "-wal")
	if err == nil && fi.Size() != 0 {
		t.Fatalf("-wal is %d bytes after a deferred-checkpoint build, want truncated", fi.Size())
	}
}

func TestBulkCheckpointRejectsUnknownValue(t *testing.T) {
	root := seedMixedRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  bulk_checkpoint: sometimes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init"); err == nil {
		if _, err = run(t, root, "index"); err == nil {
			t.Fatalf("an unknown storage.bulk_checkpoint was accepted\n%s", out)
		}
	}
}
