package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

const boundDoubt = "most likely to be a call to something else"

// A call bound on the member name alone that the compiler then proved is not
// described as the row most likely to be wrong (E2E D12).
func TestBoundNoteDoesNotDoubtCallsTheCompilerProved(t *testing.T) {
	parallelTest(t)
	set := boundSiteSet{
		name: "Detect", counts: map[string]int{"d": 2, anExpression: 1},
		total: 3, onValue: 3,
	}
	set.proven, set.onValueProven = 3, 3
	if n := set.note("Detect"); n != "" {
		t.Errorf("all proven, nothing to doubt, and the note says: %s", n)
	}
	set.proven, set.onValueProven = 1, 1
	if n := set.note("Detect"); !strings.Contains(n, "2 of them were made on a value") || !strings.Contains(n, "1 more made that way were proven") {
		t.Errorf("one proven: %s", n)
	}
	set.proven, set.onValueProven = 0, 0
	if n := set.note("Detect"); !strings.Contains(n, "3 of them") || !strings.Contains(n, boundDoubt) {
		t.Errorf("none proven: %s", n)
	}
	// The doubtful calls are all proven and a qualified one is not: no doubt
	// about the first, and the spelling of the rest is still explained.
	set = boundSiteSet{
		name: "Detect", counts: map[string]int{"d": 2, "pkg": 1},
		total: 3, onValue: 2, proven: 2, onValueProven: 2,
	}
	if n := set.note("Detect"); strings.Contains(n, boundDoubt) || !strings.Contains(n, "pkg.Detect ×1") {
		t.Errorf("only the qualified call is unproven: %s", n)
	}
}

// calledOnValues is a method with n calls on values of two names, all but the
// last unproven of them proven by the compiler.
func calledOnValues(n, unproven int) func(*indexBuilder) {
	return func(b *indexBuilder) {
		b.file("s/s.go", "go", 40, method("BeginRun", 10, 20, 0).ownedBy("Registry"))
		b.file("s/use.go", "go", n+20, fn("use", 1, n+10))
		for i := 0; i < n; i++ {
			conf, recv := model.ConfidenceExact, "reg"
			if i%2 == 1 {
				recv = "r"
			}
			if i >= n-unproven {
				conf = model.ConfidenceHigh
			}
			b.callOn(symKey("s/use.go", "use", 1), symKey("s/s.go", "BeginRun", 10), "BeginRun",
				model.ReceiverValue, recv, "s/use.go", i+2, conf)
		}
		b.wellBound("go", ".go")
	}
}

func doubtLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, boundDoubt) {
			return l
		}
	}
	return ""
}

// The number of doubtful calls is a fact about the symbol. It was counted over
// the rows of the page, so 313 proven calls of 314 were "284", "264" and "109"
// probably wrong ones at page sizes 5, 25 and 200.
func TestTheDoubtfulCallCountIsTheSameOnEveryPage(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, calledOnValues(60, 2))
	for _, tool := range []string{"callers", "references"} {
		for _, page := range []map[string]any{
			{"limit": 5}, {"limit": 25}, {"limit": 200}, {"limit": 5, "offset": 40},
		} {
			args := map[string]any{"name": "BeginRun"}
			for k, v := range page {
				args[k] = v
			}
			got := doubtLine(mustAnswer(t, fs, tool, args))
			if !strings.Contains(got, " 2 of them were made on a value") || !strings.Contains(got, "58 more made that way were proven") {
				t.Errorf("%s %v: %q", tool, page, got)
			}
		}
	}
}

func TestAFullyProvenCallerListCarriesNoDoubt(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, calledOnValues(60, 0))
	for _, limit := range []int{5, 25, 200} {
		text := mustAnswer(t, fs, "callers", map[string]any{"name": "BeginRun", "limit": limit})
		if strings.Contains(text, boundDoubt) || strings.Contains(text, "How the calls bound to this definition were made") {
			t.Errorf("limit %d: every call is proven and the answer explains a doubt:\n%s", limit, text)
		}
	}
}

// Past the read bound the count is of what was read, and the note says so.
func TestABoundedDoubtCountSaysItIsBounded(t *testing.T) {
	parallelTest(t)
	set := boundSiteSet{name: "Get", counts: map[string]int{"c": maxBoundSites}, total: maxBoundSites, onValue: maxBoundSites, capped: true}
	if n := set.note("Get"); !strings.Contains(n, fmt.Sprintf("Only the first %d bound references were read", maxBoundSites)) {
		t.Errorf("the bound is not stated: %s", n)
	}
	set.proven, set.onValueProven = maxBoundSites, maxBoundSites
	if n := set.note("Get"); n != "" {
		t.Errorf("every call read is proven, so there is no doubt to state: %s", n)
	}
}
