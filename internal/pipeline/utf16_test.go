package pipeline

import (
	"context"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func utf16le(s string) string {
	b := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}

// A UTF-16 source file (byte order mark) is indexed, not skipped as binary:
// its definitions are found, at the line and byte column of the file itself,
// its text is searchable as UTF-8, and its hash is of the bytes on disk.
func TestUTF16FileIndexed(t *testing.T) {
	root := t.TempDir()
	src := "package p\n// \U0001F600\nfunc Wide() {}\n"
	raw := utf16le(src)
	writeTree(t, root, map[string]string{"wide.go": raw})
	r := runnerFor(t, root, Options{})

	found, err := r.walker.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var d fs.Discovered
	for _, f := range found {
		if filepath.Base(f.Path) == "wide.go" {
			d = f
		}
	}
	if d.Skipped {
		t.Fatalf("wide.go skipped: %s", d.SkipReason)
	}
	facts, out := r.processFile(context.Background(), d)
	if out != outcomeIndexed {
		t.Fatalf("outcome = %v, want indexed (%s)", out, facts.File.ParseError)
	}
	if string(facts.Content) != src {
		t.Errorf("Content = %q, want the UTF-8 text %q", facts.Content, src)
	}
	if facts.File.ContentHash != fs.HashBytes([]byte(raw)) {
		t.Error("the hash is not of the bytes on disk")
	}
	for _, s := range facts.Symbols {
		if s.Name == "Wide" {
			if s.Range.Start.Line != 3 {
				t.Errorf("Wide starts on line %d, want 3", s.Range.Start.Line)
			}
			return
		}
	}
	t.Fatalf("Wide not found in %+v", facts.Symbols)
}
