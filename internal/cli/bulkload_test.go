package cli

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func schemaOf(t *testing.T, dbPath string) map[string]string {
	t.Helper()
	db, err := store.Open(context.Background(), store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(context.Background(),
		`SELECT name, sql FROM sqlite_master WHERE type IN ('index','trigger') AND sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var n, s string
		if err := rows.Scan(&n, &s); err != nil {
			t.Fatal(err)
		}
		out[n] = s
	}
	return out
}

// TestAnInterruptedFirstIndexIsReportedAndThenRepaired: a first index sets
// indexes and triggers aside while it loads. If the process dies there, status
// and doctor must say so, and the next `index` must put everything back.
func TestAnInterruptedFirstIndexIsReportedAndThenRepaired(t *testing.T) {
	parallelTest(t)
	root := seedMixedRepo(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	whole := schemaOf(t, dbPath)

	// The state a killed first index leaves behind: objects dropped and
	// recorded, nothing committed.
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.New(db).DeferBulkObjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if reflect.DeepEqual(schemaOf(t, dbPath), whole) {
		t.Fatal("setup did not drop anything")
	}

	status, err := run(t, root, "status")
	if err != nil || !strings.Contains(oneLine(status), "idx_refs_name_binding") ||
		!strings.Contains(oneLine(status), "Run 'graphlume index' to restore") {
		t.Errorf("status does not report the missing schema objects (err %v):\n%s", err, status)
	}
	// The missing objects are a warning, so doctor exits degraded.
	doctor, err := run(t, root, "doctor", "--strict")
	if doctorCode(t, err) != doctorDegraded || !strings.Contains(oneLine(doctor), "schema objects") ||
		!strings.Contains(oneLine(doctor), "idx_refs_name_binding") {
		t.Errorf("doctor does not report the missing schema objects (err %v):\n%s", err, doctor)
	}

	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if after := schemaOf(t, dbPath); !reflect.DeepEqual(after, whole) {
		t.Error("the index after the repairing run does not have the schema of a fresh one")
	}
	status, err = run(t, root, "status")
	if err != nil || strings.Contains(status, "restore") {
		t.Errorf("status still reports missing objects after the repair (err %v):\n%s", err, status)
	}
}

// TestAFirstIndexLeavesTheWholeSchema: the bulk load is invisible afterwards.
func TestAFirstIndexLeavesTheWholeSchema(t *testing.T) {
	parallelTest(t)
	root := seedMixedRepo(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	whole := schemaOf(t, dbPath)
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if after := schemaOf(t, dbPath); !reflect.DeepEqual(after, whole) {
		t.Error("a first index changed the set of indexes and triggers")
	}
}

// TestALoadInProgressIsNotReportedAsInterrupted: while an index holds the
// index lock, the objects it set aside are its load, not one that died, and
// status and doctor must not tell the user to repair it.
func TestALoadInProgressIsNotReportedAsInterrupted(t *testing.T) {
	parallelTest(t)
	root := seedMixedRepo(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.New(db).DeferTriggers(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	lock, err := fs.TryLock(filepath.Join(root, IndexDir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	status, err := run(t, root, "status")
	if err != nil || strings.Contains(status, "interrupted") || strings.Contains(status, "restore") {
		t.Errorf("status reports a load in progress as interrupted (err %v):\n%s", err, status)
	}
	doctor, _ := run(t, root, "doctor")
	if strings.Contains(oneLine(doctor), "schema objects") {
		t.Errorf("doctor reports a load in progress as missing schema objects:\n%s", doctor)
	}
	_ = lock.Unlock()

	// Once nothing holds the lock, the same state is a load that died.
	status, err = run(t, root, "status")
	if err != nil || !strings.Contains(oneLine(status), "Run 'graphlume index' to restore") {
		t.Errorf("status does not report set-aside triggers once no index holds the lock (err %v):\n%s", err, status)
	}
}
