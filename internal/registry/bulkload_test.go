package registry

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// schemaObjects returns every index and trigger of the database as
// name -> CREATE statement, the way SQLite stores it.
func schemaObjects(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(),
		`SELECT name, sql FROM sqlite_master WHERE type IN ('index','trigger') AND sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, stmt string
		if err := rows.Scan(&name, &stmt); err != nil {
			t.Fatal(err)
		}
		out[name] = stmt
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeferAndRestoreReturnTheSchemaExactly(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	before := schemaObjects(t, db.DB)

	ok, err := r.BulkLoadEligible(ctx)
	if err != nil || !ok {
		t.Fatalf("an empty index must be eligible for a bulk load: ok=%v err=%v", ok, err)
	}
	n, err := r.DeferBulkObjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < len(deferrableIndexes) {
		t.Fatalf("deferred %d objects, want at least the %d indexes", n, len(deferrableIndexes))
	}

	during := schemaObjects(t, db.DB)
	for _, name := range deferrableIndexes {
		if _, still := during[name]; still {
			t.Errorf("index %s is still present after it was deferred", name)
		}
	}
	for name := range during {
		if deferrableTrigger(name) {
			t.Errorf("trigger %s is still present after it was deferred", name)
		}
	}
	listed, err := r.DeferredObjects(ctx)
	if err != nil || len(listed) != n {
		t.Fatalf("DeferredObjects = %v, %v; want %d objects", listed, err, n)
	}

	restored, err := r.RestoreDeferred(ctx)
	if err != nil || restored != n {
		t.Fatalf("RestoreDeferred = %d, %v; want %d", restored, err, n)
	}
	if after := schemaObjects(t, db.DB); !reflect.DeepEqual(after, before) {
		t.Errorf("the schema after a restore differs from the schema before the defer")
		for name, stmt := range before {
			if after[name] != stmt {
				t.Errorf("  %s: before %q, after %q", name, stmt, after[name])
			}
		}
	}
	if left, _ := r.DeferredObjects(ctx); len(left) != 0 {
		t.Errorf("objects still recorded as deferred after a restore: %v", left)
	}
	// A second restore has nothing to do and says so.
	if again, err := r.RestoreDeferred(ctx); err != nil || again != 0 {
		t.Errorf("a second RestoreDeferred = %d, %v; want 0, nil", again, err)
	}
}

// TestAnInterruptedLoadIsRepairedByTheNextIndex is the failure the design must
// survive: the process dies after the drop and before the restore. Nothing but
// the database file survives, and the next index (which begins with
// ReclaimAbandoned) must put every object back.
func TestAnInterruptedLoadIsRepairedByTheNextIndex(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	before := schemaObjects(t, db.DB)

	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddFile(ctx, &model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}); err != nil {
		t.Fatal(err)
	}
	// "Crash": the batch in flight is lost with the process (closing the
	// writer rolls it back, which is what SQLite does to a dead process's open
	// transaction), and a new process is a new Registry over the same database.
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	next := New(db)
	if deferred, err := next.DeferredObjects(ctx); err != nil || len(deferred) == 0 {
		t.Fatalf("a new process must see what the dead one left set aside: %v, %v", deferred, err)
	}

	if _, err := next.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	if after := schemaObjects(t, db.DB); !reflect.DeepEqual(after, before) {
		t.Error("ReclaimAbandoned did not restore the schema an interrupted load left incomplete")
	}
	if deferred, _ := next.DeferredObjects(ctx); len(deferred) != 0 {
		t.Errorf("still deferred after the next index's recovery: %v", deferred)
	}
}

func TestAbortingABulkRunRestoresTheSchema(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	before := schemaObjects(t, db.DB)

	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.AbortRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if after := schemaObjects(t, db.DB); !reflect.DeepEqual(after, before) {
		t.Error("AbortRun left the schema without the objects the bulk load set aside")
	}
}

// TestAnIndexSomeoneMayBeReadingIsNeverStripped: once a revision is published
// a later full index replaces it while readers use it, so nothing may be
// dropped from under them.
func TestAnIndexSomeoneMayBeReadingIsNeverStripped(t *testing.T) {
	ctx := context.Background()
	r, run := seedStatsRun(t)
	if err := r.CommitRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	ok, err := r.BulkLoadEligible(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("an index with a committed run was eligible for a bulk load")
	}
}

// TestRestoredIndexesAnswerFromTheIndex: the plan a relationship answer relies
// on is back after a restore, not merely a schema that looks right.
func TestRestoredIndexesAnswerFromTheIndex(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(queryPlan(t, db,
		`SELECT resolution, resolved_symbol_id FROM symbol_references WHERE index_run_id = ? AND name = ?`, 1, "x"), " | ")
	if !strings.Contains(plan, "idx_refs_name_binding") {
		t.Errorf("name-binding read does not use idx_refs_name_binding after a restore: %s", plan)
	}
}

// TestAReindexSetsAsideOnlyTheTriggers: a run that replaces a published one
// keeps every index (readers of that revision rely on them) and sets aside
// the statistics triggers, which do nothing for a staging run at a cost per
// row: on this repository they were half of a second full index.
func TestAReindexSetsAsideOnlyTheTriggers(t *testing.T) {
	ctx := context.Background()
	r, run := seedStatsRun(t)
	if err := r.CommitRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	before := schemaObjects(t, r.db.DB)

	n, err := r.DeferTriggers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("DeferTriggers set nothing aside")
	}
	during := schemaObjects(t, r.db.DB)
	for name := range before {
		_, still := during[name]
		switch {
		case deferrableTrigger(name) && still:
			t.Errorf("trigger %s is still present after it was deferred", name)
		case !deferrableTrigger(name) && !still:
			t.Errorf("%s was dropped, but a reindex must keep everything but the statistics triggers", name)
		}
	}
	listed, err := r.DeferredObjects(ctx)
	if err != nil || len(listed) != n {
		t.Fatalf("DeferredObjects = %v, %v; want %d objects", listed, err, n)
	}
	for _, o := range listed {
		if o.Kind != "trigger" {
			t.Errorf("DeferTriggers set aside %s %s", o.Kind, o.Name)
		}
	}

	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	if after := schemaObjects(t, r.db.DB); !reflect.DeepEqual(after, before) {
		t.Error("the schema after a restore differs from the schema before DeferTriggers")
	}
}

// TestRestoringTriggersInvalidatesThePublishedFigures: while the triggers are
// set aside, a writer that does not take the index lock (a compiler import)
// can change the published run without clearing its stored figures. Putting
// the triggers back therefore marks that run's figures stale, as the triggers
// would have, so they are summed again rather than trusted.
func TestRestoringTriggersInvalidatesThePublishedFigures(t *testing.T) {
	ctx := context.Background()
	r, run := seedStatsRun(t)
	if err := r.CommitRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := r.RefreshRunStats(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := r.UpdateFileRollup(ctx, run); err != nil {
		t.Fatal(err)
	}
	if !runStatsValid(t, r, run) {
		t.Fatal("setup: the published run's figures are not valid")
	}

	if _, err := r.DeferTriggers(ctx); err != nil {
		t.Fatal(err)
	}
	// A write the triggers would have seen.
	if _, err := r.db.Writer().ExecContext(ctx,
		`UPDATE symbols SET name = name || '_x' WHERE index_run_id = ?`, run); err != nil {
		t.Fatal(err)
	}
	if !runStatsValid(t, r, run) {
		t.Fatal("setup: a trigger still cleared the figures after DeferTriggers")
	}

	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	if runStatsValid(t, r, run) {
		t.Error("the published run's stored figures are still valid after the triggers came back")
	}
	var stale int
	if err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM file_rollup_dirty WHERE index_run_id = ? AND file_id = 0`, run).Scan(&stale); err != nil {
		t.Fatal(err)
	}
	if stale != 1 {
		t.Error("the published run's file rollup is not marked for a whole sum after the triggers came back")
	}
}

// TestRestoringAFirstLoadMarksNothing: with no published run there are no
// figures to invalidate, and a staging run's are summed when it is published.
func TestRestoringAFirstLoadMarksNothing(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	var marks int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM file_rollup_dirty`).Scan(&marks); err != nil {
		t.Fatal(err)
	}
	if marks != 0 {
		t.Errorf("a restore with no published run left %d file rollup marks", marks)
	}
}

func runStatsValid(t *testing.T, r *Registry, run int64) bool {
	t.Helper()
	var valid int
	err := r.db.QueryRowContext(context.Background(),
		`SELECT valid FROM run_stats WHERE index_run_id = ?`, run).Scan(&valid)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return valid == 1
}
