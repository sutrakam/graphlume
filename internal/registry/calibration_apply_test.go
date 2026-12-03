package registry

import (
	"context"
	"testing"
)

func TestApplyCalibrationTouchesOnlyTheCellsResolverEdges(t *testing.T) {
	reg := seedAdjudication(t, true)
	ctx := context.Background()
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges SET detail='name match' WHERE source='source_code' AND evidence_line IN (101,102,10)`); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.db.ExecContext(ctx, `UPDATE edges SET prior_confidence='high', prior_source='source_code' WHERE source='source_code' AND evidence_line=102`); err != nil {
		t.Fatal(err)
	}
	n, err := reg.ApplyCalibration(ctx, 1, []TierOverride{{Language: "go", Reason: "name match", Tier: "medium"}})
	if err != nil {
		t.Fatal(err)
	}
	// 101 changes; 102 was upgraded (prior_source set) and keeps its tier;
	// web/app.ts:10 is typescript, another cell; compiler edges are untouched.
	if n != 1 {
		t.Fatalf("changed %d edges, want 1", n)
	}
	var tier string
	_ = reg.db.QueryRowContext(ctx, `SELECT confidence FROM edges WHERE source='source_code' AND evidence_line=101`).Scan(&tier)
	if tier != "medium" {
		t.Fatalf("101 = %q", tier)
	}
	var exact int
	_ = reg.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges WHERE source='compiler' AND confidence='exact'`).Scan(&exact)
	if exact != 13 {
		t.Fatalf("compiler edges changed: %d exact", exact)
	}
	if _, err := reg.ApplyCalibration(ctx, 1, []TierOverride{{Language: "go", Reason: "x", Tier: "exact"}}); err == nil {
		t.Fatal("an exact override must be refused")
	}
}
