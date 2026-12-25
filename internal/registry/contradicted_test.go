package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// contradictedReferenceSQL is contradictedSQL as it reads through edges_v, by
// evidence file and source name: the definition the shipped statement, which
// reads edges itself, is held to.
const contradictedReferenceSQL = `
	SELECT h.id
	  FROM edges_v h
	  JOIN symbols hd ON hd.id = h.dst_id
	  JOIN files hf ON hf.index_run_id = h.index_run_id AND hf.path = h.evidence_file
	  JOIN compiler_coverage cc ON cc.index_run_id = h.index_run_id AND cc.file_id = hf.id
	 WHERE h.index_run_id = ?1
	   AND h.source <> 'compiler'
	   AND h.kind IN ('CALLS','INSTANTIATES')
	   AND NOT EXISTS (
	       SELECT 1 FROM edges_v x
	        WHERE x.index_run_id = h.index_run_id AND x.evidence_file = h.evidence_file
	          AND x.evidence_line = h.evidence_line AND x.source = 'compiler'
	          AND x.kind IN ('CALLS','INSTANTIATES') AND x.dst_id = h.dst_id)
	   AND (SELECT COUNT(*) FROM edges_v x JOIN symbols xd ON xd.id = x.dst_id
	         WHERE x.index_run_id = h.index_run_id AND x.evidence_file = h.evidence_file
	           AND x.evidence_line = h.evidence_line AND x.source = 'compiler'
	           AND x.kind IN ('CALLS','INSTANTIATES') AND xd.name = hd.name) >=
	       (SELECT COUNT(*) FROM symbol_references r
	         WHERE r.index_run_id = h.index_run_id AND r.file_id = hf.id
	           AND r.start_line = h.evidence_line AND r.name = hd.name)
	   AND EXISTS (SELECT 1 FROM edges_v x JOIN symbols xd ON xd.id = x.dst_id
	         WHERE x.index_run_id = h.index_run_id AND x.evidence_file = h.evidence_file
	           AND x.evidence_line = h.evidence_line AND x.source = 'compiler'
	           AND x.kind IN ('CALLS','INSTANTIATES') AND xd.name = hd.name)
	   AND (?2 IS NULL OR h.evidence_file IN (SELECT value FROM json_each(?2)))`

// contradictedPaths are close to one another on purpose: one is a suffix of
// another, one differs from another only by case, one holds LIKE wildcards.
var contradictedPaths = []string{"a.ts", "pkg/a.ts", "A.ts", "x_%.ts", "xy%.ts", "plain.ts"}

// contradictedWorld fills two runs with every shape of edge the statement
// tells apart, chosen by seed: heuristic and compiler edges of several kinds
// and sources, on few lines so that they meet, with references, files no
// compiler read, edges of no file, of a file outside the run, and of a file
// added after the edge was written.
func contradictedWorld(t *testing.T, seed int64) *Registry {
	t.Helper()
	ctx := context.Background()
	reg, db := newTestRegistry(t)
	rnd := rand.New(rand.NewSource(seed)) //nolint:gosec // G404: a repeatable test world
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("seed %d: %v\n%s", seed, err, q)
		}
	}
	names := []string{"run", "stop"}
	for run := int64(1); run <= 2; run++ {
		exec(`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(?, 'ready', ?, 0)`, run, run == 1)
		// late.ts joins the run only after the edges are in, so theirs keep
		// the path instead of a file id.
		addFile := func(i int, path string) {
			exec(`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(?, ?, ?, 'typescript', 'h')`,
				run*100+int64(i), run, path)
			if path != "plain.ts" {
				exec(`INSERT INTO compiler_coverage(index_run_id, file_id, tool) VALUES(?, ?, 'scip-typescript')`, run, run*100+int64(i))
			}
		}
		for i, p := range contradictedPaths {
			addFile(i, p)
		}
		var syms []int64
		for i := range 8 {
			id := run*1000 + int64(i)
			syms = append(syms, id)
			exec(`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source)
			      VALUES(?, ?, ?, 'function', ?, ?, 'high', 'source_code')`,
				id, run, run*100+int64(i%len(contradictedPaths)), names[i%2], fmt.Sprintf("s%d", i))
		}
		evidence := append([]string{"late.ts", "vendor/outside.ts", ""}, contradictedPaths...)
		for range 260 {
			source, conf := "compiler", "exact"
			if rnd.Intn(2) == 0 {
				source, conf = []string{"source_code", "inferred"}[rnd.Intn(2)], "medium"
			}
			detail := any(nil)
			if rnd.Intn(2) == 0 {
				detail = "name match"
			}
			exec(`INSERT OR IGNORE INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source, detail)
			      VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				run, syms[rnd.Intn(len(syms))], syms[rnd.Intn(len(syms))],
				[]string{"CALLS", "CALLS", "INSTANTIATES", "REFERENCES"}[rnd.Intn(4)], conf,
				evidence[rnd.Intn(len(evidence))], rnd.Intn(7), source, detail)
		}
		addFile(len(contradictedPaths), "late.ts")
		for range 40 {
			exec(`INSERT INTO symbol_references(index_run_id, file_id, name, kind, start_line, resolution)
			      VALUES(?, ?, ?, 'reference.call', ?, 'unresolved')`,
				run, run*100+int64(rnd.Intn(len(contradictedPaths)+1)), names[rnd.Intn(2)], rnd.Intn(7))
		}
	}
	return reg
}

// TestContradictedReadsTheSameEdgesAsTheView: the statement finds the edges
// the reading through edges_v finds, for the whole run and for a scope, on
// worlds where there are edges to find.
func TestContradictedReadsTheSameEdgesAsTheView(t *testing.T) {
	ctx := context.Background()
	scope := func(paths ...string) any {
		b, err := json.Marshal(paths)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	found := map[string]int{}
	for seed := range int64(12) {
		reg := contradictedWorld(t, seed)
		ids := func(q string, run int64, scope any) []int64 {
			t.Helper()
			rows, err := reg.db.QueryContext(ctx, q, run, scope)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			var out []int64
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				out = append(out, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			slices.Sort(out)
			return out
		}
		for name, s := range map[string]any{
			"whole run": nil,
			"one file":  scope("a.ts"),
			"wildcards": scope("x_%.ts"),
			"two files": scope("A.ts", "pkg/a.ts"),
			"late file": scope("late.ts"),
			"uncovered": scope("plain.ts"),
			"unknown":   scope("nowhere.ts", ""),
			"repeated":  scope("a.ts", "a.ts"),
			"no files":  scope(),
		} {
			for run := int64(1); run <= 3; run++ {
				want, got := ids(contradictedReferenceSQL, run, s), ids(contradictedSQL, run, s)
				if !slices.Equal(got, want) {
					t.Errorf("seed %d run %d %s: got %v, want %v", seed, run, name, got, want)
				}
				found[name] += len(want)
			}
		}
	}
	for _, name := range []string{"whole run", "one file", "wildcards", "two files", "late file", "repeated"} {
		if found[name] == 0 {
			t.Errorf("%s: no world held a contradicted edge, so nothing was compared", name)
		}
	}
	for _, name := range []string{"uncovered", "unknown", "no files"} {
		if found[name] != 0 {
			t.Errorf("%s: %d contradicted edges, want none", name, found[name])
		}
	}
}

// TestContradictedPlanProbesByFile: every read of edges is a probe of one
// file's edges. Through edges_v's evidence_file, which no index holds, each
// candidate read every edge of the run.
func TestContradictedPlanProbesByFile(t *testing.T) {
	reg := contradictedWorld(t, 1)
	tx, err := reg.db.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	assertEdgesProbedByFile(t, tx, "contradicted edges", contradictedSQL, int64(1), nil)
}

// edgeStep is a step of a query plan that reads edges, under the names the
// statements checked here give the table.
var edgeStep = regexp.MustCompile(`^(SEARCH|SCAN) (h|x|w|edges)\b`)

// assertEdgesProbedByFile fails when a step of q's plan reads edges by
// anything wider than a file, a compiler edge's (run, file, line) or a path.
func assertEdgesProbedByFile(t *testing.T, tx *sql.Tx, name, q string, args ...any) {
	t.Helper()
	plan := compilerPlanOf(t, tx, q, args...)
	probes := 0
	for step := range strings.SplitSeq(plan, "\n") {
		if !edgeStep.MatchString(step) {
			continue
		}
		probes++
		if !strings.Contains(step, "evidence_file_id=?") && !strings.Contains(step, "evidence_path=?") {
			t.Errorf("%s: a step reads edges without naming the file: %s\n%s", name, step, plan)
		}
	}
	if probes == 0 {
		t.Errorf("%s: no step reads edges, so nothing was checked:\n%s", name, plan)
	}
}
