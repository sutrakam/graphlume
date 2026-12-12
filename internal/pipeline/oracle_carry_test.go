package pipeline

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
)

// fullOver is a full index of tree published OVER the index prev holds, which
// is what `graphlume index --full` is on a repository that already has one:
// the new run is written and bound while the previous one is still current,
// the last good compiler proof of Go packages that do not parse is carried
// across (CarryGoProof), and only then is the run published and resolved. prev
// is consumed: publishing retires its run.
func fullOver(t testing.TB, prev *harness, tree map[string]string, withTypes bool) *harness {
	t.Helper()
	ctx := context.Background()
	cfg := config.Defaults()
	root := t.TempDir()
	writeTree(t, root, tree)
	reg := prev.reg
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	walker, err := fs.NewWalker(root, cfg)
	if err != nil {
		t.Fatal(err)
	}
	sink := NewRegistrySink(w)
	if _, err := NewRunner(walker, Options{}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// What `graphlume index` binds before publishing.
	ropts := ResolveOptions{}
	if withTypes {
		ropts.RepoRoot = root
	}
	if _, err := Resolve(ctx, reg, run.ID, ropts); err != nil {
		t.Fatal(err)
	}
	if withTypes {
		if out := CarryGoProof(ctx, reg, prev.runID, run.ID, root); out.Err != nil {
			t.Fatalf("carry go proof: %v", out.Err)
		}
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, root: root, db: prev.db, reg: reg, walker: walker, runID: run.ID}
	h.fullResolve(withTypes)
	return h
}

// callEdges lists the CALLS edges of the harness's run as
// "caller>callee confidence/source detail", sorted.
func callEdges(t testing.TB, h *harness) []string {
	t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT s.name, d.name, e.confidence, e.source, COALESCE(e.detail, '')
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS'
		 ORDER BY s.name, d.name, e.evidence_line`, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s, d, c, src, det string
		if err := rows.Scan(&s, &d, &c, &src, &det); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s>%s %s/%s %s", s, d, c, src, det))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// proofOf is the edge from caller to callee, or "" when there is none.
func proofOf(t testing.TB, h *harness, caller, callee string) string {
	t.Helper()
	for _, e := range callEdges(t, h) {
		if strings.HasPrefix(e, caller+">"+callee+" ") {
			return strings.TrimPrefix(e, caller+">"+callee+" ")
		}
	}
	return ""
}

const (
	proved  = "exact/compiler go/types (built in)"
	guessed = "high/source_code"
)

// carriedFor is the edge a package that did not parse leaves standing.
func carriedFor(pkg string) string {
	return "exact/compiler " + registry.CarriedDetail("go/types (built in)", pkg)
}

var carryBase = map[string]string{
	"go.mod": "module example.com/inc\n\ngo 1.22\n",
	"p/p.go": "package p\n\nfunc F() int { return 1 }\n",
	"p/o.go": "package p\n\nfunc Other() int { return 2 }\n",
	"q/q.go": "package q\n\nimport \"example.com/inc/p\"\n\nfunc G() int { return p.F() }\n",
}

const (
	brokenO1 = "package p\n\nfunc Other() int { return 2 \n"
	brokenO2 = "package p\n\nfunc Other() int {\n"
	goodO    = "package p\n\nfunc Other() int { return 2 }\n"
)

// TestOracleCarriedProof is the decision on a package that stops parsing,
// asserted: GraphLume keeps the compiler's last good proof of calls into and
// within it, marks it, and drops it when the real check can judge again.
// Every history is replayed twice against a full rebuild OVER the previous
// index (fullOver), the way `graphlume index --full` builds on an existing
// one; both incremental engines must leave what that leaves.
//
// bothEngines is false where the edit is in a file the proof is evidenced in
// or points into: engine v1 replaces that file's symbols and so cannot keep
// the proof of an edge that file ends (the default engine's limit, stated in
// CHANGELOG.md under 1.1.0).
func TestOracleCarriedProof(t *testing.T) {
	// The package keeps a test file, a generated file and a file the build
	// constraints exclude, to say what is and is not read.
	withExtras := func() map[string]string {
		m := map[string]string{}
		for k, v := range carryBase {
			m[k] = v
		}
		m["p/p_test.go"] = "package p\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n\nfunc helper() int { return 1 }\n"
		return m
	}
	cases := []struct {
		name       string
		trees      []map[string]string
		bothEngine bool
		// want[i] is checked after step i (1-based): caller, callee, the
		// edge's confidence/source and detail; "" for no edge.
		want map[int][][3]string
	}{
		{
			name:       "break-then-fix",
			trees:      history(carryBase, []equivOp{writeOp("p/o.go", brokenO1)}, []equivOp{writeOp("p/o.go", goodO)}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
				2: {{"G", "F", proved}},
			},
		},
		{
			name: "two-consecutive-breaks",
			trees: history(carryBase,
				[]equivOp{writeOp("p/o.go", brokenO1)},
				[]equivOp{writeOp("p/o.go", brokenO2)},
				[]equivOp{writeOp("p/o.go", goodO)}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
				2: {{"G", "F", carriedFor("p")}},
				3: {{"G", "F", proved}},
			},
		},
		{
			name: "package-deleted",
			trees: history(carryBase,
				[]equivOp{writeOp("p/o.go", brokenO1)},
				[]equivOp{removeOp("p/o.go"), removeOp("p/p.go")}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
				2: {{"G", "F", ""}},
			},
		},
		{
			name: "target-renamed-while-broken",
			trees: history(carryBase,
				[]equivOp{writeOp("p/o.go", brokenO1)},
				[]equivOp{writeOp("p/p.go", "package p\n\nfunc F2() int { return 1 }\n")},
				[]equivOp{writeOp("p/o.go", goodO)}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
				2: {{"G", "F", ""}},
				3: {{"G", "F", ""}},
			},
		},
		{
			// The real check disagrees once the package parses: F is no longer
			// a function, and the proof must go rather than keep claiming it.
			name: "fixed-and-the-check-disagrees",
			trees: history(carryBase,
				[]equivOp{writeOp("p/o.go", brokenO1)},
				[]equivOp{
					writeOp("p/o.go", goodO),
					writeOp("p/p.go", "package p\n\nvar F = func() int { return 1 }\n"),
				}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
			},
		},
		{
			name: "edit-the-importer-while-the-package-is-broken",
			trees: history(carryBase,
				[]equivOp{writeOp("p/o.go", brokenO1)},
				[]equivOp{writeOp("q/q.go", "package q\n\nimport \"example.com/inc/p\"\n\n// G calls F.\nfunc G() int { return p.F() }\n")},
				[]equivOp{writeOp("p/o.go", goodO)}),
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}},
				2: {{"G", "F", carriedFor("p")}},
				3: {{"G", "F", proved}},
			},
		},
		{
			name: "test-file-only",
			trees: history(withExtras(),
				[]equivOp{writeOp("p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n\nfunc helper() int { return 1 \n")},
				[]equivOp{writeOp("p/p_test.go", "package p\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { _ = F() }\n\nfunc helper() int { return 1 }\n")}),
			want: map[int][][3]string{
				// q still calls into a package that parses: judged as ever.
				1: {{"G", "F", proved}, {"TestF", "F", carriedFor("p")}},
				2: {{"G", "F", proved}, {"TestF", "F", proved}},
			},
		},
		{
			name: "build-tag-excluded-file",
			trees: history(func() map[string]string {
				m := map[string]string{}
				for k, v := range carryBase {
					m[k] = v
				}
				m["p/skip.go"] = "//go:build ignore\n\npackage p\n\nfunc Skipped() int { return 3 }\n"
				return m
			}(),
				[]equivOp{writeOp("p/skip.go", "//go:build ignore\n\npackage p\n\nfunc Skipped() int { return 3 \n")}),
			bothEngine: true,
			want: map[int][][3]string{
				// The check never reads the file, so nothing is carried.
				1: {{"G", "F", proved}},
			},
		},
		{
			name: "vendored-file",
			trees: history(func() map[string]string {
				m := map[string]string{}
				for k, v := range carryBase {
					m[k] = v
				}
				m["vendor/example.com/x/x.go"] = "package x\n\nfunc X() int { return 1 }\n"
				return m
			}(),
				[]equivOp{writeOp("vendor/example.com/x/x.go", "package x\n\nfunc X() int { return 1 \n")}),
			bothEngine: true,
			want: map[int][][3]string{
				1: {{"G", "F", proved}},
			},
		},
		{
			name: "generated-file",
			trees: history(func() map[string]string {
				m := map[string]string{}
				for k, v := range carryBase {
					m[k] = v
				}
				m["p/gen.go"] = "// Code generated by hand. DO NOT EDIT.\n\npackage p\n\nfunc Gen() int { return F() }\n"
				return m
			}(),
				[]equivOp{writeOp("p/gen.go", "// Code generated by hand. DO NOT EDIT.\n\npackage p\n\nfunc Gen() int { return F() }\n\nfunc broken() int { return 1 \n")},
				[]equivOp{writeOp("p/gen.go", "// Code generated by hand. DO NOT EDIT.\n\npackage p\n\nfunc Gen() int { return F() }\n")}),
			want: map[int][][3]string{
				1: {{"G", "F", carriedFor("p")}, {"Gen", "F", carriedFor("p")}},
				2: {{"G", "F", proved}, {"Gen", "F", proved}},
			},
		},
	}
	for _, tc := range cases {
		engines := []string{"v2"}
		if tc.bothEngine {
			engines = []string{"v1", "v2"}
		}
		for _, eng := range engines {
			t.Run(tc.name+"/"+eng, func(t *testing.T) {
				t.Setenv("GRAPHLUME_TEST_ENGINE", eng)
				seen := map[int]bool{}
				diverged := replayWith(t, "carry/"+tc.name+"/"+eng, len(tc.trees), true,
					func(i int, inc, full *harness) {
						seen[i] = true
						for _, w := range tc.want[i] {
							for side, h := range map[string]*harness{"incremental": inc, "full over prior": full} {
								if got := proofOf(t, h, w[0], w[1]); got != w[2] {
									t.Errorf("step %d, %s: %s>%s is %q, want %q\nedges: %v", i, side, w[0], w[1], got, w[2], callEdges(t, h))
								}
							}
						}
					},
					func(i int) map[string]string { return tc.trees[i] })
				if len(diverged) > 0 {
					t.Errorf("incremental and full-over-prior diverged at steps %v", diverged)
				}
				for i := range tc.want {
					if !seen[i] {
						t.Errorf("step %d never checked", i)
					}
				}
			})
		}
	}
}

// TestFreshIndexOfABrokenTreeHasNothingToCarry: with no previous index there
// is no proof to keep, so the calls into a package that does not parse are what
// the resolver bound, and nothing is marked carried.
func TestFreshIndexOfABrokenTreeHasNothingToCarry(t *testing.T) {
	tree := map[string]string{}
	for k, v := range carryBase {
		tree[k] = v
	}
	tree["p/o.go"] = brokenO1
	h := oracleFull(t, tree, true)
	if got := proofOf(t, h, "G", "F"); got != guessed+" qualified by an imported package that defines it" {
		t.Fatalf("G>F = %q; want the resolver's own edge, unmarked", got)
	}
	for _, e := range callEdges(t, h) {
		if strings.Contains(e, "carried") {
			t.Fatalf("a fresh index marks %q as carried", e)
		}
	}
}

// TestCarriedProofIsDroppedWhenItsEvidenceMoved: a rebuild over an index
// whose evidence file was edited on the very line of the call does not carry
// the proof of a call that is no longer written there.
func TestCarriedProofIsDroppedWhenItsEvidenceMoved(t *testing.T) {
	prior := oracleFull(t, carryBase, true)
	next := map[string]string{}
	for k, v := range carryBase {
		next[k] = v
	}
	next["p/o.go"] = brokenO1
	next["q/q.go"] = "package q\n\nimport \"example.com/inc/p\"\n\nfunc G() int { return p.F() + 1 }\n"
	h := fullOver(t, prior, next, true)
	if got := proofOf(t, h, "G", "F"); strings.Contains(got, "carried") || got == proved {
		t.Fatalf("G>F = %q; the call was rewritten while the package was broken and must not keep the old proof", got)
	}
}
