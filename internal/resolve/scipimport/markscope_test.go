package scipimport

import (
	"context"
	"fmt"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
)

const tsSkipGetSym = "scip-typescript npm proj 1.0.0 `src/skipped.ts`/get()."

// overlapRepo is proofRepo with a second definition named get, in
// skipped.ts at line 20, so that two projects can resolve the get of
// use.ts:12 to different definitions.
func overlapRepo(t *testing.T) (*registry.Registry, int64) {
	t.Helper()
	reg, runID, _ := proofRepo(t)
	if _, err := dbOf(reg).ExecContext(context.Background(), `
		INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, start_line, end_line, confidence, source)
		SELECT ?, id, 'function', 'get', 'src/skipped.ts:get', 20, 22, 'high', 'source_code'
		  FROM files WHERE index_run_id = ? AND path = ?`, runID, runID, tsSkip); err != nil {
		t.Fatal(err)
	}
	return reg, runID
}

// otherProjectDocs is a second project's view: the get on use.ts:12 is the
// one skipped.ts defines.
func otherProjectDocs() []*scippb.Document {
	enc := scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart
	return []*scippb.Document{
		{
			RelativePath: tsSkip, Language: "typescript", PositionEncoding: enc,
			Symbols:     []*scippb.SymbolInformation{{Symbol: tsSkipGetSym, Kind: scippb.SymbolInformation_Function, DisplayName: "get"}},
			Occurrences: []*scippb.Occurrence{def(tsSkipGetSym, rng(19, 9, 19, 12), rng(19, 0, 21, 1))},
		},
		{
			RelativePath: tsUse, Language: "typescript", PositionEncoding: enc,
			Symbols: []*scippb.SymbolInformation{{Symbol: tsUseSym, Kind: scippb.SymbolInformation_Function, DisplayName: "run"}},
			Occurrences: []*scippb.Occurrence{
				def(tsUseSym, rng(3, 9, 3, 12), rng(3, 0, 20, 1)),
				ref(tsSkipGetSym, rng(11, 8, 11, 11)),
				ref(tsGetSym, rng(12, 8, 12, 11)),
			},
		},
	}
}

// TestMarkScopeSettlesAsTheWholeRunDoes imports overlapping projects one
// after another, in several orders, once with every import settling the
// whole run (no MarkScope, as before) and once with the imports sharing a
// MarkScope. Each import's settlement counts, and every reference's state and
// target after the pass, are the same.
func TestMarkScopeSettlesAsTheWholeRunDoes(t *testing.T) {
	ctx := context.Background()
	projects := map[string][]*scippb.Document{"own": tsDocs(), "other": otherProjectDocs()}
	final := map[string]string{}
	for _, order := range [][]string{{"own", "other"}, {"other", "own"}, {"own", "other", "own"}, {"other", "own", "other"}} {
		t.Run(strings.Join(order, "-"), func(t *testing.T) {
			pass := func(shared bool) (string, []registry.CompilerResolutionStats) {
				reg, runID := overlapRepo(t)
				var scope *MarkScope
				if shared {
					scope = &MarkScope{}
				}
				var stats []registry.CompilerResolutionStats
				for _, name := range order {
					imp := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"})
					if scope != nil {
						imp.ShareMarkScope(scope)
					}
					res, err := imp.Import(ctx, scipFile(t, projects[name]...))
					if err != nil {
						t.Fatalf("import %s: %v", name, err)
					}
					stats = append(stats, res.Resolutions)
				}
				rows, err := dbOf(reg).QueryContext(ctx, `
					SELECT id, start_line, name, resolution, resolution_source, prior_resolution,
					       COALESCE(resolved_symbol_id, 0)
					  FROM symbol_references WHERE index_run_id = ? ORDER BY id`, runID)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = rows.Close() }()
				var b strings.Builder
				for rows.Next() {
					var id, dst int64
					var line int
					var n, res, src, prior string
					if err := rows.Scan(&id, &line, &n, &res, &src, &prior, &dst); err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(&b, "%d %s@%d %s/%s/%s -> %d\n", id, n, line, res, src, prior, dst)
				}
				return b.String(), stats
			}
			wantRefs, wantStats := pass(false)
			gotRefs, gotStats := pass(true)
			final[strings.Join(order, "-")] = wantRefs
			if fmt.Sprint(gotStats) != fmt.Sprint(wantStats) {
				t.Errorf("settlement counts per import:\n scoped %+v\n whole  %+v", gotStats, wantStats)
			}
			if gotRefs != wantRefs {
				t.Errorf("references differ.\nscoped:\n%s\nwhole run:\n%s", gotRefs, wantRefs)
			}
			var settled int64
			for _, s := range wantStats {
				settled += s.Bound + s.Confirmed
			}
			if settled == 0 {
				t.Fatalf("no import settled anything; the comparison proves nothing:\n%s", wantRefs)
			}
		})
	}
	// The two projects disagree about use.ts:12, so the order decides it: the
	// fixture reaches the case the scope has to get right.
	if final["own-other"] == final["other-own"] {
		t.Fatalf("the order of the imports changed nothing; the projects do not overlap:\n%s", final["own-other"])
	}
}
