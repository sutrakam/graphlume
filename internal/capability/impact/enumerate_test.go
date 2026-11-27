package impact

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// enumerateFixture is a target with one direct site of every confidence, and
// one symbol reached only through another (not a direct site).
func enumerateFixture(t *testing.T) (capability.Deps, int64, capability.Target) {
	t.Helper()
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "Charge", "billing/charge.go").Export(),
			captest.S(2, "Checkout", "web/checkout.go"),
			captest.S(3, "Refund", "billing/refund.go"),
			captest.S(4, "Retry", "jobs/retry.go"),
			captest.S(5, "Audit", "audit/audit.go"),
			captest.S(6, "Report", "audit/report.go"),
			captest.S(7, "Nightly", "jobs/nightly.go"),
		},
		[]captest.Edge{
			captest.E(2, 1).WithConf(model.ConfidenceExact),
			captest.E(3, 1).WithConf(model.ConfidenceHigh),
			captest.E(4, 1).WithConf(model.ConfidenceMedium),
			captest.E(5, 1).WithConf(model.ConfidenceLow),
			captest.E(6, 1).WithConf(model.ConfidenceLow).WithKind(model.EdgeReferences),
			captest.E(7, 2).WithConf(model.ConfidenceExact),
		},
		realisticRefs)
	tgt, err := capability.ResolveTarget(context.Background(), deps, runID, "Charge")
	if err != nil {
		t.Fatal(err)
	}
	return deps, runID, tgt
}

func siteNames(sites []Site) []string {
	out := make([]string, len(sites))
	for i, s := range sites {
		out[i] = s.Caller.Name
	}
	return out
}

func sameNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Exact sites are compiler_proven, high and medium review_required, low
// low_confidence; only direct sites are listed, and the counts cover them all.
func TestImpactEnumerateExactVsReviewBuckets(t *testing.T) {
	t.Parallel()
	deps, runID, tgt := enumerateFixture(t)
	e, err := Enumerate(context.Background(), deps, runID, tgt)
	if err != nil {
		t.Fatal(err)
	}
	p := e.Page(0, 0)
	if want := (BucketCounts{CompilerProven: 1, ReviewRequired: 2, LowConfidence: 2}); p.Counts != want {
		t.Errorf("counts = %+v, want %+v", p.Counts, want)
	}
	for _, c := range []struct {
		bucket string
		got    []Site
		want   []string
	}{
		{"compiler_proven", p.CompilerProven, []string{"Checkout"}},
		{"review_required", p.ReviewRequired, []string{"Refund", "Retry"}},
		{"low_confidence", p.LowConfidence, []string{"Audit", "Report"}},
	} {
		if got := siteNames(c.got); !sameNames(got, c.want) {
			t.Errorf("%s = %v, want %v", c.bucket, got, c.want)
		}
	}
	for _, s := range e.Sites {
		if s.Caller.Name == "Nightly" {
			t.Error("a symbol two hops away is listed as a site")
		}
		if s.File == "" || s.Line == 0 {
			t.Errorf("site %s has no file:line: %+v", s.Caller.Name, s)
		}
		if s.Bucket != BucketOf(s.Confidence) {
			t.Errorf("site %s is in %s at %s", s.Caller.Name, s.Bucket, s.Confidence)
		}
	}
	if p.Total != 5 || p.NextOffset != 0 {
		t.Errorf("total %d next %d, want 5 and 0", p.Total, p.NextOffset)
	}
	for _, c := range []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow, ""} {
		want := map[model.Confidence]Bucket{
			model.ConfidenceExact: BucketCompilerProven, model.ConfidenceHigh: BucketReviewRequired,
			model.ConfidenceMedium: BucketReviewRequired, model.ConfidenceLow: BucketLowConfidence, "": BucketLowConfidence,
		}[c]
		if got := BucketOf(c); got != want {
			t.Errorf("BucketOf(%q) = %s, want %s", c, got, want)
		}
	}
	again, err := Enumerate(context.Background(), deps, runID, tgt)
	if err != nil || !sameNames(siteNames(again.Sites), siteNames(e.Sites)) {
		t.Errorf("a second enumeration differs (err %v): %v vs %v", err, siteNames(again.Sites), siteNames(e.Sites))
	}
}

// The low bucket is never dropped: not by the impact floor, and not by
// paging, which carries it on the page where it falls with the whole count on
// every page.
func TestEnumerateKeepsLowBucket(t *testing.T) {
	t.Parallel()
	deps, runID, tgt := enumerateFixture(t)
	e, err := Enumerate(context.Background(), deps, runID, tgt)
	if err != nil {
		t.Fatal(err)
	}
	first := e.Page(0, 3)
	if len(first.LowConfidence) != 0 || first.NextOffset != 3 || first.Counts.LowConfidence != 2 {
		t.Errorf("first page: low %v, next %d, low count %d", siteNames(first.LowConfidence), first.NextOffset, first.Counts.LowConfidence)
	}
	second := e.Page(first.NextOffset, 3)
	if got := siteNames(second.LowConfidence); !sameNames(got, []string{"Audit", "Report"}) {
		t.Errorf("second page low = %v, want both low sites", got)
	}
	if second.NextOffset != 0 || second.Counts != first.Counts {
		t.Errorf("second page: next %d, counts %+v vs %+v", second.NextOffset, second.Counts, first.Counts)
	}
	if past := e.Page(10, 3); past.Total != 5 || len(past.CompilerProven)+len(past.ReviewRequired)+len(past.LowConfidence) != 0 {
		t.Errorf("a page past the end: %+v", past)
	}

	// The default impact walk floors low edges out; enumeration does not.
	rep, err := AnalyzeTarget(context.Background(), deps, runID, tgt, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if contains(names(rep.Direct), "Audit") {
		t.Fatal("fixture: the default walk was expected to floor the low site out")
	}
	if !contains(siteNames(e.Sites), "Audit") {
		t.Error("enumeration dropped a low site the walk floored")
	}
}
