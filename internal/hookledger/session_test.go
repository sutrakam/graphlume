package hookledger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFocusIsPerSessionAndFile(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	t0 := time.Unix(1_800_000_000, 0)
	key := PathKey("internal/a.go")
	RecordFocus(ctx, root, []Focus{
		{Session: "s1", Time: t0, PathKey: key, Line: 120},
		{Session: "s1", Time: t0, PathKey: key, Line: 400}, // a later item of the same answer
		{Session: "s2", Time: t0, PathKey: key, Line: 7},
	})
	RecordFocus(ctx, root, []Focus{{Session: "s1", Time: t0.Add(time.Minute), PathKey: key, Line: 300}})
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, ok, err := l.LastFocus(ctx, "s1", key, t0)
	if err != nil || !ok || f.Line != 300 {
		t.Fatalf("newest answer's first mention: %+v %v %v", f, ok, err)
	}
	if _, ok, _ := l.LastFocus(ctx, "s1", key, t0.Add(2*time.Minute)); ok {
		t.Fatal("a focus older than the window was returned")
	}
	if _, ok, _ := l.LastFocus(ctx, "s3", key, t0); ok {
		t.Fatal("another session's focus was returned")
	}
}

func TestDeniedReadAndNarrowedUnread(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	t0 := time.Unix(1_800_000_000, 0)
	h := Hash("/repo/big.go")
	Record(ctx, root, Row{Session: "s1", Time: t0, Tool: "Read", Hash: h, Route: RouteRead, Raw: 40000, Compressed: 2000})
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: h, Ranged: true, Rewritten: true})
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := l.DeniedRead(ctx, "s1", h, t0); err != nil || !ok {
		t.Fatalf("denied read: %v %v", ok, err)
	}
	if ok, _ := l.DeniedRead(ctx, "s2", h, t0); ok {
		t.Fatal("another session's deny counted")
	}
	if ok, err := l.NarrowedUnread(ctx, "s1", h); err != nil || !ok {
		t.Fatalf("narrowed and not read in full: %v %v", ok, err)
	}
	_ = l.Close()
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0.Add(time.Second), Hash: h, Bytes: 36000})
	l, _ = OpenReadOnly(ctx, root)
	defer l.Close()
	if ok, _ := l.NarrowedUnread(ctx, "s1", h); ok {
		t.Fatal("a full Read after the narrowed one did not clear the interlock")
	}
	reads, err := l.ReadsSince(ctx, t0)
	if err != nil || len(reads) != 2 || reads[1].Bytes != 36000 || !reads[0].Rewritten {
		t.Fatalf("reads: %+v %v", reads, err)
	}
}

// A ledger written by v1 has no session tables: every question answers "not
// known", never an error that would make the hook fail.
func TestSessionQueriesOnALedgerWithoutTheTables(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	Record(ctx, root, Row{Session: "s", Time: time.Unix(1, 0), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough})
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.ExecContext(ctx, `DROP TABLE hook_focus; DROP TABLE hook_reads`); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.NarrowedUnread(ctx, "s", Hash("x")); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if _, ok, err := l.LastFocus(ctx, "s", PathKey("a"), time.Unix(0, 0)); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	if r, err := l.ReadsSince(ctx, time.Unix(0, 0)); len(r) != 0 || err != nil {
		t.Fatalf("%v %v", r, err)
	}
	_ = l.Close()
}

// The hash of a read file and the mark of a wrapped repeat are kept, and a
// ledger without the columns, as an earlier build wrote it, reads as not known
// and gains them when it is next opened to write.
func TestColumnsAddedToAnEarlierLedger(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	now := time.Now() // an older row is dropped on open
	add := func() {
		t.Helper()
		l, err := Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		if err := l.AddRead(ctx, ReadRow{Session: "s", Time: now, Hash: Hash("a"), Bytes: 1, FileHash: Hash("text")}); err != nil {
			t.Fatal(err)
		}
		if err := l.AddEvent(ctx, Event{Time: now, Source: SourceRepeat, Raw: 2, Shown: 1, Wrapped: true}); err != nil {
			t.Fatal(err)
		}
	}
	last := func(n int) (ReadRow, Event) {
		t.Helper()
		l, err := OpenReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		reads, err1 := l.ReadsSince(ctx, time.Unix(0, 0))
		events, err2 := l.EventsSince(ctx, time.Unix(0, 0))
		if err1 != nil || err2 != nil || len(reads) != n || len(events) != n {
			t.Fatalf("%v %v %+v %+v", err1, err2, reads, events)
		}
		return reads[n-1], events[n-1]
	}
	add()
	if r, e := last(1); r.FileHash != Hash("text") || !e.Wrapped {
		t.Errorf("%+v %+v", r, e)
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.db.ExecContext(ctx, `ALTER TABLE hook_reads DROP COLUMN file_hash; ALTER TABLE hook_repeats DROP COLUMN wrapped; UPDATE schema_version SET version = 6`); err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if r, e := last(1); r.FileHash != "" || e.Wrapped || r.Bytes != 1 || e.Raw != 2 {
		t.Errorf("an earlier ledger: %+v %+v", r, e)
	}
	add()
	if r, e := last(2); r.FileHash != Hash("text") || !e.Wrapped {
		t.Errorf("%+v %+v", r, e)
	}
}

func TestRecordOfARewrittenReadWritesAReadRow(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h := Hash("/r/big.go")
	Record(ctx, root, Row{Session: "s", Time: time.Unix(5, 0), Tool: "Read", Hash: h, Route: RouteRead, Raw: 100, Rewritten: true})
	l, _ := OpenReadOnly(ctx, root)
	defer l.Close()
	if ok, _ := l.NarrowedUnread(ctx, "s", h); !ok {
		t.Fatal("a rewritten Read did not arm the interlock")
	}
}

func TestSearchesSinceGraph(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	now := time.Now()
	for _, k := range []string{"search", "search", "graph", "search", "search", "search"} {
		if err := l.AddSearch(ctx, "s1", now, k); err != nil {
			t.Fatal(err)
		}
	}
	_ = l.AddSearch(ctx, "s2", now, "search")
	if n, err := l.SearchesSinceGraph(ctx, "s1", now); err != nil || n != 3 {
		t.Errorf("s1: %d %v", n, err)
	}
	if n, _ := l.SearchesSinceGraph(ctx, "s2", now); n != 1 {
		t.Errorf("s2: %d", n)
	}
}

// TOK F1: one key for every spelling of a path to the same file.
func TestFileKeyIsOnePerFile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(sub, "a.go")
	if err := os.WriteFile(abs, []byte("package pkg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := Hash(abs) // an absolute, clean path with no link: the key earlier builds kept
	for _, c := range []struct{ base, p string }{
		{root, abs}, {"", abs}, {sub, "a.go"}, {sub, "./a.go"}, {root, "pkg/a.go"}, {root, "pkg/../pkg/a.go"},
		{sub, "../pkg/a.go"}, {root, filepath.Join(root, "pkg", ".", "a.go")},
	} {
		if got := FileKey(c.base, c.p); got != want {
			t.Errorf("FileKey(%q, %q) is not the key of %s", c.base, c.p, abs)
		}
	}
	if FileKey(root, "a.go") == want {
		t.Error("a.go in another directory has the same key")
	}
	// A file not created yet has a key too, the same by either path.
	if FileKey(sub, "new.go") != FileKey(root, filepath.Join(sub, "new.go")) || FileKey(sub, "new.go") != Hash(filepath.Join(sub, "new.go")) {
		t.Error("a missing file's key depends on how it was named")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if FileKey(root, "link/a.go") != want || FileKey(link, "a.go") != want || FileKey(root, "link/new.go") != FileKey(sub, "new.go") {
		t.Error("a path through a linked directory has another key")
	}
}

// TOK F1: a denied Write is on record until the file is narrowed again, and
// does not make the file read.
func TestWriteDeniedSinceTheLastNarrowing(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	t0 := time.Unix(1_800_000_000, 0)
	h := Hash("/repo/big.go")
	narrow := Row{Session: "s1", Time: t0, Tool: "Read", Hash: h, Route: RouteRead, Raw: 100, Rewritten: true}
	Record(ctx, root, narrow)
	state := func() (narrowed, denied bool) {
		t.Helper()
		l, err := OpenReadOnly(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		narrowed, err = l.NarrowedUnread(ctx, "s1", h)
		if err != nil {
			t.Fatal(err)
		}
		if denied, err = l.WriteDenied(ctx, "s1", h); err != nil {
			t.Fatal(err)
		}
		return narrowed, denied
	}
	if n, d := state(); !n || d {
		t.Fatalf("after the narrowing: narrowed %v denied %v", n, d)
	}
	Record(ctx, root, Row{Session: "s1", Time: t0, Tool: "Write", Hash: h, WriteDenied: true})
	Record(ctx, root, Row{Session: "s2", Time: t0, Tool: "Write", Hash: h, WriteDenied: true})
	if n, d := state(); !n || !d {
		t.Fatalf("after the deny: narrowed %v denied %v", n, d)
	}
	// The ranged Read the agent makes next changes nothing.
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: h, Bytes: 10, Ranged: true})
	if n, d := state(); !n || !d {
		t.Fatalf("after a ranged Read: narrowed %v denied %v", n, d)
	}
	// Read whole, then narrowed again: guarded again.
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: h, Bytes: 10})
	if n, _ := state(); n {
		t.Fatal("still narrowed after a whole-file Read")
	}
	Record(ctx, root, narrow)
	if n, d := state(); !n || d {
		t.Fatalf("after the second narrowing: narrowed %v denied %v", n, d)
	}
	// The deny is not a decision of the savings ledger.
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(ctx, time.Unix(0, 0))
	if err != nil || len(rows) != 2 {
		t.Fatalf("hook_rewrites rows: %d %v, want the two narrowed Reads only", len(rows), err)
	}
}
