package registry

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// writerSees installs temporary triggers on the writer connection only. A
// TEMP trigger lives on the connection that created it, so a write made on a
// reader connection does not fire it. The returned func reports how many rows
// the writer connection wrote to the tables since the last call, and resets.
func writerSees(t *testing.T, db *store.DB, tables ...string) func() int {
	t.Helper()
	ctx := context.Background()
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS writer_writes (tbl TEXT)`); err != nil {
		t.Fatal(err)
	}
	for _, tb := range tables {
		for _, ev := range []string{"INSERT", "UPDATE"} {
			stmt := fmt.Sprintf(`CREATE TEMP TRIGGER IF NOT EXISTS writer_%s_%s AFTER %s ON main.%s
				BEGIN INSERT INTO writer_writes VALUES ('%s'); END`, tb, ev, ev, tb, tb)
			if _, err := w.ExecContext(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	return func() int {
		var n int
		if err := w.QueryRowContext(ctx, `SELECT count(*) FROM writer_writes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if _, err := w.ExecContext(ctx, `DELETE FROM writer_writes`); err != nil {
			t.Fatal(err)
		}
		return n
	}
}

// Every autocommit write the registry makes about a run goes through the
// writer connection, so it queues behind other writers instead of racing them
// for the lock under busy_timeout.
func TestRunBookkeepingWritesUseTheWriter(t *testing.T) {
	ctx := context.Background()
	r, db := newDiskRegistry(t)
	if !db.SeparateWriter() {
		t.Fatal("the disk store has no separate writer; this test would prove nothing")
	}
	writes := writerSees(t, db, "index_runs", "file_rollup_dirty", "symbol_references")

	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if writes() == 0 {
		t.Error("BeginRun wrote on a reader connection; use r.db.Writer()")
	}
	files, edges := sampleContent()
	writeContent(t, r, run.ID, files, edges)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	// One orphaned reference (resolved, pointing at nothing), so the repair
	// UPDATE in EachFilePageWithRefs has a row to write.
	if _, err := db.Writer().ExecContext(ctx, `
		INSERT INTO symbol_references (index_run_id, file_id, name, kind, resolution)
		SELECT ?, id, 'orphan', 'reference.call', 'resolved' FROM files WHERE index_run_id = ? LIMIT 1`,
		run.ID, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().ExecContext(ctx,
		`DELETE FROM file_rollup_dirty WHERE index_run_id = ? AND file_id = 0`, run.ID); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		call func() error
	}{
		{"StampProducer", func() error { return r.StampProducer(ctx, run.ID, "v-next") }},
		{"StampGitRevision", func() error { return r.StampGitRevision(ctx, run.ID, "rev-next") }},
		{"AddRecoveredPanics", func() error { return r.AddRecoveredPanics(ctx, run.ID, 2) }},
		{"MarkUpdated", func() error { return r.MarkUpdated(ctx, run.ID, 1_700_000_000) }},
		{"MarkMutated", func() error { r.MarkMutated(ctx, run.ID); return nil }},
		{"MarkFileRollupStale", func() error { return r.MarkFileRollupStale(ctx, run.ID) }},
		{"EachFilePageWithRefs", func() error {
			return r.EachFilePageWithRefs(ctx, run.ID, func([]FileRefs) error { return nil })
		}},
	}
	for _, c := range cases {
		writes() // reset
		if err := c.call(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if writes() == 0 {
			t.Errorf("%s wrote on a reader connection; use r.db.Writer()", c.name)
		}
	}
}
