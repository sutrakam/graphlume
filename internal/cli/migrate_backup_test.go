package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/lockfile"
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

// A command that upgrades the index on its way to something else does it as
// `migrate` does: under the index lock, with a copy of the index as it was
// kept beside it. It used to migrate with neither.
func TestACommandThatUpgradesTheIndexLocksAndKeepsACopy(t *testing.T) {
	// Plain `init` on a set-up project stops at "already set up" and
	// opens nothing; with --index it opens the index and upgrades it.
	for _, args := range [][]string{{"index"}, {"resolve"}, {"init", "--index"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root, old := setupOutdatedIndex(t)
			dbPath := filepath.Join(root, ".graphlume", "index.db")
			pre := dbPath + ".pre-v" + strconv.Itoa(old)
			lockPath := filepath.Join(root, ".graphlume", "reindex.lock")

			// The free-space question is asked just before the copy is made.
			oldFn := freeDiskBytes
			t.Cleanup(func() { freeDiskBytes = oldFn })
			asked, locked := 0, false
			freeDiskBytes = func(dir string) (uint64, error) {
				if dir == filepath.Dir(dbPath) {
					asked++
					locked = lockfile.Held(lockPath)
				}
				return oldFn(dir)
			}

			if out, err := run(t, root, args...); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			if got := schemaVersionOf(t, dbPath); got != old+1 {
				t.Fatalf("the index is at v%d, want v%d", got, old+1)
			}
			if asked == 0 || !locked {
				t.Errorf("the upgrade asked for disk space %d times, holding the index lock: %v", asked, locked)
			}
			fi, err := os.Stat(pre)
			if err != nil || fi.Size() == 0 {
				t.Fatalf("no copy of the index as it was at %s: %v", pre, err)
			}
			if got := schemaVersionOf(t, pre); got != old {
				t.Fatalf("the copy is at v%d, want the old v%d", got, old)
			}
			if lockfile.Held(lockPath) {
				t.Error("the index lock is still held after the command")
			}
			// A later command has nothing to upgrade and leaves the copy.
			if out, err := run(t, root, args...); err != nil {
				t.Fatalf("second %v: %v\n%s", args, err, out)
			}
			if _, err := os.Stat(pre); err != nil {
				t.Errorf("a command with nothing to upgrade removed the copy: %v", err)
			}
		})
	}
}

// With no room for the copy the upgrade is refused and the index left as it
// was, as `migrate` refuses.
func TestACommandDoesNotUpgradeTheIndexWithoutRoomForTheCopy(t *testing.T) {
	root, old := setupOutdatedIndex(t)
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	oldFn := freeDiskBytes
	t.Cleanup(func() { freeDiskBytes = oldFn })
	freeDiskBytes = func(string) (uint64, error) { return 100, nil }

	_, err := run(t, root, "index")
	var low errNotEnoughDisk
	if err == nil || !errors.As(err, &low) {
		t.Fatalf("want a low-space refusal, got %v", err)
	}
	if got := schemaVersionOf(t, dbPath); got != old {
		t.Fatalf("the index was migrated to v%d despite the refusal", got)
	}
}
