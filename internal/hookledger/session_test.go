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
