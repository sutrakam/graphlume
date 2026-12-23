package pipeline

import (
	"context"
	"fmt"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// TestCutCandidateListBindsNothingFromTheWindow: `helper` and `Do` each have
// 1,001 definitions, one more than registry.DefaultPerNameLimit, and package
// zz's sort last, outside the rows read. zz's calls bound to package aa's `Do`
// (a wrong edge) and to nothing at all (`helper`, recorded as matching no
// definition), with no word that a list had been cut.
func TestCutCandidateListBindsNothingFromTheWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("indexes 1,003 files")
	}
	files := map[string]string{"go.mod": "module example.com/fx\n\ngo 1.22\n"}
	for _, d := range []string{"aa", "zz"} {
		files[d+"/h.go"] = "package " + d + "\n\nfunc helper() int { return -1 }\n\ntype Z struct{}\n\nfunc (Z) Do() int { return 7 }\n"
	}
	files["zz/main.go"] = "package zz\n\nfunc Run() int { return helper() }\n\nfunc Run2() int { z := Z{}; return z.Do() }\n"
	// 999 more, between aa and zz in candidate order: 1,001 in all.
	for i := 0; i < registry.DefaultPerNameLimit-1; i++ {
		files[fmt.Sprintf("pkg/m%04d/h.go", i)] = fmt.Sprintf(
			"package m%04d\n\nfunc helper() int { return %d }\n\ntype S struct{}\n\nfunc (S) Do() int { return 1 }\n", i, i)
	}
	h := newHarness(t, files)
	ctx := context.Background()

	var defs int
	if err := h.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM symbols WHERE index_run_id = ? AND name = 'helper'`, h.runID).Scan(&defs); err != nil {
		t.Fatal(err)
	}
	if defs != registry.DefaultPerNameLimit+1 {
		t.Fatalf("fixture defines helper %d times, want %d", defs, registry.DefaultPerNameLimit+1)
	}

	stats, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{})
	if err != nil {
		t.Fatal(err)
	}

	rows, err := h.db.QueryContext(ctx, `
		SELECT src.name, d.name, f.path FROM edges_v e
		  JOIN symbols src ON src.id = e.src_id JOIN files sf ON sf.id = src.file_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files f ON f.id = d.file_id
		 WHERE e.index_run_id = ? AND sf.path = 'zz/main.go' AND d.name IN ('helper', 'Do')`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var src, dst, path string
		if err := rows.Scan(&src, &dst, &path); err != nil {
			t.Fatal(err)
		}
		if path != "zz/h.go" {
			t.Errorf("%s's call to %s bound to %s, a definition outside its package", src, dst, path)
		}
		got[src+"->"+dst] = path
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// The directory the calls are written in holds the definitions, and the
	// guided look reads it past the window.
	for _, want := range []string{"Run->helper", "Run2->Do"} {
		if got[want] != "zz/h.go" {
			t.Errorf("%s: bound to %q, want zz/h.go", want, got[want])
		}
	}

	if stats.TruncatedNames != 2 {
		t.Errorf("TruncatedNames = %d, want 2 (helper and Do)", stats.TruncatedNames)
	}
	if stats.CapTruncated == 0 {
		t.Error("CapTruncated = 0: answers made from a cut list were kept, or not counted")
	}
}
