package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCrashSpecParses(t *testing.T) {
	for in, want := range map[string]*crashSpec{
		"list:/tmp/b.txt":                        {list: "/tmp/b.txt"},
		"registry.(*Writer).Close|pre-commit|3": {site: "registry.(*Writer).Close", when: "pre-commit", n: 3},
	} {
		got, err := parseCrashSpec(in)
		if err != nil || *got != *want {
			t.Errorf("parseCrashSpec(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"x|pre-commit", "x|sometime|1", "x|pre-commit|0", "x|pre-commit|y"} {
		if _, err := parseCrashSpec(bad); err == nil {
			t.Errorf("parseCrashSpec(%q) accepted", bad)
		}
	}
}

func crashDB(t *testing.T, spec *crashSpec) *DB {
	t.Helper()
	setObserveConfigForTesting(t, observeConfig{crash: spec})
	db, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func writeTx(t *testing.T, db *DB, v int) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (?)`, v); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestCrashpointListsEveryBoundary(t *testing.T) {
	list := filepath.Join(t.TempDir(), "boundaries.txt")
	db := crashDB(t, &crashSpec{list: list})
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	writeTx(t, db, 1)
	b, err := os.ReadFile(list) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	const site = "store.TestCrashpointListsEveryBoundary"
	want := []string{site + "|pre-stmt", site + "|post-stmt", "store.writeTx|pre-commit", "store.writeTx|post-commit"}
	if got := strings.Fields(string(b)); !slices.Equal(got, want) {
		t.Fatalf("boundaries = %v, want %v", got, want)
	}
}

func TestCrashpointFiresAtTheNthOccurrence(t *testing.T) {
	var codes []int
	old := crashExit
	crashExit = func(code int) { codes = append(codes, code) }
	t.Cleanup(func() { crashExit = old })

	db := crashDB(t, &crashSpec{site: "store.writeTx", when: "pre-commit", n: 2})
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	writeTx(t, db, 1)
	if len(codes) != 0 {
		t.Fatalf("fired at the first occurrence: %v", codes)
	}
	writeTx(t, db, 2)
	if !slices.Equal(codes, []int{CrashExitCode}) {
		t.Fatalf("exit codes = %v, want one %d at the second commit", codes, CrashExitCode)
	}
	writeTx(t, db, 3)
	if len(codes) != 1 {
		t.Fatalf("fired again after the n-th occurrence: %v", codes)
	}
}
