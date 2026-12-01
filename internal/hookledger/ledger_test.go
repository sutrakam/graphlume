package hookledger

import (
	"context"
	"errors"
	"io/fs"
	"os"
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
