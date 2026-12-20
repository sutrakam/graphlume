package registry

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// FieldResolvers runs at the end of every full index, GraphQL or not. It must
// start from the schema fields (doc-marked, usually none) and look methods up
// by their names: driven from the methods, every method was checked against
// every symbol of its name, which is quadratic in the overloads of one name.
// A C# library of extension-method overloads (Humanizer's Humanize, synthetic
// 700 files of 30 overloaded names) spent 42 s of a 76 s cold index there.
func TestFieldResolversStartFromTheSchemaFields(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	const doc = "graphql schema field"
	add := func(fid int64, kind model.EntityKind, name, fqn, d string, line int) {
		t.Helper()
		if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: fqn, Doc: d,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 1}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
			t.Fatal(err)
		}
	}
	schema, err := w.AddFile(ctx, &model.File{Path: "schema.graphql", Language: "graphql", ContentHash: "s", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	add(schema, model.KindField, "Humanize", "schema.graphql:Query.Humanize", doc, 1)
	for i := 0; i < 40; i++ {
		path := fmt.Sprintf("Ext%d.cs", i)
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "c_sharp", ContentHash: path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		for m := 0; m < 10; m++ {
			add(fid, model.KindMethod, "Humanize", fmt.Sprintf("%s:Ext%d.Humanize", path, i), "", 1+2*m)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	got, err := r.FieldResolvers(ctx, run.ID, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 400 || got[0].FieldFQN != "schema.graphql:Query.Humanize" {
		t.Fatalf("FieldResolvers = %d pairs, first %+v; want 400 for the one field", len(got), got[0])
	}

	rows, err := r.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+fieldResolversSQL, run.ID, doc)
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
	if len(plan) == 0 || !strings.HasPrefix(plan[0], "SEARCH f ") && !strings.HasPrefix(plan[0], "SCAN f") {
		t.Fatalf("the plan does not start from the schema fields:\n%s", strings.Join(plan, "\n"))
	}
}
