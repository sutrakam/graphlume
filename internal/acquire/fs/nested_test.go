package fs

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// A walk notes every folder below the root that holds an index of its own,
// and only those it walked into: one under an excluded or ignored folder is
// not covered by this index, so it is not reported.
func TestWalkReportsNestedIndexes(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{
		IndexDirName,                       // the root's own: never reported
		"svc-a/" + IndexDirName,            // reported
		"group/svc-b/" + IndexDirName,      // reported
		"ignored/svc-c/" + IndexDirName,    // under .gitignore: not reported
		"vendor/svc-d/" + IndexDirName,     // excluded by config: not reported
		"svc-a/" + IndexDirName + "/inner", // inside an index: never walked
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "svc-a", "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Exclude = append(cfg.Exclude, "vendor/**")
	w, err := NewWalker(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Walk(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := w.NestedIndexes(), []string{"group/svc-b", "svc-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("NestedIndexes = %v, want %v", got, want)
	}
	// A second walk starts afresh.
	if err := os.RemoveAll(filepath.Join(root, "svc-a", IndexDirName)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Walk(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := w.NestedIndexes(), []string{"group/svc-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after removal NestedIndexes = %v, want %v", got, want)
	}
}
