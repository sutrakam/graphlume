package store

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Crash recovery of Compact: each incremental_vacuum statement is its own
// write, so a crash between two of them, or before the checkpoint, must leave
// a file that opens, holds every row it held, and compacts to the end when
// asked again. It is given all the time it needs: a slow machine otherwise
// stops short of the end.

const envCompactChild = "GRAPHLUME_COMPACT_CRASH_DB"

// keepSum is a digest of the rows that must survive a compaction.
func keepSum(t *testing.T, db *DB) string {
	t.Helper()
	var n int
	var sum string
	if err := db.QueryRowContext(context.Background(),
		`SELECT count(*), coalesce(sum(length(b) * id), 0) FROM keep`).Scan(&n, &sum); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%d/%s", n, sum)
}

// compactFixture is an index file with about 24 MiB on the free list (three
// incremental_vacuum statements) and a table of rows that must survive.
func compactFixture(t *testing.T) (path, sum string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "idx.db")
	db, err := Open(context.Background(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE keep(id INTEGER PRIMARY KEY, b BLOB)`); err != nil {
		t.Fatal(err)
	}
	fillAndFree(t, db, 12)
	if _, err := db.ExecContext(ctx, `WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM c WHERE i < 2000)
		INSERT INTO keep SELECT i, randomblob(i % 700) FROM c`); err != nil {
		t.Fatal(err)
	}
	fillAndFree(t, db, 12)
	sum = keepSum(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path, sum
}

// TestCompactCrashChild is the compacting process TestCompactCrashRecovery
// crashes.
func TestCompactCrashChild(t *testing.T) {
	path := os.Getenv(envCompactChild)
	if path == "" {
		t.Skip("run by TestCompactCrashRecovery")
	}
	db, err := Open(context.Background(), Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := compact(context.Background(), db, 0, 0, time.Hour); err != nil {
		t.Fatal(err)
	}
}

func compactChild(t *testing.T, path, crashpoint string) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCompactCrashChild$", "-test.count=1") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(), envCompactChild+"="+path, EnvCrashpoint+"="+crashpoint)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ee.ExitCode() != CrashExitCode {
			t.Logf("compact child (%s) exited %d:\n%s", crashpoint, ee.ExitCode(), out)
		}
		return ee.ExitCode()
	default:
		t.Fatalf("compact child: %v\n%s", err, out)
		return -1
	}
}

func TestCompactCrashRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the compaction in child processes")
	}
	path, _ := compactFixture(t)
	list := filepath.Join(t.TempDir(), "boundaries.txt")
	if code := compactChild(t, path, "list:"+list); code != 0 {
		t.Fatalf("listing boundaries: exit %d", code)
	}
	f, err := os.Open(list) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatalf("the compaction passed no boundary: %v", err)
	}
	count := map[string]int{}
	var order []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if count[sc.Text()] == 0 {
			order = append(order, sc.Text())
		}
		count[sc.Text()]++
	}
	_ = f.Close()
	if count["store.compact|pre-stmt"] < 2 {
		t.Fatalf("boundaries %v: want an incremental_vacuum boundary per chunk", count)
	}
	for _, b := range order {
		for n := 1; n <= count[b]; n++ {
			t.Run(fmt.Sprintf("%s|%d", b, n), func(t *testing.T) {
				t.Parallel()
				path, sum := compactFixture(t)
				if code := compactChild(t, path, fmt.Sprintf("%s|%d", b, n)); code != CrashExitCode {
					t.Fatalf("child exited %d, want the crash point's %d", code, CrashExitCode)
				}
				ctx := context.Background()
				db, err := Open(ctx, Options{Path: path})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = db.Close() }()
				var ic string
				if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
					t.Fatalf("integrity_check = %q, %v", ic, err)
				}
				if got := keepSum(t, db); got != sum {
					t.Fatalf("rows after the crash = %s, want %s", got, sum)
				}
				if _, err := compact(ctx, db, 0, 0, time.Hour); err != nil {
					t.Fatal(err)
				}
				after, err := ReadFreeSpace(ctx, db)
				if err != nil {
					t.Fatal(err)
				}
				if after.FreePages != 0 {
					t.Fatalf("%d free pages after compacting again", after.FreePages)
				}
				if got := keepSum(t, db); got != sum {
					t.Fatalf("rows after compacting again = %s, want %s", got, sum)
				}
			})
		}
	}
}
