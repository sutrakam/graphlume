package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func setupOutdatedIndex(t *testing.T) (root string, oldVersion int) {
	t.Helper()
	root = isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"),
		[]byte("package main\n\nfunc A() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	oldVersion = schemaVersionOf(t, dbPath)
	shipNextMigration(t)
	return root, oldVersion
}

func TestMigrateKeepsPreCopy(t *testing.T) {
	root, old := setupOutdatedIndex(t)
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	pre := dbPath + ".pre-v" + strconv.Itoa(old)

	if out, err := run(t, root, "migrate"); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	fi, err := os.Stat(pre)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("pre-migration copy %s missing after migrate: %v", pre, err)
	}
	if got := schemaVersionOf(t, pre); got != old {
		t.Fatalf("copy is at v%d, want the old v%d", got, old)
	}

	// The next successful run (nothing pending) lets the copy go.
	if out, err := run(t, root, "migrate"); err != nil {
		t.Fatalf("second migrate: %v\n%s", err, out)
	}
	if _, err := os.Stat(pre); !os.IsNotExist(err) {
		t.Fatalf("copy should be removed by the next successful run: %v", err)
	}
}

func TestMigrateRefusesLowSpace(t *testing.T) {
	root, old := setupOutdatedIndex(t)
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	oldFn := freeDiskBytes
	t.Cleanup(func() { freeDiskBytes = oldFn })
	freeDiskBytes = func(string) (uint64, error) { return 100, nil }

	_, err := run(t, root, "migrate")
	var low errNotEnoughDisk
	if err == nil || !strings.Contains(err.Error(), "not enough free disk space") || !errors.As(err, &low) {
		t.Fatalf("want a low-space refusal (errNotEnoughDisk, as compact gives), got %v", err)
	}
	if got := schemaVersionOf(t, dbPath); got != old {
		t.Fatalf("index was migrated to v%d despite the refusal", got)
	}
	if _, err := os.Stat(dbPath + ".pre-v" + strconv.Itoa(old)); !os.IsNotExist(err) {
		t.Fatal("a copy was made despite the refusal")
	}
}

func TestMigrateCheck(t *testing.T) {
	root, old := setupOutdatedIndex(t)
	dbPath := filepath.Join(root, ".graphlume", "index.db")

	out, err := run(t, root, "migrate", "--check")
	if err == nil {
		t.Fatalf("migrate --check must fail while migrations are pending:\n%s", out)
	}
	if !strings.Contains(out, "upgrade_probe") {
		t.Fatalf("output should name the pending migration:\n%s", out)
	}
	if got := schemaVersionOf(t, dbPath); got != old {
		t.Fatalf("--check changed the schema to v%d", got)
	}
	if _, err := os.Stat(dbPath + ".pre-v" + strconv.Itoa(old)); !os.IsNotExist(err) {
		t.Fatal("--check made a copy")
	}

	if out, err := run(t, root, "migrate"); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	out, err = run(t, root, "migrate", "--check")
	if err != nil {
		t.Fatalf("nothing pending, --check must pass: %v\n%s", err, out)
	}
	if !strings.Contains(out, "no pending") {
		t.Fatalf("want a no-pending line:\n%s", out)
	}
}
