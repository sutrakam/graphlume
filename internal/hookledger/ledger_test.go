package hookledger

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	if _, err := OpenReadOnly(ctx, root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a missing ledger: %v", err)
	}
	now, code := time.Unix(1_800_000_000, 0), 3
	want := Row{Session: "s-1", Time: now, Tool: "Bash", Hash: Hash("go test"), Route: RouteWrap, Raw: 10, Compressed: 4, ExitCode: &code, TeePath: "x.log"}
	Record(ctx, root, want)
	Record(ctx, root, Row{Session: "../;x" + strings.Repeat("y", 100), Time: now, Tool: "Read", Hash: Hash("f"), Route: RouteRead})
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.Since(ctx, now)
	if err != nil || len(got) != 2 {
		t.Fatalf("%d rows, %v", len(got), err)
	}
	g := got[0]
	if g.Session != want.Session || g.Hash != want.Hash || g.Raw != 10 || g.Compressed != 4 || g.ExitCode == nil || *g.ExitCode != 3 || g.TeePath != "x.log" {
		t.Errorf("read back %+v", g)
	}
	if got[1].ExitCode != nil || len(got[1].Session) != maxSession || strings.ContainsAny(got[1].Session, "./;") {
		t.Errorf("read back %+v", got[1])
	}
	if q, j, err := l.Health(ctx); err != nil || q != "ok" || j != "wal" {
		t.Errorf("health %q %q %v", q, j, err)
	}
	if r, _ := l.Since(ctx, now.Add(time.Second)); len(r) != 0 {
		t.Errorf("%d rows after the last one", len(r))
	}
}

func TestPruneDropsOldRowsOnly(t *testing.T) {
	ctx, root, now := context.Background(), t.TempDir(), time.Now()
	for _, age := range []int{0, KeepDays - 1, KeepDays + 1} {
		Record(ctx, root, Row{Time: now.AddDate(0, 0, -age), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough})
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Prune(ctx, now); err != nil {
		t.Fatal(err)
	}
	if rows, _ := l.Since(ctx, time.Unix(0, 0)); len(rows) != 2 {
		t.Errorf("%d rows left, want 2", len(rows))
	}
}

// Twenty writers, each a process's worth of work: open, write, close. A row
// may be dropped under contention; nothing may hang, race or corrupt the file.
func TestTwentyConcurrentWriters(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	Record(ctx, root, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("first"), Route: RoutePassthrough})
	start := time.Now()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				Record(ctx, root, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("c"), Route: RouteWrap})
			}
		}()
	}
	wg.Wait()
	if d := time.Since(start); d > time.Minute {
		t.Errorf("200 writes took %s", d)
	}
	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(ctx, time.Unix(0, 0))
	if err != nil || len(rows) < 2 || len(rows) > 201 {
		t.Errorf("%d rows, %v", len(rows), err)
	}
	if q, _, err := l.Health(ctx); err != nil || q != "ok" {
		t.Errorf("quick_check %q %v", q, err)
	}
}

// One open ledger written from twenty goroutines at once: the pool's
// connections contend for the same file, and no row may be lost to a race.
func TestTwentyGoroutinesOneLedger(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Add(ctx, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("c"), Route: RouteWrap}) == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	rows, err := l.Since(ctx, time.Unix(0, 0))
	if err != nil || len(rows) != ok || ok == 0 {
		t.Errorf("%d rows for %d successful writes, %v", len(rows), ok, err)
	}
}

// The ledger must have nowhere to keep a command. A secret in one is looked
// for in every byte of every file the ledger wrote.
func TestTheFileHoldsNoCommandText(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	const secret = "curl -H 'Authorization: Bearer hunter2hunter2'"
	Record(ctx, root, Row{Session: "s", Time: time.Now(), Tool: "Bash", Hash: Hash(secret), Route: RoutePassthrough})
	entries, err := os.ReadDir(root + "/.graphlume")
	if err != nil || len(entries) == 0 {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, _ := os.ReadFile(root + "/.graphlume/" + e.Name())
		if strings.Contains(string(b), "hunter2") {
			t.Errorf("%s holds the command", e.Name())
		}
	}
}

func BenchmarkRecord(b *testing.B) {
	ctx, root := context.Background(), b.TempDir()
	for b.Loop() {
		Record(ctx, root, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("c"), Route: RouteWrap})
	}
}

// A checkout can hold a link where the ledger goes. Following one would write
// this package's tables into someone else's database.
func TestTheLedgerIsNotWrittenThroughLinks(t *testing.T) {
	ctx := context.Background()
	row := Row{Time: time.Now(), Tool: "Bash", Hash: Hash("c"), Route: RoutePassthrough}
	outside := t.TempDir()
	for _, name := range []string{".graphlume", ".graphlume/hooks.db", ".graphlume/hooks.db-wal", ".graphlume/hooks.db-shm"} {
		root := t.TempDir()
		link := root + "/" + name
		if name != ".graphlume" {
			if err := os.Mkdir(root+"/.graphlume", 0o700); err != nil {
				t.Fatal(err)
			}
		}
		target := outside + "/" + strings.ReplaceAll(name, "/", "_")
		if name == ".graphlume" {
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(target, link); err != nil {
			t.Skip("no symbolic links")
		}
		Record(ctx, root, row)
		if _, err := Open(ctx, root); err == nil {
			t.Errorf("%s: opened through a link", name)
		}
		if fi, err := os.Stat(target); err == nil && !fi.IsDir() {
			t.Errorf("%s: wrote %s", name, target)
		}
		if e, _ := os.ReadDir(target); len(e) != 0 {
			t.Errorf("%s: wrote into the linked directory", name)
		}
	}
}

// SQLite reads these in a file name as something else, and would put the
// ledger beside the project instead of in it.
func TestAPathSQLiteWouldMisreadIsRefused(t *testing.T) {
	for _, c := range []string{"q?x", "a#b", "p%20q"} {
		parent := t.TempDir()
		root := parent + "/" + c
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Skip()
		}
		Record(context.Background(), root, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("c"), Route: RoutePassthrough})
		if e, _ := os.ReadDir(parent); len(e) != 1 {
			t.Errorf("%s: %d entries beside the project", c, len(e))
		}
	}
}

func TestAnEmptyLedgerFileIsReplaced(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	if err := os.Mkdir(root+"/.graphlume", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(root), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(Path(root), old, old); err != nil {
		t.Fatal(err)
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
}

// TestEventsRoundTrip: an event comes back as written, one older than the
// window does not, and Prune removes it.
func TestEventsRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".graphlume"), 0o750); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(time.Now().Unix(), 0)
	want := Event{Time: now, Source: SourceReadSymbol, PathKey: PathKey("a/b.go"), Raw: 9000, Shown: 400}
	for _, e := range []Event{want, {Time: now.AddDate(0, 0, -KeepDays-1), Source: SourceSandboxQuery, Shown: 7}} {
		if err := RecordEvent(ctx, root, e); err != nil {
			t.Fatal(err)
		}
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.EventsSince(ctx, now.Add(-time.Hour))
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := l.Prune(ctx, now); err != nil {
		t.Fatal(err)
	}
	if got, err := l.EventsSince(ctx, time.Unix(0, 0)); err != nil || len(got) != 1 {
		t.Errorf("after Prune: %+v, %v", got, err)
	}
	if err := l.AddEvent(ctx, Event{Time: now, Source: "other"}); err == nil {
		t.Error("an unknown source was stored")
	}
}
