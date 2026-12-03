package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestFullBuildHashesTheBytesItParsed: the walk hashed the file, then the
// file changed before the worker read it. The row must carry the hash of what
// was parsed, or the next incremental pass trusts a hash that describes
// content the index never saw.
func TestFullBuildHashesTheBytesItParsed(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
	r := runnerFor(t, root, Options{})

	d := fs.Discovered{Path: "a.go", Language: "go", ContentHash: "stale-walk-hash", SizeBytes: 24}
	facts, out := r.processFile(context.Background(), d)
	if out != outcomeIndexed {
		t.Fatalf("outcome = %v, want indexed (%s)", out, facts.File.ParseError)
	}
	want := fs.HashBytes([]byte("package a\n\nfunc A() {}\n"))
	if facts.File.ContentHash != want {
		t.Fatalf("ContentHash = %q, want the hash of the parsed bytes %q", facts.File.ContentHash, want)
	}
	if got := r.changedDuringIndex.Load(); got != 1 {
		t.Fatalf("changedDuringIndex = %d, want 1", got)
	}
}

// TestFullBuildRefusesALinkSwappedInAfterTheWalk: the walk saw a regular file;
// by the time the worker opened it, it was a link out of the repository.
func TestFullBuildRefusesALinkSwappedInAfterTheWalk(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte("package secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "a.go")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	r := runnerFor(t, root, Options{})

	facts, out := r.processFile(context.Background(), fs.Discovered{Path: "a.go", Language: "go", ContentHash: "h", SizeBytes: 15})
	if out != outcomeSkipped || facts.File.ParseError != fs.SkipSymlinkEscape {
		t.Fatalf("outcome=%v error=%q, want skipped with %q", out, facts.File.ParseError, fs.SkipSymlinkEscape)
	}
	if len(facts.Content) != 0 {
		t.Fatal("the content outside the root was read")
	}
}

// TestFullBuildStopsAtTheSizeLimitAtReadTime: the file grew past the limit
// after the walk measured it.
func TestFullBuildStopsAtTheSizeLimitAtReadTime(t *testing.T) {
	root := t.TempDir()
	big := make([]byte, fs.DefaultMaxFileSize+10)
	for i := range big {
		big[i] = 'a'
	}
	writeTree(t, root, map[string]string{"a.go": string(big)})
	r := runnerFor(t, root, Options{})

	facts, out := r.processFile(context.Background(), fs.Discovered{Path: "a.go", Language: "go", ContentHash: "h", SizeBytes: 10})
	if out != outcomeSkipped {
		t.Fatalf("outcome = %v, want skipped", out)
	}
	if len(facts.Content) != 0 {
		t.Fatal("an oversized file was buffered")
	}
}

func TestDeferredHashRowsAreHashedByTheReader(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n", "notes.txt": "hello\n"})
	w, err := fs.NewWalker(root, config.Defaults(), fs.WithDeferredHash())
	if err != nil {
		t.Fatal(err)
	}
	ds, err := w.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(w, Options{})
	for _, d := range ds {
		if d.Skipped {
			continue
		}
		facts, _ := r.processFile(context.Background(), d)
		if facts.File.ParseStatus != "skipped" || facts.File.ParseError != fs.SkipBinary {
			if facts.File.ContentHash == "" {
				t.Errorf("%s stored with no hash", d.Path)
			}
		}
	}
}
