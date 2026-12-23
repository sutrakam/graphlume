package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability/redirect"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/capability/tracelookup"
)

var svcOnly = []string{"svc/**"}

// scopeItems is n rows, every third in svc/, the others in lib/.
func scopeItems(n int) []Item {
	items := make([]Item, n)
	for i := range items {
		dir := "lib"
		if i%3 == 0 {
			dir = "svc"
		}
		items[i] = Item{Name: fmt.Sprintf("f%d", i), Path: fmt.Sprintf("%s/f%d.go", dir, i)}
	}
	return items
}

// A tool that holds its whole result filters before it pages: the total is
// what the token may read and every page is full.
func TestPathScopePaginateCountsOnlyReadable(t *testing.T) {
	parallelTest(t)
	l := DefaultLimits()
	var seen []string
	offset := 0
	for range 10 {
		page := &Page{Offset: offset, Limit: 4, noun: "row(s)", max: 100, scope: svcOnly}
		r := &Response{Summary: "Found 30 rows."}
		paginate(r, page, scopeItems(30))
		r.narrowToPaths(svcOnly)
		r.Bound(l)
		if page.Total != 10 {
			t.Fatalf("offset %d: total %d, want 10 (the rows in svc/)", offset, page.Total)
		}
		if strings.Contains(r.Summary, "30") {
			t.Errorf("the summary counts rows outside the paths: %q", r.Summary)
		}
		if len(r.Items) == 0 {
			t.Fatalf("offset %d: an empty page", offset)
		}
		for _, it := range r.Items {
			seen = append(seen, it.Path)
		}
		if page.NextOffset == 0 {
			break
		}
		offset = page.NextOffset
	}
	if len(seen) != 10 {
		t.Errorf("paged through %d rows, want 10: %v", len(seen), seen)
	}
	for _, p := range seen {
		if !strings.HasPrefix(p, "svc/") {
			t.Errorf("row outside the paths: %s", p)
		}
	}
}

// A tool that pages in the store counted over the whole repository: that
// total is not one the token may be told, even when this page lost nothing,
// and paging still reaches every readable row.
func TestPathScopeStorePagedTotalWithheld(t *testing.T) {
	parallelTest(t)
	l := DefaultLimits()
	all := scopeItems(30)
	var seen []string
	offset := 0
	for range 20 {
		page := &Page{Offset: offset, Limit: 4, Total: len(all), noun: "row(s)", max: 100}
		r := &Response{Summary: "Found 30 rows.", Page: page}
		r.Items = append([]Item(nil), all[offset:min(offset+4, len(all))]...)
		r.narrowToPaths(svcOnly)
		r.Bound(l)
		b, _ := json.Marshal(r)
		if page.Total != 0 || !page.TotalWithheld {
			t.Fatalf("offset %d: total %d withheld %v, want 0 and withheld", offset, page.Total, page.TotalWithheld)
		}
		for _, s := range []string{"30", "of 30"} {
			if strings.Contains(r.Summary, s) || strings.Contains(r.TruncatedReason, s) {
				t.Errorf("offset %d: the answer quotes the whole count:\n%s", offset, b)
			}
		}
		for _, it := range r.Items {
			seen = append(seen, it.Path)
		}
		if page.NextOffset == 0 {
			break
		}
		if page.NextOffset <= offset {
			t.Fatalf("paging does not move on: %d after %d", page.NextOffset, offset)
		}
		offset = page.NextOffset
	}
	if len(seen) != 10 {
		t.Errorf("paged through %d rows, want 10: %v", len(seen), seen)
	}
}

// A rename plan and a test plan are never trimmed by the bounds, so the
// scope has to narrow them itself.
func TestPathScopeNarrowsPlans(t *testing.T) {
	parallelTest(t)
	r := &Response{
		Summary: "Rename touches 4 sites.",
		RenamePlan: &RenamePlan{
			Apply:      []RenameEdit{{Path: "svc/a.go", Line: 1}, {Path: "lib/b.go", Line: 2}},
			Review:     []RenameEdit{{Path: "lib/c.go", Line: 3}},
			Skipped:    []RenameEdit{{Path: "lib/d.go", Line: 4}},
			Definition: &RenameEdit{Path: "lib/def.go", Line: 5},
			PlanToken:  "tok",
		},
		TestPlan: &tests.TestPlan{
			Commands: []tests.RunCommand{
				{Command: "go test ./svc", Files: []string{"svc/a_test.go"}},
				{Command: "go test ./lib", Files: []string{"lib/b_test.go"}},
				{Command: "go test ./...", Files: []string{"svc/c_test.go", "lib/c_test.go"}},
			},
			Unplanned: []tests.Unplanned{{Test: "T1", File: "lib/x_test.go"}, {Test: "T2", File: "svc/y_test.go"}},
		},
	}
	r.narrowToPaths(svcOnly)
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "lib/") {
		t.Errorf("a plan names a file outside the paths:\n%s", b)
	}
	if rp := r.RenamePlan; len(rp.Apply) != 1 || rp.PlanToken != "" || rp.Definition != nil {
		t.Errorf("rename plan: %+v (the token would edit files outside the paths)", rp)
	}
	if tp := r.TestPlan; len(tp.Commands) != 1 || len(tp.Unplanned) != 1 {
		t.Errorf("test plan: %+v", tp)
	}
	if strings.Contains(r.Summary, "4") {
		t.Errorf("summary still counts the whole plan: %q", r.Summary)
	}
}

// Every block of an answer that names files is narrowed, and the tool's own
// summary and notes are withheld when they name a file outside the paths,
// even when no row was dropped.
func TestPathScopeNarrowsEveryFileBlock(t *testing.T) {
	parallelTest(t)
	r := &Response{
		Summary: "No route found from A (lib/a.go:3) to B (lib/b.go:9) within 6 hop(s).",
		Notes:   []string{"This is not proof that none exists.", "unbound call to x at lib/c.go:4"},
		Causes:  []string{"lib/a.go is generated", "svc/x.go is generated"},
		Stable: &StableContext{
			DoNotRead: []string{"lib/vendor.go (vendored)"}, DoNotReadTotal: 1, Text: "lib/vendor.go",
		},
		Boundary: &BoundaryReport{Sites: []DispatchSite{
			{Path: "lib/c.go", Call: "x", Candidates: []string{"x (lib/d.go:1)"}, CandidateCount: 1},
			{Path: "svc/c.go", Call: "y", Candidates: []string{"y (lib/d.go:2)", "y (svc/d.go:2)"}, CandidateCount: 4},
		}, NotFollowed: 5},
		Flow:      &FlowVerdict{Verdict: "not_found", Gaps: []string{"unbound call to x at lib/c.go:4 in A"}},
		Redirects: []redirect.Redirect{{From: "svc/gen.go", To: "lib/src.proto"}, {From: "svc/gen.go", To: "svc/src.proto"}},
		StackTrace: &tracelookup.Report{Sections: []tracelookup.Section{{Frames: []tracelookup.Frame{
			{Status: tracelookup.StatusOwned, Path: "lib/a.go", Symbol: "A", Why: "lib/a.go matched"},
			{Status: tracelookup.StatusAmbiguous, Candidates: []string{"lib/a.go", "svc/a.go"}, CandidateCount: 2},
			{Status: tracelookup.StatusOwned, Path: "svc/b.go", Tests: []tracelookup.Test{{Path: "lib/b_test.go"}, {Path: "svc/b_test.go"}}},
		}}}, Owned: 2, Ambiguous: 1, Notes: []string{"lib/a.go is near the top"}},
		Handoff: &HandoffCapsule{
			ChangedFiles:     []string{"lib/a.go", "svc/a.go"},
			ChangedSymbols:   []HandoffSymbol{{Name: "A", File: "lib/a.go"}, {Name: "S", File: "svc/a.go"}},
			ExactCallers:     []HandoffCaller{{Name: "C", File: "lib/c.go", Of: "S"}},
			RecommendedTests: []string{"lib/a_test.go"},
			Caveats:          []string{"lib/a.go is not indexed"},
			Stable:           &StableContext{DoNotRead: []string{"lib/big.json (oversized)"}, DoNotReadTotal: 1},
		},
		SiblingWorktrees: &SiblingWorktreeAdvisory{Overlaps: []acquiregit.SiblingOverlap{{File: "lib/a.go"}, {File: "svc/a.go"}}},
		Escalation:       &EscalationAdvisory{Triggers: []EscalationTrigger{{Kind: "hotspot", Files: []string{"lib/a.go", "svc/a.go"}, Reason: "touches lib/a.go"}}},
	}
	r.narrowToPaths(svcOnly)
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "lib/") {
		t.Errorf("the answer names a file outside svc/**:\n%s", b)
	}
	if !strings.Contains(string(b), "not proof that none exists") {
		t.Errorf("a note naming no file was withheld:\n%s", b)
	}
	if r.Boundary == nil || len(r.Boundary.Sites) != 1 || r.Boundary.Sites[0].CandidateCount != 1 {
		t.Errorf("boundary: %+v", r.Boundary)
	}
	st := r.StackTrace
	if st.Owned != 1 || st.Ambiguous != 0 || st.Unmatched != 2 {
		t.Errorf("stack trace counts: owned %d ambiguous %d unmatched %d, want 1 0 2", st.Owned, st.Ambiguous, st.Unmatched)
	}
	if len(r.Redirects) != 1 || len(r.Handoff.ChangedSymbols) != 1 || r.Handoff.Stable != nil || r.Stable != nil {
		t.Errorf("redirects %v, handoff %+v, stable %+v", r.Redirects, r.Handoff, r.Stable)
	}
}

// pathLikeTokens are what the text check reads as files; prose and
// qualified names are not.
func TestPathScopeTextCheck(t *testing.T) {
	parallelTest(t)
	for s, want := range map[string]bool{
		"Found 3 result(s).":                    true,
		"see svc/a.go:12 and svc/b.go.":         true,
		"see lib/a.go:12.":                      false,
		"main.go is generated":                  false,
		"calls graph.Query on the 2.5 release.": true,
	} {
		if got := textInScope(svcOnly, s); got != want {
			t.Errorf("textInScope(%q) = %v, want %v", s, got, want)
		}
	}
}

// The tools that answer about the whole repository in their own frame
// (structure, rollup, the reports) never pass through narrowToPaths. A
// paths-scoped server does not offer them, and a token that names one is
// refused at start, not served the whole repository.
func TestPathScopeWithholdsWholeRepositoryTools(t *testing.T) {
	parallelTest(t)
	srv, _ := editFixture(t, &countingRefresher{})
	full, err := srv.ScopedAs(config.MCPFull, nil, Permissions{Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	if !full.hasTool("structure") {
		t.Fatal("fixture: structure is not registered on the full server")
	}
	scoped, err := srv.ScopedAs(config.MCPFull, nil, Permissions{Role: "viewer", Paths: svcOnly})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append([]string{"structure"}, reportTools()...) {
		if scoped.hasTool(name) {
			t.Errorf("a paths-scoped server offers %s, which answers about the whole repository", name)
		}
	}
	if _, err := srv.ScopedAs(config.MCPFull, []string{"structure"}, Permissions{Role: "viewer", Paths: svcOnly}); err == nil ||
		!strings.Contains(err.Error(), "paths") {
		t.Errorf("a paths-scoped token naming structure was not refused: %v", err)
	}
}
