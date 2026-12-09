package analyze

import (
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/db"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestConstantUsesCreditTheFirstUse: a function names two SQL constants that
// both write the same table. It is credited once per table and kind of
// access, from the constant it names first in the source, every time. The
// constants were visited in map order, so which statement the edge cited
// (INSERT at high, or UPDATE ... dynamically assembled at low) changed from one
// run to the next: registry.UpgradeEdges did exactly this.
func TestConstantUsesCreditTheFirstUse(t *testing.T) {
	const path = "store/upgrade.go"
	src := []byte("const insertSQL = `INSERT INTO edges_v ...`\n" + // 1
		"const updateSQL = `UPDATE edges_v ...` + rank\n" + // 2
		"\n" + // 3
		"func Apply() {\n" + // 4
		"\texec(insertSQL)\n" + // 5
		"\texec(updateSQL)\n" + // 6
		"\texec(insertSQL)\n" + // 7
		"}\n") // 8
	span := func(kind model.EntityKind, name string, from, to int) model.Symbol {
		return model.Symbol{Kind: kind, Name: name,
			Range: model.Range{Start: model.Position{Line: from}, End: model.Position{Line: to}}}
	}
	symbols := []model.Symbol{
		span(model.KindConstant, "insertSQL", 1, 1),
		span(model.KindConstant, "updateSQL", 2, 2),
		span(model.KindFunction, "Apply", 4, 8),
	}
	accesses := []Access{
		{Table: "edges", Mode: db.AccessWrite, Verb: "UPDATE", SrcSymbolFQN: model.DefaultFQN(path, "updateSQL"), Line: 2},
		{Table: "edges", Mode: db.AccessWrite, Verb: "INSERT", SrcSymbolFQN: model.DefaultFQN(path, "insertSQL"), Line: 1, Certain: true},
	}
	want := fmt.Sprint([]Access{{Table: "edges", Mode: db.AccessWrite, Verb: "INSERT via insertSQL",
		SrcSymbolFQN: model.DefaultFQN(path, "Apply"), Line: 5, Certain: true}})
	for i := 0; i < 50; i++ {
		got := constantUses(path, src, symbols, accesses, newEnclosureIndex(path, symbols))
		if fmt.Sprint(got) != want {
			t.Fatalf("attempt %d: %v, want %v", i, got, want)
		}
	}
}
