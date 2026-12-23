package pipeline

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// dataVersion is SQLite's counter of commits by other connections that
// changed the database file, as db sees it.
func dataVersion(t *testing.T, db *store.DB) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRowContext(context.Background(), `PRAGMA data_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// goTypesFixture is a Go module of two packages: calls inside a package,
// across the two, and out of the repository.
func goTypesFixture() map[string]string {
	return map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.22\n",
		"lib/lib.go":   "package lib\n\nimport \"strings\"\n\nfunc Upper(s string) string { return strings.ToUpper(trim(s)) }\n\nfunc trim(s string) string { return strings.TrimSpace(s) }\n",
		"lib/more.go":  "package lib\n\nfunc Twice(s string) string { return Upper(s) + Upper(s) }\n",
		"app/app.go":   "package app\n\nimport \"example.com/m/lib\"\n\nfunc Run(s string) string { return lib.Twice(s) + helper(s) }\n\nfunc helper(s string) string { return lib.Upper(s) }\n",
		"app/other.go": "package app\n\nfunc Other() string { return Run(\"x\") }\n",
	}
}

// TestGoTypeCheckWritesNothingItAlreadyHolds: a type check that proves what
// the run already holds offers none of it to the writers. After an edit the
// check covers every package it loads, and says of nearly all their files what
// it said before; staging every edge again and replacing every file's external
// sites was 250,000 write statements for a one-file edit on a repository of
// 800 Go files, against 16,000 once unchanged facts are left alone.
func TestGoTypeCheckWritesNothingItAlreadyHolds(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, goTypesFixture())
	h.fullResolve(true)
	edges, prov := h.edgeSet(), h.edgeProvenance()
	var exact int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges_v WHERE confidence = 'exact'`).Scan(&exact); err != nil {
		t.Fatal(err)
	}
	if exact == 0 {
		t.Skip("the Go type check proved no edge here (no Go toolchain?)")
	}

	again := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if again.Err != nil || !again.Ran {
		t.Fatalf("second type check: ran=%v err=%v", again.Ran, again.Err)
	}
	if got := again.Import.Edges; got.Inserted != 0 || got.Upgraded != 0 {
		t.Errorf("a second check of unchanged code inserted %d and raised %d edges, want none", got.Inserted, got.Upgraded)
	}
	if again.Import.AlreadyProven == 0 || again.Import.AlreadyProven != again.Import.Edges.Unchanged {
		t.Errorf("a second check of unchanged code offered the writer %d of the %d edges it proved again, want none",
			again.Import.Edges.Unchanged-again.Import.AlreadyProven, again.Import.Edges.Unchanged)
	}
	diffEdges(t, "after a second check", h.edgeSet(), edges)
	diffEdges(t, "after a second check (provenance)", h.edgeProvenance(), prov)

	// The external sites and the compiler's symbol keys: writing the rows a
	// file already has changes nothing a reader in another process can see.
	type site struct {
		file      int64
		line, col int
	}
	rows, err := h.db.QueryContext(ctx, `SELECT file_id, line, col FROM external_sites ORDER BY file_id, line, col`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	byFile := map[int64][][2]int{}
	for rows.Next() {
		var s site
		if err := rows.Scan(&s.file, &s.line, &s.col); err != nil {
			t.Fatal(err)
		}
		if len(byFile[s.file]) == 0 {
			ids = append(ids, s.file)
		}
		byFile[s.file] = append(byFile[s.file], [2]int{s.line, s.col})
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		t.Fatal("the fixture's calls into the standard library left no external site")
	}
	reader := otherProcess(t, h, true)
	before := dataVersion(t, reader)
	if err := h.reg.ReplaceExternalSites(ctx, ids, byFile); err != nil {
		t.Fatal(err)
	}
	if after := dataVersion(t, reader); after != before {
		t.Errorf("replacing external sites with the rows already held wrote to the index (data_version %d -> %d)", before, after)
	}
	// A file whose sites did change is still replaced, exactly.
	first := ids[0]
	changed := map[int64][][2]int{first: {{900, 1}, {900, 1}, {901, 2}}}
	if err := h.reg.ReplaceExternalSites(ctx, []int64{first}, changed); err != nil {
		t.Fatal(err)
	}
	var n, at900 int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*), SUM(line >= 900) FROM external_sites WHERE file_id = ?`, first).Scan(&n, &at900); err != nil {
		t.Fatal(err)
	}
	if n != 2 || at900 != 2 {
		t.Errorf("after replacing a file's sites it holds %d rows, %d of them the new ones; want 2 and 2", n, at900)
	}
	// And one with none left is cleared.
	if err := h.reg.ReplaceExternalSites(ctx, []int64{first}, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM external_sites WHERE file_id = ?`, first).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("a file the compiler found no external site in still holds %d", n)
	}
}

// TestGoEditEndsInTheFullIndexEdges: after one Go file is edited, the update
// leaves exactly the edges, at exactly the confidence and provenance, that a
// full index and resolve of the edited tree hold. The update skips writing
// what the compiler proved before and still proves; nothing it proved may be
// lost or left stale by that.
func TestGoEditEndsInTheFullIndexEdges(t *testing.T) {
	edits := map[string]map[string]string{
		"comment only": {
			"lib/lib.go": goTypesFixture()["lib/lib.go"] + "\n// a comment\n",
		},
		"a call is removed and one added": {
			"app/app.go": "package app\n\nimport \"example.com/m/lib\"\n\nfunc Run(s string) string { return lib.Upper(s) + helper(s) }\n\nfunc helper(s string) string { return lib.Twice(s) }\n",
		},
		"a function is renamed": {
			"lib/lib.go":  "package lib\n\nimport \"strings\"\n\nfunc Loud(s string) string { return strings.ToUpper(trim(s)) }\n\nfunc trim(s string) string { return strings.TrimSpace(s) }\n",
			"lib/more.go": "package lib\n\nfunc Twice(s string) string { return Loud(s) + Loud(s) }\n",
			"app/app.go":  "package app\n\nimport \"example.com/m/lib\"\n\nfunc Run(s string) string { return lib.Twice(s) + helper(s) }\n\nfunc helper(s string) string { return lib.Loud(s) }\n",
		},
		"lines shift under an unchanged call": {
			"app/app.go": "package app\n\nimport \"example.com/m/lib\"\n\n// Run runs.\n//\n// It is documented now.\nfunc Run(s string) string { return lib.Twice(s) + helper(s) }\n\nfunc helper(s string) string { return lib.Upper(s) }\n",
		},
	}
	for name, edit := range edits {
		for _, engine := range []Engine{EngineV1, EngineV2} {
			t.Run(name+"/"+string(engine), func(t *testing.T) {
				ctx := context.Background()
				edited := goTypesFixture()
				for p, body := range edit {
					edited[p] = body
				}
				full := newHarness(t, edited)
				full.fullResolve(true)
				wantEdges, wantProv := full.edgeSet(), full.edgeProvenance()
				var exact int
				if err := full.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges_v WHERE confidence = 'exact'`).Scan(&exact); err != nil {
					t.Fatal(err)
				}
				if exact == 0 {
					t.Skip("the Go type check proved no edge here (no Go toolchain?)")
				}

				inc := newHarness(t, goTypesFixture())
				inc.fullResolve(true)
				for p, body := range edit {
					inc.write(p, body)
				}
				stats, err := Refresh(ctx, inc.reg, inc.runID, inc.walker, RefreshOptions{
					RunningAs: harnessBuild, Root: inc.root, Engine: engine, BacklogDir: t.TempDir(),
					Atomic: AtomicPass{Files: 200, Budget: 2e9, LockHeld: lockHeld},
				})
				if err != nil {
					t.Fatal(err)
				}
				if stats.Modified != int64(len(edit)) {
					t.Fatalf("Modified = %d, want %d", stats.Modified, len(edit))
				}
				diffEdges(t, "after the edit", inc.edgeSet(), wantEdges)
				diffEdges(t, "after the edit (provenance)", inc.edgeProvenance(), wantProv)
			})
		}
	}
}
