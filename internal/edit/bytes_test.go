package edit

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
)

// Audit 14: every writer in this package (Prepare for a rename, Rewrite for a
// move, PrepareDirect for a whole-file replacement) edits only its span, keeps
// a file's line endings, final newline, BOM and encoding, refuses a file
// changed since it was planned without writing anything, and an undo (a
// failed check) restores the original bytes exactly.
func TestEditsKeepEveryByteOutsideTheSite(t *testing.T) {
	encodings := []struct {
		name string
		body string
	}{
		{"LF", "package app\n\nfunc (r *Repo) Save() {}\n// tail\n"},
		{"CRLF", "package app\r\n\r\nfunc (r *Repo) Save() {}\r\n// tail\r\n"},
		{"no final newline", "package app\n\nfunc (r *Repo) Save() {}\n// tail"},
		{"BOM", "\xEF\xBB\xBFpackage app\n\nfunc (r *Repo) Save() {}\n// tail\n"},
		{"Latin-1", "package app\n\n// caf\xE9 \xFF\nfunc (r *Repo) Save() {} // na\xEFve\n// tail \xA9"},
	}
	// Each writer turns the file's bytes into a Prepared that replaces the
	// identifier on line 3 (line 4 for Latin-1, below).
	writers := []struct {
		name    string
		prepare func(t *testing.T, ed *Editor, body string, line int) Prepared
	}{
		{"rename (Prepare)", func(t *testing.T, ed *Editor, body string, line int) Prepared {
			p, probs, err := ed.Prepare(context.Background(), []FileEdit{editFor("a.go", body, map[int][]int{line: {-1}})})
			if err != nil || len(probs) > 0 || len(p) != 1 {
				t.Fatalf("Prepare: %v %+v", err, probs)
			}
			return p[0]
		}},
		{"move (Rewrite)", func(t *testing.T, ed *Editor, body string, _ int) Prepared {
			f, prob, err := ed.Load("a.go")
			if err != nil || prob != nil {
				t.Fatalf("Load: %v %+v", err, prob)
			}
			p, prob := ed.Rewrite(f, []byte(strings.Replace(body, "Save", "Store", 1)))
			if prob != nil {
				t.Fatalf("Rewrite: %+v", prob)
			}
			return p
		}},
		{"direct (PrepareDirect)", func(t *testing.T, ed *Editor, body string, _ int) Prepared {
			p, probs, err := ed.PrepareDirect(context.Background(), "a.go", afs.HashBytes([]byte(body)),
				[]byte(strings.Replace(body, "Save", "Store", 1)))
			if err != nil || len(probs) > 0 {
				t.Fatalf("PrepareDirect: %v %+v", err, probs)
			}
			return p
		}},
	}
	for _, enc := range encodings {
		line := 3
		if enc.name == "Latin-1" {
			line = 4
		}
		at := strings.Index(enc.body, "Save")
		want := enc.body[:at] + "Store" + enc.body[at+len("Save"):]
		for _, w := range writers {
			t.Run(enc.name+"/"+w.name, func(t *testing.T) {
				ctx := context.Background()

				// Written: only the identifier changed, every other byte kept.
				root := t.TempDir()
				writeFile(t, root, "a.go", enc.body)
				ed := New(root)
				if err := ed.Commit(ctx, []Prepared{w.prepare(t, ed, enc.body, line)}); err != nil {
					t.Fatalf("Commit: %v", err)
				}
				if got := readFile(t, root, "a.go"); got != want {
					t.Errorf("written bytes:\n%q\nwant\n%q", got, want)
				}
				noTempFiles(t, root)

				// Stale: the file is rewritten between the plan and the
				// write. The commit refuses and the outside change survives.
				root = t.TempDir()
				writeFile(t, root, "a.go", enc.body)
				ed = New(root)
				p := w.prepare(t, ed, enc.body, line)
				outside := "package app\n\nfunc Other() {}\nfunc (r *Repo) Save() {}\n"
				writeFile(t, root, "a.go", outside)
				if err := ed.Commit(ctx, []Prepared{p}); !errors.Is(err, ErrStale) {
					t.Fatalf("Commit of a stale file: err = %v, want ErrStale", err)
				}
				if got := readFile(t, root, "a.go"); got != outside {
					t.Errorf("a stale commit changed the file: %q", got)
				}
				noTempFiles(t, root)

				// Undo: the check after the write fails; the original bytes
				// come back exactly.
				root = t.TempDir()
				writeFile(t, root, "a.go", enc.body)
				ed = New(root)
				p = w.prepare(t, ed, enc.body, line)
				err := ed.CommitChecked(ctx, []Prepared{p}, func(context.Context) error { return errors.New("build failed") })
				if !errors.Is(err, ErrCheckFailed) {
					t.Fatalf("CommitChecked: err = %v, want ErrCheckFailed", err)
				}
				if got := readFile(t, root, "a.go"); !bytes.Equal([]byte(got), []byte(enc.body)) {
					t.Errorf("the undo did not restore the original bytes:\n%q\nwant\n%q", got, enc.body)
				}
				noTempFiles(t, root)
			})
		}
	}
}

// A rename's stale guard is the index's hash, checked before anything is
// planned: a file whose bytes differ from what the index read is refused, so
// no site is ever located by the index's lines in a file that has moved on.
func TestPrepareRefusesAFileThatIsNotWhatTheIndexRead(t *testing.T) {
	root := t.TempDir()
	indexed := "package app\n\nfunc (r *Repo) Save() {}\n"
	writeFile(t, root, "a.go", "package app\n\n// Save is a word here.\nfunc (r *Repo) Save() {}\n")
	_, probs, err := New(root).Prepare(context.Background(), []FileEdit{editFor("a.go", indexed, map[int][]int{3: {-1}})})
	if err != nil || len(probs) != 1 || !errors.Is(probs[0].Err, ErrStale) {
		t.Fatalf("Prepare of a file changed since indexing: err=%v problems=%+v, want one ErrStale", err, probs)
	}
	_, probs, err = New(root).PrepareDirect(context.Background(), "a.go", afs.HashBytes([]byte(indexed)), []byte("x"))
	if err != nil || len(probs) != 1 || !errors.Is(probs[0].Err, ErrStale) {
		t.Fatalf("PrepareDirect of a file changed since indexing: err=%v problems=%+v, want one ErrStale", err, probs)
	}
}

// PrepareDirect has no empty-hash bypass: without the index's hash there is
// nothing to say the file is the one the edit was computed from.
func TestPrepareDirectRefusesAnEmptyHash(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.go", "package app\n")
	_, probs, err := New(root).PrepareDirect(context.Background(), "a.go", "", []byte("package b\n"))
	if err != nil || len(probs) != 1 || !errors.Is(probs[0].Err, ErrStale) {
		t.Fatalf("PrepareDirect with no hash: err=%v problems=%+v, want one ErrStale", err, probs)
	}
	if readFile(t, root, "a.go") != "package app\n" {
		t.Error("the file changed")
	}
}
