package registry

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// compilerPlanOf is the EXPLAIN QUERY PLAN of q in tx, one line per step.
func compilerPlanOf(t *testing.T, tx *sql.Tx, q string, args ...any) string {
	t.Helper()
	rows, err := tx.QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, d)
	}
	return strings.Join(plan, "\n")
}

// TestCompilerEdgeQueriesUseTheCompilerIndex: the statements the type
// check's import runs after every Go edit find a run's compiler edges, or one
// file's, through idx_edges_compiler. Through edges_v's source name they read
// every edge of the run, which on a large repository was most of an update.
// So do the counts status prints, which read every edge three times a call.
func TestCompilerEdgeQueriesUseTheCompilerIndex(t *testing.T) {
	ctx := context.Background()
	const detail = "go/types (built in)"
	r, runID, _, _ := retractFixture(t, detail)

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := loadRetractScope(ctx, tx, map[string]struct{}{"b.go": {}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE IF EXISTS temp.compiler_scope`,
		`CREATE TEMP TABLE compiler_scope (path TEXT PRIMARY KEY) WITHOUT ROWID`,
		`INSERT INTO temp.compiler_scope (path) VALUES ('b.go')`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	retractArgs := append([]any{runID}, detailArgs(detail)...)
	for name, c := range map[string]struct {
		q    string
		args []any
	}{
		"retract candidates":        {retractCandidatesSQL(false), retractArgs},
		"scoped retract candidates": {retractCandidatesSQL(true), append(append([]any(nil), retractArgs...), staleMark)},
		"compiler sites":            {compilerSitesSQL, []any{runID}},
		"scoped compiler sites":     {compilerSitesInSQL, []any{runID}},
		"kept compiler edges":       {keptCompilerEdgesSQL, []any{runID, int64(1), "a.go", "[]", "[]"}},
		"go/types coverage":         {goTypesCoverageSQL, retractArgs},
		"files only graded":         {goFilesOnlyGradedSQL, retractArgs},
		"checked Go files":          {goCheckedSQL, retractArgs},
		"checked Go file list":      {goCheckedFilesSQL, retractArgs},
		"a language's exact edges":  {languageExactEdgesSQL, []any{runID, runID, "java"}},
	} {
		if plan := compilerPlanOf(t, tx, c.q, c.args...); !strings.Contains(plan, "idx_edges_compiler") {
			t.Errorf("%s: the plan does not use idx_edges_compiler:\n%s", name, plan)
		}
	}
}
