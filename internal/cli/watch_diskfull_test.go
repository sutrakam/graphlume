package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// A watcher whose writes find the disk full stops trying, says so once, and
// picks up again by itself when space is freed. Retrying every edit would
// fill the log and spin the disk while nothing can be written.
func TestDiskFullPausesWatcher(t *testing.T) {
	parallelTest(t)
	root := queryFixture(t)
	var full atomic.Bool
	var attempts atomic.Int64
	var free atomic.Uint64
	full.Store(true)
	opts := watchOpts{
		writeFault: func() error {
			attempts.Add(1)
			if full.Load() {
				return fmt.Errorf("commit: %w", &os.PathError{Op: "write", Path: "index.db-wal", Err: syscall.ENOSPC})
			}
			return nil
		},
		freeBytes: func(string) (uint64, error) { return free.Load(), nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g, err := projectGlobal(&Global{cfg: config.Config{RepoRoot: t.TempDir()}}, root)
	if err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() { done <- watchLoopOpts(ctx, g, 20*time.Millisecond, out, out, opts) }()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for !ok() {
			select {
			case err := <-done:
				t.Fatalf("watch stopped while waiting for %s: %v\n%s", what, err, out.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %s; output:\n%s", what, out.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	waitFor("pause message", func() bool { return strings.Contains(out.String(), "disk is full") })

	for i := 0; i < 3; i++ {
		f, err := os.OpenFile(filepath.Join(root, "svc", "unrelated.go"), os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // fixture in t.TempDir
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(f, "\nfunc WhileFull%d() {}\n", i)
		_ = f.Close()
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond) // a few ticks of the paused watcher
	if n := attempts.Load(); n != 1 {
		t.Errorf("%d write attempts while the disk was full, want 1 (the one that found it full)", n)
	}
	if n := strings.Count(out.String(), "disk is full"); n != 1 {
		t.Errorf("pause reported %d times, want once:\n%s", n, out.String())
	}

	full.Store(false)
	free.Store(1 << 30)
	waitFor("resume message", func() bool { return strings.Contains(out.String(), "free again") })
	waitFor("the edits made while full indexed", func() bool {
		got, err := run(t, root, "symbol", "WhileFull2")
		return err == nil && strings.Contains(got, "WhileFull2")
	})
	if n := strings.Count(out.String(), "free again"); n != 1 {
		t.Errorf("resume reported %d times, want once:\n%s", n, out.String())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("watch did not stop")
	}
}

// doctor shows the free space on the volume holding the index, and warns
// when there is not room for a rebuild.
func TestDoctorShowsIndexVolumeFreeSpace(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, IndexFile)
	if err := os.WriteFile(dbPath, make([]byte, 128<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	roomy := diskSpaceCheck(dbPath, func(string) (uint64, error) { return 10 << 30, nil })
	if roomy.Name != "disk" || roomy.Status != "ok" || !strings.Contains(roomy.Detail, "10.0 GiB free") || !strings.Contains(roomy.Detail, dir) {
		t.Errorf("roomy volume: %+v", roomy)
	}
	tight := diskSpaceCheck(dbPath, func(string) (uint64, error) { return 100 << 20, nil })
	if tight.Status != "warn" || tight.Remedy == "" {
		t.Errorf("a volume with less free than the index: %+v", tight)
	}
	full := diskSpaceCheck(dbPath, func(string) (uint64, error) { return 0, nil })
	if full.Status != "fail" || !strings.Contains(full.Detail, "disk_full") {
		t.Errorf("a full volume: %+v", full)
	}

	root := queryFixture(t)
	out, err := run(t, root, "doctor")
	if err != nil && !strings.Contains(out, "disk") {
		t.Fatalf("doctor: %v\n%s", err, out)
	}
	if !strings.Contains(out, "free on the volume holding") {
		t.Errorf("doctor does not show the index volume's free space:\n%s", out)
	}
}
