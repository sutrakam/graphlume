package scipimport

import (
	"context"
	"sort"
	"testing"
)

func (p *Proof) coverForTest(path, tool string) {
	if p.covered == nil {
		p.covered = map[string]string{}
	}
	p.covered[path] = tool
}

func TestApplyScopedRecordsOnlyTheNamedFilesAndWritesNoVerdicts(t *testing.T) {
	ctx := context.Background()
	reg, runID, _ := proofRepo(t)
	p := NewProof()
	p.coverForTest(tsSvc, "scip-typescript")
	p.coverForTest(tsUse, "scip-typescript")

	n, err := p.ApplyScoped(ctx, reg, runID, []string{tsSvc})
	if err != nil || n != 1 {
		t.Fatalf("ApplyScoped = %d, %v", n, err)
	}
	rows, err := dbOf(reg).QueryContext(ctx, `
		SELECT f.path FROM compiler_coverage c JOIN files f ON f.id = c.file_id WHERE c.index_run_id = ?`, runID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		got = append(got, s)
	}
	_ = rows.Close()
	if len(got) != 1 || got[0] != tsSvc {
		t.Fatalf("covered = %v", got)
	}
	var marked int
	if err := dbOf(reg).QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_references WHERE index_run_id = ? AND resolution_source IN ('compiler_other','compiler_installed')`,
		runID).Scan(&marked); err != nil || marked != 0 {
		t.Fatalf("scoped apply wrote %d verdict marks (%v)", marked, err)
	}
	if n, err := p.ApplyScoped(ctx, reg, runID, nil); err != nil || n != 0 {
		t.Fatalf("empty scope = %d, %v", n, err)
	}
}

func TestCoveredIsACopyAndUncoverDrops(t *testing.T) {
	p := NewProof()
	p.coverForTest("a.ts", "scip-typescript")
	p.coverForTest("b.ts", "scip-typescript")
	c := p.Covered()
	delete(c, "a.ts")
	if len(p.Covered()) != 2 {
		t.Fatal("Covered returned the live map")
	}
	p.Uncover([]string{"a.ts"})
	keys := make([]string, 0)
	for k := range p.Covered() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 1 || keys[0] != "b.ts" {
		t.Fatalf("after Uncover = %v", keys)
	}
}
