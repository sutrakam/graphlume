package pipeline

import (
	"context"
	"testing"
)

func goFieldFixture() map[string]string {
	return map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.22\n",
		"lib/lib.go": "package lib\n\ntype Command struct {\n\tDistance int\n\tName     string\n}\n",
		"app/app.go": "package app\n\nimport \"example.com/m/lib\"\n\nfunc Read(c *lib.Command) int { return c.Distance }\n\nfunc Write(c *lib.Command) { c.Distance = 2 }\n",
		// A field of a type written inside a function, named like the one
		// function of the file.
		"app/cases.go": "package app\n\nfunc label() string {\n\tfor _, c := range []struct{ label string }{{label: \"x\"}} {\n\t\treturn c.label\n\t}\n\treturn \"\"\n}\n",
	}
}

type fieldUse struct {
	src, kind, confidence string
	line                  int
}

func (h *harness) usesOf(name, kind string) []fieldUse {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT s.name, e.kind, e.confidence, e.evidence_line
		  FROM edges_v e
		  JOIN symbols s ON s.id = e.src_id
		  JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND d.name = ? AND d.kind = ?
		 ORDER BY e.evidence_line, e.kind`, h.runID, name, kind)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []fieldUse
	for rows.Next() {
		var u fieldUse
		if err := rows.Scan(&u.src, &u.kind, &u.confidence, &u.line); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, u)
	}
	return out
}

// TestGoTypesRecordsTheReadsOfAField: a read is an exact relationship, a write
// is the one the parser recorded raised to exact and not a second row, and an
// update of either file ends in what a full index holds.
func TestGoTypesRecordsTheReadsOfAField(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, goFieldFixture())
	h.fullResolve(true)
	got := h.usesOf("Distance", "field")
	want := []fieldUse{{"Read", "REFERENCES", "exact", 5}, {"Write", "WRITES", "exact", 7}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("uses of the field = %+v, want %+v", got, want)
	}
	if got := h.usesOf("label", "function"); len(got) != 0 {
		t.Errorf("uses of a field were joined to the function of its name: %+v", got)
	}

	for name, edit := range map[string]map[string]string{
		"the declaration moves": {"lib/lib.go": "package lib\n\n// Command is one.\ntype Command struct {\n\tName     string\n\tDistance int\n}\n"},
		"a read is added":       {"app/app.go": goFieldFixture()["app/app.go"] + "\nfunc Again(c lib.Command) bool { return c.Distance > 4 }\n"},
		"a read is removed":     {"app/app.go": "package app\n\nimport \"example.com/m/lib\"\n\nfunc Write(c *lib.Command) { c.Distance = 2 }\n"},
	} {
		t.Run(name, func(t *testing.T) {
			edited := goFieldFixture()
			for p, body := range edit {
				edited[p] = body
			}
			full := newHarness(t, edited)
			full.fullResolve(true)

			inc := newHarness(t, goFieldFixture())
			inc.fullResolve(true)
			for p, body := range edit {
				inc.write(p, body)
			}
			if _, err := Refresh(ctx, inc.reg, inc.runID, inc.walker, RefreshOptions{
				RunningAs: harnessBuild, Root: inc.root, Engine: EngineV2, BacklogDir: t.TempDir(),
				Atomic: AtomicPass{Files: 200, Budget: 2e9, LockHeld: lockHeld},
			}); err != nil {
				t.Fatal(err)
			}
			diffEdges(t, "after the edit", inc.edgeSet(), full.edgeSet())
			diffEdges(t, "after the edit (provenance)", inc.edgeProvenance(), full.edgeProvenance())
		})
	}
}
