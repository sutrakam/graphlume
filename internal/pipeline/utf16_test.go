package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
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

// The analysis of a UTF-16 file (tables, routes, configuration keys) is
// placed in the file's own byte columns, as its definitions are: line 1
// starts after the two-byte byte order mark.
func TestUTF16AnalysisRemapped(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"schema.sql": utf16le("CREATE TABLE accounts (id int);\n")})
	r := runnerFor(t, root, Options{})
	found, err := r.walker.Walk(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var d fs.Discovered
	for _, f := range found {
		if filepath.Base(f.Path) == "schema.sql" {
			d = f
		}
	}
	facts, _ := r.processFile(context.Background(), d)
	if len(facts.Analysis.Symbols) == 0 {
		t.Fatalf("no analysis symbols: %+v", facts.Analysis)
	}
	for _, s := range facts.Analysis.Symbols {
		if s.Range.Start.Line == 1 && s.Range.Start.Col != 2 {
			t.Errorf("%s starts at column %d of line 1, want 2 (after the byte order mark)", s.Name, s.Range.Start.Col)
		}
	}
}

// An oversized UTF-16 file is reported at its size on disk, not the size of
// its decoded text.
func TestUTF16OversizedReportsDiskSize(t *testing.T) {
	src := utf16le("package p\n// x\n")
	var facts FileFacts
	facts.File.SizeBytes = int64(len(src))
	text, _ := decodeText([]byte(src))
	markOversized(context.Background(), &facts, text, 4, nil)
	if want := fmt.Sprintf("%d bytes", len(src)); !strings.Contains(facts.File.ParseError, want) {
		t.Fatalf("ParseError %q does not report the %s on disk", facts.File.ParseError, want)
	}
}
