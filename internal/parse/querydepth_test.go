package parse

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	ts "github.com/odvcencio/gotreesitter"
)

// 10,000 nested calls took an Erlang worker 28 s inside the definition query
// (quadratic in depth, and with no clock). Past maxQueryDepth the query is not
// run: the file is recorded as partial, says why, and costs a fraction of a
// second.
func TestAnAbsurdlyNestedFileIsRecordedAsPartialQuickly(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive: the race detector slows parsing past the allowance on small CI runners; CI runs this test without -race")
	}
	depth := 4 * maxQueryDepth
	src := "-module(deep).\nf() -> " + strings.Repeat("f(", depth) + strings.Repeat(")", depth) + ".\n"
	p := NewRegistry().ForLanguage("erlang")
	began := time.Now()
	res, err := p.Parse(context.Background(), "deep.erl", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
	if res.Status != StatusPartial || res.Reason != model.ParseReasonBudgetExceeded {
		t.Fatalf("status %s reason %s, want partial and budget_exceeded", res.Status, res.Reason)
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), "nests more than") {
		t.Errorf("the note does not say why: %v", res.Err)
	}
}

func TestOrdinaryNestingIsStillQueried(t *testing.T) {
	src := "-module(shallow).\nf() -> " + strings.Repeat("g(", 100) + strings.Repeat(")", 100) + ".\n"
	p := NewRegistry().ForLanguage("erlang")
	res, err := p.Parse(context.Background(), "shallow.erl", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) == 0 || res.Status == StatusPartial && res.Reason == model.ParseReasonBudgetExceeded {
		t.Errorf("a file nested 100 deep lost its definitions: %s %v symbols=%d", res.Status, res.Err, len(res.Symbols))
	}
}

func TestDeepDeclarationHeaderIsQueried(t *testing.T) {
	depth := 3000
	src := "-module(mid).\nf() -> " + strings.Repeat("g(", depth) + strings.Repeat(")", depth) + ".\n"
	p := NewRegistry().ForLanguage("erlang")
	res, err := p.Parse(context.Background(), "mid.erl", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reason == model.ParseReasonBudgetExceeded && res.Err != nil && strings.Contains(res.Err.Error(), "nests more than") {
		t.Fatalf("tree nested %d levels should not be dropped by maxQueryDepth (%d): %v", depth, maxQueryDepth, res.Err)
	}
}

// treeDepth is the number of levels in the tree under n, leaves included.
func treeDepth(n *ts.Node) int {
	most := 0
	for i := 0; i < n.ChildCount(); i++ {
		if c := n.Child(i); c != nil {
			most = max(most, treeDepth(c))
		}
	}
	return most + 1
}

// deeper counts a level made only of leaves: a tree exactly one level past the
// limit is deeper than it, whether its deepest nodes have children or not.
func TestDeeperCountsTheLeafLevel(t *testing.T) {
	p := NewRegistry().ForLanguage("go").(*genericParser)
	_, tree, _, err := p.parseTree(context.Background(), []byte("package p\n\nfunc F() { _ = g(h(1)) }\n"))
	if err != nil || tree == nil {
		t.Fatalf("parse: %v", err)
	}
	root := tree.RootNode()
	d := treeDepth(root)
	if d < 3 {
		t.Fatalf("depth %d is too shallow for the test", d)
	}
	if deeper(root, d) {
		t.Errorf("deeper(root, %d) = true for a tree %d levels deep", d, d)
	}
	if !deeper(root, d-1) {
		t.Errorf("deeper(root, %d) = false for a tree %d levels deep", d-1, d)
	}
}
