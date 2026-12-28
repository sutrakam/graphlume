package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A first build loads with idx_symbols_name dropped, so the statistics seeded
// for that load do not describe it. The lookup then started from every
// reference of the run, once per candidate handler: a first index of a gRPC
// repository of 3,700 files made no progress for eight minutes.
func TestHandlerSupertypesStartFromTheNamedTypeOnAFirstBuild(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	if err := r.SeedPlannerStats(ctx, 3700); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DELETE FROM sqlite_stat1 WHERE idx IN ('idx_symbols_name', 'idx_refs_file_line', 'idx_refs_name_binding')`,
		`ANALYZE sqlite_schema`,
	} {
		if _, err := db.ExecWrite(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+handlerSupertypesSQL,
		1, "Service", string(model.KindClass), string(model.KindInterface))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var steps []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(steps, "\n")
	if len(steps) != 3 || !strings.Contains(steps[0], "idx_symbols_name (index_run_id=? AND name=?)") ||
		!strings.Contains(steps[2], "idx_refs_file_line (file_id=? AND start_line>? AND start_line<?)") {
		t.Fatalf("the lookup must go from the named type to the references on its lines:\n%s", plan)
	}
}
