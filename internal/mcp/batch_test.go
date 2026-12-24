package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/pkg/model"
)

func batchItems(pairs ...[2]any) []any {
	var out []any
	for _, p := range pairs {
		out = append(out, map[string]any{"action": p[0], "args": p[1]})
	}
	return out
}

func TestBatchSharesHeader(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{
		"action": "batch",
		"items": batchItems(
			[2]any{"callers", map[string]any{"name": "leaf"}},
			[2]any{"callees", map[string]any{"name": "entry"}},
		),
	}))
	if n := strings.Count(text, "index_revision:"); n != 1 {
		t.Fatalf("batch carries %d headers, want 1:\n%s", n, text)
	}
	if !strings.Contains(text, "[1] callers") || !strings.Contains(text, "[2] callees") {
		t.Fatalf("items are not told apart:\n%s", text)
	}
}

func TestBatchPerItemReliability(t *testing.T) {
	parallelTest(t)
	subs := []batchResult{
		{action: "callers", resp: &Response{IndexRevision: 3, IndexStatus: "complete", Summary: "2 callers."}},
		{action: "callees", resp: &Response{IndexRevision: 3, IndexStatus: "complete",
			Summary:     "UNRELIABLE — most calls are unbound. 0 callees.",
			Reliability: &Reliability{Level: ReliabilityLow, Lead: "most calls are unbound"}}},
	}
	out := mergeBatch(subs)
	if out.Reliability == nil || out.Reliability.Level != ReliabilityLow {
		t.Fatalf("batch reliability = %+v, want the worst item's", out.Reliability)
	}
	var one, two string
	for _, n := range out.Notes {
		switch {
		case strings.HasPrefix(n, "[1] callers"):
			one = n
		case strings.HasPrefix(n, "[2] callees"):
			two = n
		}
	}
	if strings.Contains(one, "UNRELIABLE") || !strings.Contains(two, "UNRELIABLE") {
		t.Fatalf("reliability leaked across items:\n1: %q\n2: %q", one, two)
	}
}

func TestBatchRefusesWriteActions(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	cases := map[string][]any{
		"write":  batchItems([2]any{"callers", map[string]any{"name": "leaf"}}, [2]any{"replace_body", map[string]any{"name": "leaf"}}),
		"rename": batchItems([2]any{"rename", map[string]any{"name": "leaf", "new_name": "x"}}),
		"nested": batchItems([2]any{"batch", nil}),
		"nine": batchItems(
			[2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil},
			[2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil}, [2]any{"overview", nil},
			[2]any{"overview", nil}),
	}
	for name, items := range cases {
		res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch", "items": items})
		if !res.IsError {
			t.Errorf("%s: batch was not refused:\n%s", name, resultText(res))
		}
	}
}

func TestBatchRefusesIndex(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch",
		"items": batchItems([2]any{"overview", map[string]any{}}, [2]any{"index", map[string]any{"async": true}})})
	if !res.IsError || !strings.Contains(resultText(res), "permission_denied") {
		t.Fatalf("a batch with an index item was not refused:\n%s", resultText(res))
	}
}

// What an item answers beyond its rows and notes survives the merge: the
// lower-bound marking, the cursor that continues it, and the rest.
func TestBatchKeepsItemExtras(t *testing.T) {
	parallelTest(t)
	subs := []batchResult{
		{action: "impact", resp: &Response{IndexRevision: 3, Summary: "impact.", Epistemic: epistemicLowerBound,
			Causes: []string{"2 call(s) of Run are unbound"}, Codeowners: []string{"@core"}, NextCursor: "c1",
			Flow: &FlowVerdict{Verdict: "UNKNOWN"}, LexicalCandidates: []LexicalCandidate{{Path: "a.go", Line: 3, Label: "lexical"}}}},
		{action: "callers", resp: &Response{IndexRevision: 3, Summary: "2 callers.", Epistemic: epistemicExact}},
	}
	out := mergeBatch(subs)
	if out.Epistemic != epistemicLowerBound || len(out.Causes) != 1 || !strings.HasPrefix(out.Causes[0], "[1] impact") {
		t.Fatalf("the lower bound was dropped: epistemic=%q causes=%q", out.Epistemic, out.Causes)
	}
	if len(out.BatchItems) != 2 {
		t.Fatalf("batch_items = %+v, want one per answered item", out.BatchItems)
	}
	one := out.BatchItems[0]
	if one.NextCursor != "c1" || one.Flow == nil || len(one.LexicalCandidates) != 1 || len(one.Codeowners) != 1 {
		t.Fatalf("item extras were dropped: %+v", one)
	}
	if !strings.Contains(strings.Join(out.Notes, "\n"), "c1") {
		t.Fatalf("a text-only client cannot continue the paged item: %q", out.Notes)
	}
}

// Rows are said to come from one index state only when they do.
func TestBatchSummaryFollowsTheRevisions(t *testing.T) {
	parallelTest(t)
	out := mergeBatch([]batchResult{
		{action: "callers", resp: &Response{IndexRevision: 3, indexVersion: "3/1", Summary: "a."}},
		{action: "callees", resp: &Response{IndexRevision: 3, indexVersion: "3/2", Summary: "b."}},
	})
	if strings.Contains(out.Summary, "one index") {
		t.Fatalf("summary claims one index state across two: %q", out.Summary)
	}
}

// A batch item takes the same argument spellings a direct call does, and a
// cursor an item returned continues that item.
func TestBatchItemArgsAndCursor(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch",
		"items": batchItems([2]any{"callers", map[string]any{"symbol": "leaf"}})})
	if text := resultText(res); res.IsError || !strings.Contains(text, "middle") {
		t.Fatalf("an item naming its target as symbol lost it:\n%s", text)
	}

	paged := serverFor(t, func(b *indexBuilder) {
		b.file("lib.go", "go", 20, fn("Render", 3, 3), fn("A", 5, 7), fn("B", 9, 11), fn("C", 13, 15))
		for _, c := range []struct {
			name string
			at   int
		}{{"A", 5}, {"B", 9}, {"C", 13}} {
			b.call(symKey("lib.go", c.name, c.at), symKey("lib.go", "Render", 3), "Render", "", "lib.go", c.at+1, model.ConfidenceHigh)
		}
		b.wellBound("go", ".go")
	}, withProfile(config.MCPCompact))
	page := func(cursor string) Response {
		args := map[string]any{"name": "Render", "limit": 1}
		if cursor != "" {
			args["cursor"] = cursor
		}
		res := callTool(t, paged.sess, "graphlume", map[string]any{"action": "batch",
			"items": batchItems([2]any{"callers", args})})
		if res.IsError {
			t.Fatalf("batch page failed:\n%s", resultText(res))
		}
		return wireResponse(t, res)
	}
	first := page("")
	if len(first.BatchItems) == 0 || first.BatchItems[0].NextCursor == "" {
		t.Fatalf("a paged item carries no cursor: %+v", first.BatchItems)
	}
	second := page(first.BatchItems[0].NextCursor)
	if strings.Contains(strings.Join(second.Notes, "\n"), "invalid_cursor") || strings.Contains(strings.Join(second.Notes, "\n"), "failed") {
		t.Fatalf("the item's own cursor was refused inside a batch: %q", second.Notes)
	}
}

// TestBatchReferences: an item takes a field of a row an earlier item
// answered with, by name or number, and one whose reference stands for
// nothing is skipped without failing the rest.
func TestBatchReferences(t *testing.T) {
	parallelTest(t)
	_, fs := listedToolNames(t, withProfile(config.MCPCompact))
	ask := func(items ...any) string {
		t.Helper()
		return resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "batch", "items": items}))
	}
	// How far the lexical scan gets in its time is the machine's business.
	timeless := func(text string) string {
		var out []string
		for _, l := range strings.Split(text, "\n") {
			if !strings.Contains(l, "exical scan") && !strings.Contains(l, " tokens (estimate)") {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}
	item := func(action, as string, args map[string]any) map[string]any {
		return map[string]any{"action": action, "as": as, "args": args}
	}
	direct := ask(item("symbol", "", map[string]any{"name": "leaf"}), item("callers", "", map[string]any{"name": "leaf"}))
	for _, ref := range []string{"$found.name", "$found[0].name", "$1.name"} {
		got := ask(item("symbol", "found", map[string]any{"name": "leaf"}), item("callers", "", map[string]any{"name": ref}))
		if withoutStanding(timeless(got)) != withoutStanding(timeless(direct)) {
			t.Errorf("%s does not answer as the name itself does:\n%s\nwant:\n%s", ref, got, direct)
		}
	}
	for name, c := range map[string]struct {
		arg, want string
	}{
		"past the rows": {"$found[99].name", "refers to row 99 of item 1"},
		"a later item":  {"$3.name", "not before it"},
		"itself":        {"$2.name", "not before it"},
		"no such field": {"$found.why", "a reference takes name, path, line, fqn or kind"},
	} {
		got := ask(item("symbol", "found", map[string]any{"name": "leaf"}), item("callers", "", map[string]any{"name": c.arg}),
			item("callees", "", map[string]any{"name": "leaf"}))
		if !strings.Contains(got, "[2] callers: not run; ") || !strings.Contains(got, c.want) || !strings.Contains(got, "2 answered") {
			t.Errorf("%s: want %q and the other two answered:\n%s", name, c.want, got)
		}
	}
	// A value of the wrong type costs its own item, not the others.
	got := ask(item("symbol", "found", map[string]any{"name": "leaf"}), item("callers", "", map[string]any{"name": "$found.line"}))
	if !strings.Contains(got, "[2] callers: not run; ") || !strings.Contains(got, "1 answered") {
		t.Errorf("a line given for a name:\n%s", got)
	}
	// A dollar word this batch did not name is text to look for.
	if got := ask(item("search", "", map[string]any{"query": "$this.handler"})); strings.Contains(got, "not run") {
		t.Errorf("a search for code was taken for a reference:\n%s", got)
	}
	if got := ask(item("symbol", "a", map[string]any{"name": "leaf"}), item("symbol", "a", map[string]any{"name": "leaf"})); !strings.Contains(got, "invalid_argument") {
		t.Errorf("two items with one name are not refused:\n%s", got)
	}
}
