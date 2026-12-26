package hookledger

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func countRows(t *testing.T, l *Ledger, table string) int {
	t.Helper()
	var n int
	if err := l.db.QueryRowContext(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func openLedger(t *testing.T, root string) *Ledger {
	t.Helper()
	l, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// What only a running session is asked about goes after a day, on the next
// open and with no wrapped command; what the savings are counted from stays
// its ninety days.
func TestOpenDropsOldSessionRowsAndKeepsTheSavings(t *testing.T) {
	ctx, root, now := context.Background(), t.TempDir(), time.Now()
	l := openLedger(t, root)
	fill := func(at time.Time) {
		t.Helper()
		if err := l.AddFocus(ctx, []Focus{{Session: "s", Time: at, PathKey: PathKey("a.go"), Line: 1}, {Session: "s", Time: at, PathKey: PathKey("b.go"), Line: 2}}); err != nil {
			t.Fatal(err)
		}
		if err := l.AddRead(ctx, ReadRow{Session: "s", Time: at, Hash: Hash("a.go"), Bytes: 7, Part: Part{Offset: 1, Limit: 2, Hash: Hash("text")}}); err != nil {
			t.Fatal(err)
		}
		if err := l.AddSearch(ctx, "s", at, SearchKindSearch); err != nil {
			t.Fatal(err)
		}
		if err := l.Add(ctx, Row{Session: "s", Time: at, Tool: "Bash", Hash: Hash("x"), Route: RouteWrap, Raw: 100, Compressed: 10}); err != nil {
			t.Fatal(err)
		}
		for _, src := range []string{SourceRepeat, "read_symbol"} {
			if err := l.AddEvent(ctx, Event{Time: at, Source: src, Raw: 50, Shown: 5}); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill(now.AddDate(0, 0, -KeepDays-2))
	fill(now.AddDate(0, 0, -KeepDays+2))
	fill(now.Add(-sessionKeep - time.Hour))
	fill(now.Add(-SessionWindow))
	fill(now)

	l = openLedger(t, root)
	for table, want := range map[string]int{
		"hook_focus": 4, "hook_shown": 2, "hook_searches": 2,
		"hook_reads": 4, "hook_rewrites": 4, "hook_repeats": 4, "telemetry_events": 4,
	} {
		if n := countRows(t, l, table); n != want {
			t.Errorf("%s holds %d rows after an open, want %d", table, n, want)
		}
	}
	if n, err := l.SearchesSinceGraph(ctx, "s", now); err != nil || n != 2 {
		t.Errorf("searches in the session window = %d, %v; want 2", n, err)
	}
}

// One open drops a bounded number of rows, and the next ones the rest.
func TestAnOpenDropsABoundedNumberOfRows(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	l := openLedger(t, root)
	old := time.Now().AddDate(0, 0, -10).Unix()
	if _, err := l.db.ExecWrite(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO hook_focus (session_id, ts, path_hash, line) SELECT 's', ?, ?, i FROM n`, 2*pruneOnOpen+10, old, PathKey("a.go")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{pruneOnOpen + 10, 10, 0, 0} {
		if n := countRows(t, openLedger(t, root), "hook_focus"); n != want {
			t.Fatalf("%d rows after an open, want %d", n, want)
		}
	}
	// Prune has no such bound.
	if _, err := l.db.ExecWrite(ctx, `
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO hook_focus (session_id, ts, path_hash, line) SELECT 's', ?, ?, i FROM n`, pruneBatch+10, old, PathKey("a.go")); err != nil {
		t.Fatal(err)
	}
	if err := l.Prune(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, l, "hook_focus"); n != 0 {
		t.Errorf("%d old rows after Prune", n)
	}
}

// Spooled rows are moved many to a transaction, once each and in order. A
// commit per row rewrites the same pages for each, which the log shows.
func TestSpooledRowsAreMovedInBatches(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	now := time.Now().Truncate(time.Second)
	const rows = drainBatch + 100
	// One append makes the spool; the rest is written as appends leave it.
	if !Spool(root, Row{Session: "s", Time: now, Tool: "Grep", Hash: Hash("x"), Route: RouteGrep, Raw: 1000, Search: true}) {
		t.Fatal("not spooled")
	}
	line, err := os.ReadFile(SpoolPath(root))
	if err != nil {
		t.Fatal(err)
	}
	var all []byte
	for i := range rows {
		all = append(all, bytes.Replace(line, []byte(":1000,"), fmt.Appendf(nil, ":%d,", 1000+i), 1)...)
	}
	if err := os.WriteFile(SpoolPath(root), all, 0o600); err != nil {
		t.Fatal(err)
	}
	l := openLedger(t, root)
	got, err := l.Since(ctx, now)
	if err != nil || len(got) != rows {
		t.Fatalf("%d rows, %v; want %d", len(got), err, rows)
	}
	for i, r := range got {
		if r.Raw != int64(1000+i) {
			t.Fatalf("row %d is the one spooled at %d", i, r.Raw-1000)
		}
	}
	if n := countRows(t, l, "hook_searches"); n != rows {
		t.Errorf("%d searches, want %d", n, rows)
	}
	fi, err := os.Stat(filepath.Join(root, ".graphlume", File+"-wal"))
	if err != nil {
		t.Fatal(err)
	}
	if limit := int64(rows * 4096); fi.Size() > limit {
		t.Errorf("the log took %d bytes for %d rows, over a page each (%d)", fi.Size(), rows, limit)
	}
	if fi, err := os.Stat(SpoolPath(root)); err != nil || fi.Size() != 0 {
		t.Errorf("the spool was not emptied: %v", err)
	}
}

// A row the ledger refuses is dropped, and the rows of its batch are kept.
func TestARefusedSpooledRowLosesOnlyItself(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	now := time.Now()
	for _, r := range []Row{
		{Time: now, Tool: "Bash", Hash: Hash("a"), Route: RoutePassthrough},
		{Time: now, Tool: "Bash", Hash: "not a hash", Route: RoutePassthrough},
		{Time: now, Tool: "Bash", Hash: Hash("b"), Route: "no such route"},
		{Time: now, Tool: "Bash", Hash: Hash("c"), Route: RoutePassthrough},
	} {
		if !Spool(root, r) {
			t.Fatal("not spooled")
		}
	}
	got, err := openLedger(t, root).Since(ctx, time.Unix(0, 0))
	if err != nil || len(got) != 2 || got[0].Hash != Hash("a") || got[1].Hash != Hash("c") {
		t.Fatalf("rows = %+v, %v; want the two the ledger takes", got, err)
	}
}
