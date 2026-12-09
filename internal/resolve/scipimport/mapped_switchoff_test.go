package scipimport

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestReattributedRelationsAreHighWithTheSwitchOff: a relation whose source
// the importer found by enclosing span or the file anchor is a mapping, not a
// compiler fact, so it is never stored exact, even with engine.edge_correctness
// off (the default). The switch decides how mapped facts are ranked, not
// whether a guess may pass as proof; the LSP bridge applies the same rule
// (provenOnlyIfDirect in internal/lsp/bridge.go).
func TestReattributedRelationsAreHighWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	ctx := context.Background()
	reg, runID, _ := proofRepo(t)
	addParsedReferences(t, reg, runID)
	path := scipFile(t, topLevelDocs()...)
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).Import(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reattributed != 2 || res.Mapped != 2 {
		t.Fatalf("Reattributed=%d Mapped=%d, want 2 and 2", res.Reattributed, res.Mapped)
	}
	var high int
	if err := dbOf(reg).QueryRowContext(ctx,
		`SELECT count(*) FROM edges_v WHERE source = ? AND confidence = ?`,
		string(model.SourceCompiler), string(model.ConfidenceHigh)).Scan(&high); err != nil {
		t.Fatal(err)
	}
	if high != 2 {
		t.Fatalf("%d compiler edges at high with the switch off, want the 2 reattributed ones", high)
	}
	// The direct compiler facts of the same import stay exact.
	var exact int
	if err := dbOf(reg).QueryRowContext(ctx,
		`SELECT count(*) FROM edges_v WHERE source = ? AND confidence = ?`,
		string(model.SourceCompiler), string(model.ConfidenceExact)).Scan(&exact); err != nil {
		t.Fatal(err)
	}
	if exact == 0 {
		t.Fatal("no exact compiler edge left: a direct compiler fact was downgraded")
	}
}
