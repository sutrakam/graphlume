package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/store"
)

// unstampedIndex is an indexed repository whose index carries no stamp, on a
// machine whose key already exists: what an older GraphLume leaves when it
// builds an index after this one has run. registered is the schema version
// the registry holds for it, 0 for no entry.
func unstampedIndex(t *testing.T, registered int) (root, dbPath, home string) {
	t.Helper()
	skipWithoutGitOrSh(t)
	asMachine(t, t.TempDir())
	root = indexedRepo(t)
	dbPath = filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	must(t, err)
	must(t, store.ClearStamp(context.Background(), db.DB))
	must(t, db.Close())

	home = t.TempDir()
	state := filepath.Join(home, ".graphlume")
	must(t, os.MkdirAll(state, 0o700))
	asMachine(t, state)
	_, err = machineIndexKey()
	must(t, err)
	if registered > 0 {
		b, _ := json.Marshal(multirepo.GlobalRegistry{SchemaVersion: 1, Projects: []multirepo.ProjectEntry{
			{ID: "shop", RootPath: root, DBPath: dbPath, Mode: "single_repo", SchemaVersion: registered},
		}})
		must(t, os.WriteFile(filepath.Join(state, "registry.json"), b, 0o600))
	}
	return root, dbPath, home
}

// TestMigrateLeavesAnOlderBuildsIndexUsable: an older GraphLume built the
// index after this machine's key was made, so it is on no legacy list. The
// refusal of its schema says to run migrate; migrate upgraded it, and every
// command then refused it as made on another machine.
func TestMigrateLeavesAnOlderBuildsIndexUsable(t *testing.T) {
	root, dbPath, home := unstampedIndex(t, 7)
	shipNextMigration(t)

	if out, err := run(t, root, "migrate"); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out)
	}
	if out, err := run(t, root, "search", "Save"); err != nil || !strings.Contains(out, "shop.go") {
		t.Fatalf("search after migrate: %v\n%s", err, out)
	}
	key, err := machineIndexKey()
	must(t, err)
	if st := stampOf(t, dbPath, key); st != store.StampValid {
		t.Errorf("after migrate the index is %v; want stamped", st)
	}
	// Admitted once: a file later put in its place is not let in the same way.
	reg, err := multirepo.LoadGlobalRegistry(home)
	must(t, err)
	if len(reg.Projects) != 1 || reg.Projects[0].SchemaVersion < stampSchemaVersion {
		t.Errorf("registry still says an unstamped index is expected: %+v", reg.Projects)
	}
}

// TestIndexKeepsAnOlderBuildsIndex: index, too, upgrades such an index rather
// than setting it aside.
func TestIndexKeepsAnOlderBuildsIndex(t *testing.T) {
	root, dbPath, _ := unstampedIndex(t, 7)
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if left, _ := filepath.Glob(dbPath + ".untrusted-*"); len(left) != 0 {
		t.Errorf("the index was set aside: %v", left)
	}
}

// TestMigrateRefusesAnIndexItCannotVouchFor: nothing on this machine says who
// built the index. migrate must not upgrade it and exit 0 only for the next
// command to refuse it.
func TestMigrateRefusesAnIndexItCannotVouchFor(t *testing.T) {
	for name, registered := range map[string]int{"not registered": 0, "registered by a build that stamps": stampSchemaVersion} {
		t.Run(name, func(t *testing.T) {
			root, dbPath, _ := unstampedIndex(t, registered)
			before := schemaVersionOf(t, dbPath)
			shipNextMigration(t)
			out, err := run(t, root, "migrate")
			if err == nil || !strings.Contains(err.Error(), "graphlume index") {
				t.Fatalf("migrate = %v; want a refusal naming 'graphlume index'\n%s", err, out)
			}
			if got := schemaVersionOf(t, dbPath); got != before {
				t.Errorf("migrate refused the index but moved it from v%d to v%d", before, got)
			}
		})
	}
}

// TestOnlyRebuildingCommandsReplaceAForeignIndex: a command that does not
// build an index must not set one aside and leave an empty one, which it then
// reported as having nothing in it.
func TestOnlyRebuildingCommandsReplaceAForeignIndex(t *testing.T) {
	for _, args := range [][]string{
		{"invariant", "review"},
		{"invariant", "approve", "x"},
		{"invariant", "reject", "x"},
		{"resolve"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root, dbPath, _ := unstampedIndex(t, 0)
			out, err := run(t, root, args...)
			if err == nil || !strings.Contains(err.Error(), "not built on this machine") {
				t.Errorf("%v = %v; want the index refused\n%s", args, err, out)
			}
			if left, _ := filepath.Glob(dbPath + ".untrusted-*"); len(left) != 0 {
				t.Errorf("%v set the index aside: %v", args, left)
			}
		})
	}
	// index still replaces it: it builds a new one from the source.
	root, dbPath, _ := unstampedIndex(t, 0)
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if left, _ := filepath.Glob(dbPath + ".untrusted-*"); len(left) != 1 {
		t.Errorf("index set aside %v; want one file", left)
	}
}

// TestInvariantReviewCreatesNoIndex: listing is a read.
func TestInvariantReviewCreatesNoIndex(t *testing.T) {
	root := isolate(t)
	if _, err := run(t, root, "invariant", "review"); err == nil {
		t.Error("invariant review with no index succeeded; want the missing index named")
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err == nil {
		t.Error("invariant review created an index")
	}
}

// TestDoctorNamesAnIndexCommandsRefuse: doctor said every check passed on an
// index no command could answer from.
func TestDoctorNamesAnIndexCommandsRefuse(t *testing.T) {
	t.Run("outdated", func(t *testing.T) {
		skipWithoutGitOrSh(t)
		asMachine(t, t.TempDir())
		root := indexedRepo(t)
		shipNextMigration(t)
		out, err := run(t, root, "doctor")
		if err == nil || !strings.Contains(out, "graphlume migrate") {
			t.Errorf("doctor = %v; want a failure naming 'graphlume migrate'\n%s", err, out)
		}
	})
	t.Run("untrusted", func(t *testing.T) {
		root, dbPath, _ := unstampedIndex(t, 0)
		out, err := run(t, root, "doctor")
		if err == nil || !strings.Contains(out, "graphlume index") {
			t.Errorf("doctor = %v; want a failure naming 'graphlume index'\n%s", err, out)
		}
		if left, _ := filepath.Glob(dbPath + ".untrusted-*"); len(left) != 0 {
			t.Errorf("doctor set the index aside: %v", left)
		}
	})
	t.Run("never built", func(t *testing.T) {
		root := isolate(t)
		out, err := run(t, root, "init")
		if err != nil {
			t.Fatalf("init: %v\n%s", err, out)
		}
		first, explore := strings.Index(out, "graphlume index "), strings.Index(out, "graphlume explore")
		if first < 0 || first > explore {
			t.Errorf("init does not name 'graphlume index' before the commands that need it:\n%s", out)
		}
		out, err = run(t, root, "doctor")
		if err != nil {
			t.Fatalf("doctor on a new project: %v\n%s", err, out)
		}
		if strings.Contains(out, "checks passed") || !strings.Contains(out, "run 'graphlume index'") {
			t.Errorf("doctor does not say that no index is built:\n%s", out)
		}
	})
}

// TestAnOldRegistrationAdmitsOneIndex: the registry's old schema version
// vouches for the index that build made, and for no other file at its path.
func TestAnOldRegistrationAdmitsOneIndex(t *testing.T) {
	t.Run("another machine's stamp", func(t *testing.T) {
		// A build that does not stamp cannot have made a stamped index.
		root, dbPath, _ := unstampedIndex(t, 7)
		db, err := store.Open(context.Background(), store.Options{Path: dbPath})
		must(t, err)
		must(t, store.WriteStamp(context.Background(), db.DB, []byte("another machine's key, 32 bytes.")))
		must(t, db.Close())
		if out, err := run(t, root, "migrate"); err == nil {
			t.Errorf("migrate accepted an index stamped elsewhere:\n%s", out)
		}
	})
	t.Run("after a rebuild", func(t *testing.T) {
		root, dbPath, home := unstampedIndex(t, 7)
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(dbPath + suffix)
		}
		if out, err := run(t, root, "index"); err != nil {
			t.Fatalf("index: %v\n%s", err, out)
		}
		reg, err := multirepo.LoadGlobalRegistry(home)
		must(t, err)
		for _, p := range reg.Projects {
			if p.SchemaVersion < stampSchemaVersion {
				t.Errorf("rebuilt by this build, and still registered at schema v%d", p.SchemaVersion)
			}
		}
	})
}
