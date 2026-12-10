package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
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
