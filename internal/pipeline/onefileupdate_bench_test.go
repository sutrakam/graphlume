package pipeline

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

// benchGoFiles is the size of the synthetic module: r02's 2,276 files by
// default, GRAPHLUME_BENCH_GO_FILES to change it.
func benchGoFiles() int {
	if n, err := strconv.Atoi(os.Getenv("GRAPHLUME_BENCH_GO_FILES")); err == nil && n > 0 {
		return n
	}
	return 2276
}

// syntheticGoModule is a module of about n files in packages of 30. Package i
// imports package (i-1)/2, so the packages form a tree: a leaf has no
// importers and a short chain of dependencies, as most packages of a real
// module do. Every file defines a type with a method and a function, and
// calls into its package and into the package it imports.
func syntheticGoModule(n int) map[string]string {
	const perPkg = 30
	pkgs := (n + perPkg - 1) / perPkg
	files := map[string]string{"go.mod": "module example.com/syn\n\ngo 1.22\n"}
	for p := 0; p < pkgs; p++ {
		for f := 0; f < perPkg && p*perPkg+f < n; f++ {
			var b strings.Builder
			fmt.Fprintf(&b, "package p%d\n\n", p)
			if p > 0 {
				fmt.Fprintf(&b, "import \"example.com/syn/p%d\"\n\n", (p-1)/2)
			}
			fmt.Fprintf(&b, "type T%d struct{ n int }\n\n", f)
			fmt.Fprintf(&b, "func (t *T%d) M%d() int { return t.n + F%d() }\n\n", f, f, f)
			fmt.Fprintf(&b, "func F%d() int {\n", f)
			if p > 0 {
				fmt.Fprintf(&b, "\t_ = p%d.F%d()\n", (p-1)/2, f)
			}
			if f > 0 {
				fmt.Fprintf(&b, "\t_ = F%d()\n", f-1)
			}
			fmt.Fprintf(&b, "\treturn %d\n}\n", f)
			files[fmt.Sprintf("p%d/f%d.go", p, f)] = b.String()
		}
	}
	return files
}

// BenchmarkOneFileUpdateGo is the one-file update a long-lived process makes
// after a Go edit, on a module the size of r02: the edited file is written,
// its callers re-resolved and the packages it can change type-checked again,
// with the type checker's session kept between updates as `watch` keeps it.
// It reports the p50 and p95 of the updates in milliseconds.
//
//	go test ./internal/pipeline -run '^$' -bench BenchmarkOneFileUpdateGo -benchtime 20x
func BenchmarkOneFileUpdateGo(b *testing.B) {
	ctx := context.Background()
	files := syntheticGoModule(benchGoFiles())
	h := newHarness(b, files)
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		b.Fatal(err)
	}
	session := gotypes.NewSession()
	if out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root, Session: session}); out.Err != nil || !out.Ran {
		b.Skipf("the type check did not run here: %+v", out)
	}
	// A leaf package's file: the tree's last package has no importers.
	pkgs := (len(files) - 1 + 29) / 30
	target := fmt.Sprintf("p%d/f0.go", pkgs-1)
	original := files[target]

	var took []time.Duration
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		h.write(target, strings.Replace(original, "\treturn 0\n", fmt.Sprintf("\treturn %d\n", i+1), 1))
		b.StartTimer()
		began := time.Now()
		changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{
			Resolve: true, Root: h.root, GoTypesScope: config.GoTypesScopeAffected, GoTypes: session,
		}); err != nil {
			b.Fatal(err)
		}
		took = append(took, time.Since(began))
	}
	b.StopTimer()
	slices.Sort(took)
	pct := func(p float64) float64 {
		return float64(took[int(p*float64(len(took)-1))].Microseconds()) / 1000
	}
	b.ReportMetric(pct(0.50), "p50-ms")
	b.ReportMetric(pct(0.95), "p95-ms")
}
