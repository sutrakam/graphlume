package hookledger

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func spoolRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".graphlume"), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

// A spooled row opens no database, and the next reader of the ledger sees
// it: the row, and the session rows Record would have written with it.
func TestSpoolIsMovedInByTheNextOpen(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	now, code := time.Unix(1_800_000_000, 0), 2
	rows := []Row{
		{Session: "s-1", Time: now, Tool: "Bash", Hash: Hash("ls"), Route: RoutePassthrough},
		{Session: "s-1", Time: now.Add(time.Second), Tool: "Grep", Hash: Hash("Name"), Route: RouteGrep, Raw: 900, Compressed: 100, Search: true},
		{Session: "s-1", Time: now.Add(2 * time.Second), Tool: "Read", Hash: Hash("a.go"), Route: RouteRead, Raw: 5000, Rewritten: true},
		{Session: "s-1", Time: now.Add(3 * time.Second), Tool: "Bash", Hash: Hash("go test"), Route: RouteWrap, Raw: 10, Compressed: 4, ExitCode: &code, TeePath: "x.log"},
	}
	for _, r := range rows {
		if !Spool(root, r) {
			t.Fatalf("row %+v was not spooled", r)
		}
	}
	if _, err := os.Stat(Path(root)); err == nil {
		t.Fatal("spooling a row opened hooks.db")
	}

	l, err := OpenReadOnly(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got, err := l.Since(ctx, now)
	if err != nil || len(got) != len(rows) {
		t.Fatalf("%d rows, %v; want the %d spooled", len(got), err, len(rows))
	}
	for i, g := range got {
		w := rows[i]
		if g.Tool != w.Tool || g.Hash != w.Hash || g.Route != w.Route || g.Raw != w.Raw || g.Compressed != w.Compressed || !g.Time.Equal(w.Time) {
			t.Errorf("row %d read back %+v, want %+v", i, g, w)
		}
	}
	if got[3].ExitCode == nil || *got[3].ExitCode != 2 || got[3].TeePath != "x.log" {
		t.Errorf("exit code and log path lost: %+v", got[3])
	}
	// The narrowed Read armed the Write interlock, and the Grep counts as a
	// search, exactly as Record leaves them.
	if ok, err := l.NarrowedUnread(ctx, "s-1", Hash("a.go")); err != nil || !ok {
		t.Errorf("narrowed Read not recorded: %v %v", ok, err)
	}
	if n, err := l.SearchesSinceGraph(ctx, "s-1", now.Add(time.Minute)); err != nil || n != 1 {
		t.Errorf("searches = %d, %v; want 1", n, err)
	}
	if fi, err := os.Stat(SpoolPath(root)); err != nil || fi.Size() != 0 {
		t.Errorf("the spool was not emptied: %v", err)
	}
	// Moved once: a second open adds nothing.
	l2, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if again, _ := l2.Since(ctx, now); len(again) != len(rows) {
		t.Errorf("%d rows after a second open, want %d", len(again), len(rows))
	}
}

// A row written straight to the ledger after a spooled one lands after it,
// so "searches since the last GraphLume call" still counts in order.
func TestSpooledRowsComeBeforeLaterDirectRows(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	now := time.Now()
	Spool(root, Row{Session: "s", Time: now, Tool: "Grep", Hash: Hash("a"), Route: RoutePassthrough, Search: true})
	Spool(root, Row{Session: "s", Time: now, Tool: "Grep", Hash: Hash("b"), Route: RoutePassthrough, Search: true})
	RecordGraph(ctx, root, "s", now)
	Spool(root, Row{Session: "s", Time: now, Tool: "Grep", Hash: Hash("c"), Route: RoutePassthrough, Search: true})
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if n, err := l.SearchesSinceGraph(ctx, "s", now); err != nil || n != 1 {
		t.Fatalf("searches since the graph call = %d, %v; want the 1 made after it", n, err)
	}
}

// Appends from many processes' worth of goroutines while the ledger is being
// opened lose nothing and duplicate nothing.
func TestSpoolConcurrentAppendsAndMoves(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	const writers, each = 8, 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	kept := 0
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if Spool(root, Row{Session: "s", Time: time.Unix(1_800_000_000, 0), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough}) {
					mu.Lock()
					kept++
					mu.Unlock()
				}
			}
		}()
	}
	stop := make(chan struct{})
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if l, err := Open(ctx, root); err == nil {
				_ = l.Close()
			}
		}
	}()
	wg.Wait()
	close(stop)
	<-moved
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(ctx, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != kept || kept == 0 {
		t.Fatalf("%d rows in the ledger, %d appends reported kept", len(rows), kept)
	}
}

// The spool is written, so a link in its place is refused, and a project
// without a .graphlume directory gets none.
func TestSpoolRefusesLinksAndMissingDirectory(t *testing.T) {
	if Spool(t.TempDir(), Row{Time: time.Now(), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough}) {
		t.Fatal("spooled into a project with no .graphlume directory")
	}
	root := spoolRoot(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, SpoolPath(root)); err != nil {
		t.Skip("no symlinks here")
	}
	if Spool(root, Row{Time: time.Now(), Tool: "Bash", Hash: Hash("x"), Route: RoutePassthrough}) {
		t.Fatal("spooled through a link")
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("the link's target was written")
	}
}

// A line that is not a row is skipped, and the rows around it are kept.
func TestSpoolSkipsACorruptLine(t *testing.T) {
	ctx, root := context.Background(), spoolRoot(t)
	Spool(root, Row{Time: time.Unix(1_800_000_000, 0), Tool: "Bash", Hash: Hash("a"), Route: RoutePassthrough})
	f, err := os.OpenFile(SpoolPath(root), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{not json\n")
	_ = f.Close()
	Spool(root, Row{Time: time.Unix(1_800_000_001, 0), Tool: "Bash", Hash: Hash("b"), Route: RoutePassthrough})
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if rows, _ := l.Since(ctx, time.Unix(0, 0)); len(rows) != 2 {
		t.Fatalf("%d rows, want the 2 valid ones", len(rows))
	}
}

// When the ledger takes no write (time is up before the first row), the
// spool is left as it was for the next open.
func TestSpoolIsKeptWhenTheLedgerTakesNoWrite(t *testing.T) {
	root := spoolRoot(t)
	for _, h := range []string{"a", "b", "c"} {
		Spool(root, Row{Time: time.Unix(1_800_000_000, 0), Tool: "Bash", Hash: Hash(h), Route: RoutePassthrough})
	}
	l, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if rows, _ := l.Since(context.Background(), time.Unix(0, 0)); len(rows) != 3 {
		t.Fatalf("%d rows, want 3", len(rows))
	}
	for _, h := range []string{"d", "e"} {
		Spool(root, Row{Time: time.Unix(1_800_000_001, 0), Tool: "Bash", Hash: Hash(h), Route: RoutePassthrough})
	}
	before, _ := os.ReadFile(SpoolPath(root))
	done, cancel := context.WithCancel(context.Background())
	cancel()
	l.drain(done, root)
	after, _ := os.ReadFile(SpoolPath(root))
	if len(before) == 0 || string(after) != string(before) {
		t.Fatalf("the spool changed though nothing could be written:\nbefore %q\nafter  %q", before, after)
	}
	l.drain(context.Background(), root)
	if rows, _ := l.Since(context.Background(), time.Unix(0, 0)); len(rows) != 5 {
		t.Fatalf("%d rows after the next move, want 5", len(rows))
	}
}
