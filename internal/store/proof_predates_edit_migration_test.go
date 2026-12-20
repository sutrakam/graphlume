package store

import (
	"context"
	"testing"
)

// TestProofPredatesEditMigration: an index written before 0052 holds a
// carried Go proof at exact with the old note. The upgrade lowers it to high
// and rewrites the note to the one readers find (registry.CarriedDetail), and
// touches no other edge; the down step gives a build before 0052 its rows back.
func TestProofPredatesEditMigration(t *testing.T) {
	ctx := context.Background()
	step := migrationVersion(t, "proof_predates_edit")
	db := edgesAt(t, step-1)
	for _, q := range []string{
		`INSERT INTO edges_v(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source, detail)
		 VALUES(1, 1, 1, 2, 'CALLS', 'exact', 'pkg/a.go', 3, 'compiler',
		        'go/types (built in); compiler proof carried from the last build that could parse package pkg')`,
		`INSERT INTO edges_v(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source, detail)
		 VALUES(2, 1, 1, 3, 'CALLS', 'exact', 'pkg/a.go', 4, 'compiler', 'go/types (built in)')`,
		`INSERT INTO edges_v(id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source, detail)
		 VALUES(3, 1, 2, 3, 'CALLS', 'medium', 'pkg/b.go', 5, 'source_code', 'by name')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	rows := func() map[int]string {
		t.Helper()
		out := map[int]string{}
		r, err := db.QueryContext(ctx, `SELECT id, confidence || '|' || source || '|' || COALESCE(detail, '') FROM edges_v`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		for r.Next() {
			var id int
			var s string
			if err := r.Scan(&id, &s); err != nil {
				t.Fatal(err)
			}
			out[id] = s
		}
		return out
	}
	before := rows()

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	after := rows()
	const want = "high|compiler|go/types (built in); compiler proof predates the edit to package pkg, which does not parse; run graphlume resolve to re-prove once it does"
	if after[1] != want {
		t.Errorf("carried edge after upgrade = %q, want %q", after[1], want)
	}
	if after[2] != before[2] || after[3] != before[3] {
		t.Errorf("other edges changed: %q %q, were %q %q", after[2], after[3], before[2], before[3])
	}

	if _, err := MigrateDown(ctx, db.DB, step-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	if got := rows(); got[1] != before[1] || got[2] != before[2] || got[3] != before[3] {
		t.Errorf("after the down step: %v, want %v", got, before)
	}
}
