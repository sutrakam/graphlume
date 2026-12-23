package registry

import (
	"context"
	"testing"
)

func TestHeuristicCallEdgesAreTheResolversClaims(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	got, err := reg.HeuristicCallEdges(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 11 heuristic CALLS edges in pkg/a.go and 2 in web/app.ts; the compiler's
	// REFERENCES edges are not the resolver's and do not appear.
	if len(got) != 13 {
		t.Fatalf("got %d edges, want 13: %+v", len(got), got)
	}
	first := got[0]
	if first.File != "pkg/a.go" || first.Line != 101 || first.Language != "go" || first.Kind != "CALLS" ||
		first.Confidence != "high" || first.DstName != "callee" || first.DstFQN != "pkg.B" || first.DstFile != "pkg/a.go" {
		t.Fatalf("first edge = %+v", first)
	}
	if last := got[12]; last.File != "web/app.ts" || last.Language != "typescript" {
		t.Fatalf("last edge = %+v", last)
	}
}

func TestHeuristicCallEdgesKeepTheTierBeforeAnUpgrade(t *testing.T) {
	reg := seedAdjudication(t, false)
	ctx := context.Background()
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges_v SET confidence='exact', source='compiler',
		prior_confidence='low', prior_source='source_code' WHERE evidence_line=109`); err != nil {
		t.Fatal(err)
	}
	got, _ := reg.HeuristicCallEdges(ctx, 1)
	for _, e := range got {
		if e.Line == 109 && e.Confidence != "low" {
			t.Fatalf("upgraded edge reported as %q, want the resolver's low", e.Confidence)
		}
	}
	if len(got) != 13 {
		t.Fatalf("upgraded edge dropped: %d", len(got))
	}
}
