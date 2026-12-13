package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// refreshCostEnv names an indexed repository root to measure the edit check
// on, or "fixture" for a small project indexed here. Unset, the test skips: it
// measures, it does not judge (audit finding C5).
const refreshCostEnv = "GRAPHLUME_BENCH_REFRESH_ROOT"

// TestMeasureNoChangeRefreshCost times Refresh on a tree with nothing changed:
// "throttled" is a call inside the check interval (what most calls pay),
// "forced" is a call that runs the full comparison (what the call after the
// interval, or after an edit tool's Invalidate, pays).
func TestMeasureNoChangeRefreshCost(t *testing.T) {
	target := os.Getenv(refreshCostEnv)
	if target == "" {
		t.Skip("set " + refreshCostEnv + " to an indexed repository root, or to fixture")
	}
	root := target
	if target == "fixture" {
		root = isolate(t)
		writeFiles(t, root, map[string]string{
			"go.mod": "module example.com/edit\n\ngo 1.22\n",
			"a.go":   "package edit\n\nfunc Alpha() int { return 1 }\n",
		})
		for _, args := range [][]string{{"init"}, {"index"}} {
			if out, err := run(t, root, args...); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
		}
	} else {
		isolate(t) // the user's own config (freshness settings) stays out of it
	}
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatalf("configure: %v", err)
	}
	r := newEditRefresher(g, filepath.Join(root, IndexDir, IndexFile))
	t.Cleanup(r.Close)
	r.async = false // the synchronous check is the default being judged

	ctx := context.Background()
	if o := r.Refresh(ctx); o.Err != nil {
		t.Fatalf("first check: %v", o.Err)
	}
	r.Invalidate()
	if o := r.Refresh(ctx); len(o.Refreshed) > 0 || o.Pending > 0 {
		t.Fatalf("the tree is still changing (refreshed %v, pending %d); measure a settled checkout", o.Refreshed, o.Pending)
	}

	const n = 30
	measure := func(label string, before func()) {
		d := make([]time.Duration, 0, n)
		for i := 0; i < n; i++ {
			if before != nil {
				before()
			}
			start := time.Now()
			o := r.Refresh(ctx)
			d = append(d, time.Since(start))
			if o.Err != nil {
				t.Fatalf("%s: %v", label, o.Err)
			}
			if len(o.Refreshed) > 0 {
				t.Fatalf("%s: refreshed %v with nothing changed", label, o.Refreshed)
			}
		}
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		t.Logf("%-9s p50 %v  p95 %v  max %v  (n=%d, %s)", label, d[n/2], d[n*95/100], d[n-1], n, root)
	}
	measure("throttled", nil)
	measure("forced", r.Invalidate)
}
