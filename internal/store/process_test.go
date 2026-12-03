package store

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// OFDLocking must be switched before the process's first database lock, and
// this test binary has opened databases long before any test runs. So the
// check runs in a child process that does nothing else first.
func TestConfigureProcessBeforeFirstOpen(t *testing.T) {
	if os.Getenv("GRAPHLUME_STORE_PROCESS_HELPER") == "1" {
		s := ConfigureProcess(ProcessOptions{OFDLocking: true, Fdatasync: true})
		ctx := context.Background()
		db, err := Open(ctx, Options{Path: filepath.Join(os.Getenv("GRAPHLUME_STORE_PROCESS_DIR"), "p.db")})
		if err != nil {
			fmt.Println("RESULT open:", err)
			os.Exit(0)
		}
		_, err = db.ExecContext(ctx, `CREATE TABLE t (x)`)
		_ = db.Close()
		fmt.Printf("RESULT ofd=%v fdatasync=%v err=%v notes=%d\n", s.OFDLocking, s.Fdatasync, err, len(s.Notes))
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfigureProcessBeforeFirstOpen$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_STORE_PROCESS_HELPER=1", "GRAPHLUME_STORE_PROCESS_DIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	want := "RESULT ofd=false fdatasync=false err=<nil> notes=2"
	switch runtime.GOOS {
	case "linux":
		want = "RESULT ofd=true fdatasync=true err=<nil> notes=0"
	case "freebsd", "netbsd", "illumos", "openbsd":
		want = "RESULT ofd=false fdatasync=true err=<nil> notes=1"
	}
	if !strings.Contains(string(out), want) {
		t.Fatalf("got\n%s\nwant a line %q", out, want)
	}
}

func TestCheckpointFullFsyncReachesWritableConnections(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("checkpoint_fullfsync is set on macOS only")
	}
	t.Cleanup(func() { checkpointFullFsync.Store(false) })
	checkpointFullFsync.Store(true)
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "c.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 16; i++ {
		var on int
		if err := db.QueryRowContext(ctx, `PRAGMA checkpoint_fullfsync`).Scan(&on); err != nil {
			t.Fatal(err)
		}
		if on != 1 {
			t.Fatalf("checkpoint_fullfsync = %d on a pooled connection, want 1", on)
		}
	}
}
