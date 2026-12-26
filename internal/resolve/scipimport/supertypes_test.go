package scipimport

import (
	"context"
	"sort"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestInheritanceFollowsTheDeclaredClause: scip-typescript marks every
// ancestor of a class as implemented by it, whichever clause names it and
// however far up it is. The edge says what the clause says, once, and a class
// is not said to implement the class it extends.
//
//	1 interface Shape { name: string; area(): number }
//	2 class Base {}
//	3 class Mid extends Base {}
//	4 class Leaf extends Mid implements Shape { name = "x"; area() { return 1; } }
//	5 class Twin implements Base {}
func TestInheritanceFollowsTheDeclaredClause(t *testing.T) {
	ctx := context.Background()
	const path = "src/a.ts"
	reg, runID := callerRepo(t, path, "typescript", []callerSym{
		{model.KindInterface, "Shape", 1, 0, 1, 48},
		{model.KindMethod, "Shape.area", 1, 32, 1, 46},
		{model.KindClass, "Base", 2, 0, 2, 13},
		{model.KindClass, "Mid", 3, 0, 3, 25},
		{model.KindClass, "Leaf", 4, 0, 4, 80},
		{model.KindField, "Leaf.name", 4, 42, 4, 52},
		{model.KindMethod, "Leaf.area", 4, 54, 4, 76},
		{model.KindClass, "Twin", 5, 0, 5, 30},
	}, nil, "src/lib.ts", "helper")
	// callerRepo names a symbol by the whole name it is given; a member's
	// simple name is the last part of it.
	if _, err := dbOf(reg).ExecContext(ctx, `UPDATE symbols SET name = substr(name, instr(name, '.') + 1) WHERE instr(name, '.') > 0`); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		name, kind string
		line, col  int
	}{
		{"Base", "reference.extends", 3, 18},
		{"Mid", "reference.extends", 4, 19},
		{"Shape", "reference.implementation", 4, 34},
		{"Base", "reference.implementation", 5, 22},
	} {
		if _, err := dbOf(reg).ExecContext(ctx, `
			INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, start_col, resolution)
			SELECT ?, f.id, ?, ?, ?, ?, 'unresolved' FROM files f WHERE f.index_run_id = ? AND f.path = ?`,
			runID, r.name, r.kind, r.line, r.col, runID, path); err != nil {
			t.Fatal(err)
		}
	}

	const pre = "scip-typescript npm proj 1.0.0 `src/a.ts`/"
	info := func(sym, name string, kind scippb.SymbolInformation_Kind, ancestors ...string) *scippb.SymbolInformation {
		si := &scippb.SymbolInformation{Symbol: pre + sym, Kind: kind, DisplayName: name}
		for _, a := range ancestors {
			si.Relationships = append(si.Relationships, &scippb.Relationship{Symbol: pre + a, IsImplementation: true})
		}
		return si
	}
	class, field, method := scippb.SymbolInformation_Class, scippb.SymbolInformation_Field, scippb.SymbolInformation_Method
	doc := &scippb.Document{
		RelativePath: path, Language: "typescript", PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
		Symbols: []*scippb.SymbolInformation{
			info("Shape#", "Shape", scippb.SymbolInformation_Interface),
			info("Shape#name.", "name", field),
			info("Shape#area().", "area", method),
			info("Base#", "Base", class),
			info("Mid#", "Mid", class, "Base#"),
			info("Leaf#", "Leaf", class, "Mid#", "Base#", "Shape#"),
			info("Leaf#name.", "name", field, "Shape#name."),
			info("Leaf#area().", "area", method, "Shape#area()."),
			info("Twin#", "Twin", class, "Base#"),
		},
		Occurrences: []*scippb.Occurrence{
			def(pre+"Shape#", rng(0, 10, 0, 15), rng(0, 0, 0, 48)),
			def(pre+"Shape#name.", rng(0, 18, 0, 22), rng(0, 18, 0, 31)),
			def(pre+"Shape#area().", rng(0, 32, 0, 36), rng(0, 32, 0, 46)),
			def(pre+"Base#", rng(1, 6, 1, 10), rng(1, 0, 1, 13)),
			def(pre+"Mid#", rng(2, 6, 2, 9), rng(2, 0, 2, 25)),
			ref(pre+"Base#", rng(2, 18, 2, 22)),
			def(pre+"Leaf#", rng(3, 6, 3, 10), rng(3, 0, 3, 80)),
			ref(pre+"Mid#", rng(3, 19, 3, 22)),
			ref(pre+"Shape#", rng(3, 34, 3, 39)),
			def(pre+"Leaf#name.", rng(3, 42, 3, 46), rng(3, 42, 3, 52)),
			def(pre+"Leaf#area().", rng(3, 54, 3, 58), rng(3, 54, 3, 76)),
			def(pre+"Twin#", rng(4, 6, 4, 10), rng(4, 0, 4, 30)),
			ref(pre+"Base#", rng(4, 22, 4, 26)),
		},
	}
	if _, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).Import(ctx, scipFile(t, doc)); err != nil {
		t.Fatal(err)
	}
	got := inheritanceEdges(t, reg, runID)
	want := []string{
		"Leaf EXTENDS Mid exact",
		"Leaf IMPLEMENTS Shape exact",
		"Leaf.area IMPLEMENTS Shape.area exact",
		"Mid EXTENDS Base exact",
		"Twin IMPLEMENTS Base exact",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("inheritance edges:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func inheritanceEdges(t *testing.T, reg *registry.Registry, runID int64) []string {
	t.Helper()
	rows, err := dbOf(reg).QueryContext(context.Background(), `
		SELECT substr(s.fqn, instr(s.fqn, ':') + 1) || ' ' || e.kind || ' ' || substr(d.fqn, instr(d.fqn, ':') + 1) || ' ' || e.confidence
		  FROM edges_v e JOIN symbols_v s ON s.id = e.src_id JOIN symbols_v d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN ('EXTENDS', 'IMPLEMENTS')`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func TestOwnerDiffers(t *testing.T) {
	for _, c := range []struct {
		compiler, indexed string
		want              bool
	}{
		{"scip-typescript npm p 1 `a.ts`/Named#name.", "a.ts:Leaf.name", true},
		{"scip-typescript npm p 1 `a.ts`/Leaf#name.", "a.ts:Leaf.name", false},
		{"scip-typescript npm p 1 `a.ts`/Leaf#", "a.ts:Leaf", false},
		{"scip-typescript npm p 1 `a.ts`/run().", "a.ts:run", false},
		{"rust-analyzer cargo p 1 m/impl#[Leaf]run().", "m.rs:Leaf.run", false},
	} {
		if got := ownerDiffers(c.compiler, c.indexed); got != c.want {
			t.Errorf("ownerDiffers(%q, %q) = %v, want %v", c.compiler, c.indexed, got, c.want)
		}
	}
}
