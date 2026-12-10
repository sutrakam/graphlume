package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/autorun"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// corruptIndex overwrites the index with bytes SQLite cannot read, as a disk
// fault or a half-written copy leaves it.
func corruptIndex(t *testing.T, root string) string {
	t.Helper()
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Remove(dbPath + ext)
	}
	if err := os.WriteFile(dbPath, []byte(strings.Repeat("not a database page ", 512)), 0o600); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func damagedCopies(t *testing.T, dbPath string) []string {
	t.Helper()
	m, err := filepath.Glob(dbPath + ".damaged-*")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range m {
		if !strings.HasSuffix(p, "-wal") && !strings.HasSuffix(p, "-shm") {
			out = append(out, p)
		}
	}
	return out
}

func selfHealFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/sh\n\ngo 1.22\n",
		"a.go":   "package sh\n\nfunc A() int { return B() }\n\nfunc B() int { return 1 }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// A hook's pass that finds the index damaged moves it aside, builds a new
// one and says so in status: nobody is at a terminal to run init.
func TestAutoIndexSelfHeals(t *testing.T) {
	parallelTest(t)
	root := selfHealFixture(t)
	dbPath := corruptIndex(t, root)
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if got := damagedCopies(t, dbPath); len(got) != 1 {
		t.Fatalf("damaged copies = %v, want the damaged index set aside once", got)
	}
	if r := autorun.Read(filepath.Join(root, IndexDir)); r == nil || !r.OK {
		t.Fatalf("pass after self-heal = %+v, want ok", r)
	}
	if h := autorun.ReadSelfHeal(filepath.Join(root, IndexDir)); h == nil || !strings.Contains(h.Detail, ".damaged-") {
		t.Fatalf("self-heal record = %+v, want one naming the backup", h)
	}
	out, err := run(t, root, "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if !strings.Contains(out, "self-healed") {
		t.Errorf("status does not show the self-heal:\n%s", out)
	}
	if out, err := run(t, root, "search", "B"); err != nil || !strings.Contains(out, "B") {
		t.Errorf("rebuilt index does not answer: %v\n%s", err, out)
	}
}

// A file that keeps going bad (a failing disk) is not rebuilt in a loop:
// one self-heal a day, then the pass fails and status says so.
func TestSelfHealOncePerDay(t *testing.T) {
	parallelTest(t)
	root := selfHealFixture(t)
	metaDir := filepath.Join(root, IndexDir)
	if err := autorun.WriteSelfHeal(metaDir, time.Now().Add(-time.Hour), "earlier"); err != nil {
		t.Fatal(err)
	}
	dbPath := corruptIndex(t, root)
	_, _ = run(t, root, "auto-index")
	if got := damagedCopies(t, dbPath); len(got) != 0 {
		t.Fatalf("healed again within a day: %v", got)
	}
	if r := autorun.Read(metaDir); r == nil || r.OK {
		t.Fatalf("pass = %+v, want a failure once the daily self-heal is spent", r)
	}

	if err := autorun.WriteSelfHeal(metaDir, time.Now().Add(-25*time.Hour), "yesterday"); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	if got := damagedCopies(t, dbPath); len(got) != 1 {
		t.Fatalf("damaged copies = %v, want one after a day has passed", got)
	}
}

// A watcher that starts on a damaged index sets it aside, builds a new one
// and watches, as a hook's pass does.
func TestWatchSelfHeals(t *testing.T) {
	parallelTest(t)
	root := selfHealFixture(t)
	dbPath := corruptIndex(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g, err := projectGlobal(&Global{cfg: config.Config{RepoRoot: t.TempDir()}}, root)
	if err != nil {
		t.Fatal(err)
	}
	g.Quiet = true
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- watchLoopOpts(ctx, g, 20*time.Millisecond, out, out, watchOpts{}) }()
	deadline := time.Now().Add(60 * time.Second)
	for {
		got, err := run(t, root, "search", "B")
		if err == nil && strings.Contains(got, "B") && len(damagedCopies(t, dbPath)) == 1 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("watch stopped: %v\n%s", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("watch did not heal the index: %v\n%s\n%s", err, got, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if h := autorun.ReadSelfHeal(filepath.Join(root, IndexDir)); h == nil {
		t.Error("no self-heal record")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop")
	}
}
