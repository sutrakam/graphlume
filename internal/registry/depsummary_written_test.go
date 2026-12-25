package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestEdgesWrittenInReadsTheNamedFilesEdges: the statement that finds edges by
// their file's id gives what comparing edges_v's evidence_file gives, and reads
// only those files' edges.
func TestEdgesWrittenInReadsTheNamedFilesEdges(t *testing.T) {
	ctx := context.Background()
	js := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	byColumn := `SELECT ` + edgesWrittenInCols + ` WHERE e.index_run_id = ?1 AND e.evidence_file` + edgesWrittenInTail
	found := 0
	for seed := range int64(4) {
		reg := contradictedWorld(t, seed)
		read := func(q string, args ...any) []string {
			t.Helper()
			rows, err := reg.db.QueryContext(ctx, q, args...)
			if err != nil {
				t.Fatal(err)
			}
			refs, err := scanEdgeRefs(rows, nil)
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, r := range refs {
				out = append(out, fmt.Sprintf("%+v", r))
			}
			slices.Sort(out)
			return out
		}
		for _, paths := range [][]string{{"a.ts"}, {"late.ts", "A.ts"}, {"x_%.ts", "x_%.ts"}, {"vendor/outside.ts"}, {}} {
			args := []any{int64(1), js(paths), js([]int64{101, 102}), js(model.DependencyKinds)}
			got, want := read(edgesWrittenInSQL, args...), read(byColumn, args...)
			if !slices.Equal(got, want) {
				t.Errorf("seed %d %v: got %v\nwant %v", seed, paths, got, want)
			}
			found += len(want)
		}
	}
	if found == 0 {
		t.Error("no world held an edge of the files, so nothing was compared")
	}

	reg := contradictedWorld(t, 1)
	tx, err := reg.db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	assertEdgesProbedByFile(t, tx, "edges written in files", edgesWrittenInSQL, int64(1), `["a.ts"]`, `[]`, `["CALLS"]`)
	// The edges those ids name are read by id, and the ones with no evidence
	// by their source: neither reads the run.
	plan := compilerPlanOf(t, tx, edgesWrittenInSQL, int64(1), `["a.ts"]`, `[]`, `["CALLS"]`)
	reads := 0
	for step := range strings.SplitSeq(plan, "\n") {
		if !strings.HasPrefix(step, "SEARCH e ") && !strings.HasPrefix(step, "SCAN e") {
			continue
		}
		reads++
		if !strings.Contains(step, "(rowid=?)") && !strings.Contains(step, "(src_id=?)") {
			t.Errorf("a step reads more than the named edges: %s\n%s", step, plan)
		}
	}
	if reads != 2 {
		t.Errorf("%d steps read the edges, want 2:\n%s", reads, plan)
	}
}
