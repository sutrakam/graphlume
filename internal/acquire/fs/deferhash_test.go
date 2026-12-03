package fs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestDeferredHashWalkReadsOnlyTheHead(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.bin"), []byte{'x', 0, 'y'}, 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWalker(root, config.Defaults(), WithDeferredHash())
	if err != nil {
		t.Fatal(err)
	}
	ds, err := w.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]Discovered{}
	for _, d := range ds {
		seen[d.Path] = d
	}
	a := seen["a.go"]
	if a.Skipped || a.ContentHash != "" || !a.HashDeferred {
		t.Fatalf("a.go = %+v, want not skipped, no hash, HashDeferred", a)
	}
	b := seen["b.bin"]
	if !b.Skipped || b.SkipReason != SkipBinary {
		t.Fatalf("b.bin = %+v, want skipped as binary: the head sniff still runs", b)
	}
}
