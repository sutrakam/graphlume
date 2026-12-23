package pipeline

import (
	"context"
	"slices"
	"testing"
)

// TestHeuristicInheritanceMatchesTheViewRead: the supertype edges of a set of
// files are found through the edges' own evidence columns, each indexed, and
// are the ones matching the view's computed evidence_file found: by a scan of
// every edge of the run, 0.4 s a call on a run of 120,000 edges.
func TestHeuristicInheritanceMatchesTheViewRead(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"src/p/Base.java":  "package p;\n\nclass Base {\n  void run() {}\n}\n",
		"src/p/Shape.java": "package p;\n\ninterface Shape {\n  void draw();\n}\n",
		"src/p/A.java":     "package p;\n\nclass A extends Base implements Shape {\n  public void draw() {}\n}\n",
		"src/q/B.java":     "package q;\n\nimport p.Base;\n\nclass B extends Base {\n}\n",
		"src/q/C.java":     "package q;\n\nclass C {\n}\n",
	})
	h.resolveAll()
	// An edge stored by path: its evidence names a file the run does not hold.
	if _, err := h.db.ExecContext(ctx, `
		INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		SELECT ?, c.id, b.id, 'EXTENDS', 'medium', 'gone/Old.java', 3, 1, 'inferred'
		  FROM symbols c, symbols b WHERE c.name = 'C' AND b.name = 'Base' AND c.index_run_id = ? AND b.index_run_id = ?`,
		h.runID, h.runID, h.runID); err != nil {
		t.Fatal(err)
	}
	viewRead := func(paths []string) []string {
		var out []string
		for _, p := range paths {
			rows, err := h.db.QueryContext(ctx, `
				SELECT e.evidence_file, e.kind, s.name, d.name
				  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
				 WHERE e.id IN (
				       SELECT id FROM edges_v WHERE index_run_id = ?1 AND evidence_file = ?2
				       UNION
				       SELECT e2.id FROM files f JOIN symbols x ON x.file_id = f.id JOIN edges_v e2 ON e2.src_id = x.id
				        WHERE f.index_run_id = ?1 AND f.path = ?2
				       UNION
				       SELECT e3.id FROM files f JOIN symbols x ON x.file_id = f.id JOIN edges_v e3 ON e3.dst_id = x.id
				        WHERE f.index_run_id = ?1 AND f.path = ?2)
				   AND e.kind IN ('EXTENDS','IMPLEMENTS') AND e.source <> 'compiler'`, h.runID, p)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var f, k, s, d string
				if err := rows.Scan(&f, &k, &s, &d); err != nil {
					t.Fatal(err)
				}
				out = append(out, f+" "+k+" "+s+" "+d)
			}
			_ = rows.Close()
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	total := 0
	for _, paths := range [][]string{
		{"src/p/A.java"}, {"src/p/Base.java"}, {"src/q/B.java"}, {"src/q/C.java"}, {"gone/Old.java"},
		{"src/p/A.java", "src/q/B.java", "gone/Old.java"}, {"nowhere.java"},
	} {
		pairs, err := h.reg.HeuristicInheritance(ctx, h.runID, paths)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range pairs {
			got = append(got, p.File+" "+p.Kind+" "+p.Sub+" "+p.Super)
		}
		slices.Sort(got)
		got = slices.Compact(got)
		want := viewRead(paths)
		total += len(want)
		if !slices.Equal(got, want) {
			t.Errorf("%v:\n got  %q\n want %q", paths, got, want)
		}
	}
	if total < 4 {
		t.Fatalf("the fixture has %d supertype edges across the cases; the comparison proves nothing", total)
	}
	if got := h.inheritanceOf("gone/Old.java"); len(got) != 1 {
		t.Errorf("the edge stored by path was read %d times for its path, want once", len(got))
	}
}

func (h *harness) inheritanceOf(path string) []string {
	h.t.Helper()
	pairs, err := h.reg.HeuristicInheritance(context.Background(), h.runID, []string{path})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, p := range pairs {
		out = append(out, p.File+" "+p.Kind+" "+p.Sub+" "+p.Super)
	}
	return out
}
