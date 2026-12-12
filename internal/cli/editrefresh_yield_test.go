package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// A background re-index of a large edit holds reindex.lock across many steps.
// A command waiting for the lock must not wait out all of them: the pass
// stops between steps, releases the lock, and leaves the rest for the next
// check, which finishes it once the command is done.
func TestABackgroundReindexStepsAsideForAWaitingCommand(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/edit\n\ngo 1.22\n",
		"a.go":   "package edit\n\nfunc Alpha() int { return 1 }\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	lockPath := filepath.Join(root, IndexDir, "reindex.lock")
	r := newEditRefresher(g, dbPath)
	r.maxFiles, r.chunk, r.syncBudget = 2, 1, 0
	// The first step waits for the test; every later one waits until the
	// test has checked the lock, so a pass that does not step aside holds
	// the lock for as long as the test looks, however loaded the machine.
	gate, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	letGo := func() { releaseOnce.Do(func() { close(release) }) }
	var calls atomic.Int32
	r.beforeChunk = func() {
		if calls.Add(1) == 1 {
			<-gate
			return
		}
		<-release
	}
	defer r.Close()
	defer letGo()

	more := map[string]string{}
	for _, n := range []string{"b", "c", "d", "e", "f", "g"} {
		more[n+".go"] = "package edit\n\nfunc " + strings.ToUpper(n) + "() int { return 1 }\n"
	}
	writeFiles(t, root, more)

	ctx := context.Background()
	if first := r.Refresh(ctx); first.Err != nil || first.Pending != 4 {
		t.Fatalf("first call: %+v; want 4 pending in the background", first)
	}
	// A command announces its wait, as lockIndexFair does.
	announce, err := commandQueue(lockPath).Enter(prioImport)
	if err != nil {
		t.Fatal(err)
	}
	close(gate)

	var lockErr error
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var l *fs.FileLock
		if l, lockErr = fs.TryLock(lockPath); lockErr == nil {
			_ = l.Unlock()
			break
		}
	}
	if lockErr != nil {
		t.Fatalf("the background pass kept reindex.lock while a command waited: %v", lockErr)
	}
	if n := countSingleLetterGoFiles(t, dbPath); n >= 7 {
		t.Fatalf("the pass indexed all %d files before letting the command in", n)
	}
	announce.Leave()
	letGo()

	// With the command gone, the next checks finish the rest.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if out := r.Refresh(ctx); out.Err == nil && out.Pending == 0 {
			if n := countSingleLetterGoFiles(t, dbPath); n == 7 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("after the command left, %d of 7 files are indexed", countSingleLetterGoFiles(t, dbPath))
}

func countSingleLetterGoFiles(t *testing.T, dbPath string) int {
	t.Helper()
	db, err := openReadOnly(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM files WHERE path LIKE '_.go'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
