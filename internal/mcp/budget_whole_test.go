package mcp

import (
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
)

// These tests hold the answers of the tools that take a token budget to it,
// as a caller sees them over the wire: the whole rendered text counts, a cut
// answer can be read on to its last row, and what was changed about the budget
// is said (E2E D11).

func renderedTokens(text string) int { return int(EstimateTokens(int64(len(text)))) }

var minimumRE = regexp.MustCompile(`less than this answer's minimum: .* take ~(\d+) tokens`)

// cutMarkerRE is how the first line of a cut answer opens: with the rows it
// shows, after the word and reason of a known gap when there is one.
var cutMarkerRE = regexp.MustCompile(`^(Rows|(INCOMPLETE|UNRELIABLE|UNKNOWN|UNVERIFIED) — .*rows) \d+-\d+ of \d+ are shown`)

// checkBudget fails when text is over tokens and does not say, truthfully,
// that its minimum is more.
func checkBudget(t *testing.T, label, text string, tokens int) {
	t.Helper()
	got := renderedTokens(text)
	if got <= tokens {
		return
	}
	m := minimumRE.FindStringSubmatch(text)
	if m == nil {
		t.Errorf("%s: answered ~%d tokens for a budget of %d and does not say why:\n%s", label, got, tokens, text)
		return
	}
	if said, _ := strconv.Atoi(m[1]); said < got-2 || said > got+10 {
		t.Errorf("%s: says its minimum is ~%d tokens and is ~%d", label, said, got)
	}
}

// readAll follows next_cursor from the first page to the last and returns
// every row's identity in order. Each page must be inside the budget, start
// where the last one ended and never claim more rows than there are.
func readAll(t *testing.T, sess *sdk.ClientSession, tool string, args map[string]any, tokens int) (rows []string, pages int) {
	t.Helper()
	args = maps.Clone(args)
	for {
		pages++
		if pages > 200 {
			t.Fatalf("%s %v: the cursor never reaches the end", tool, args)
		}
		res := callTool(t, sess, tool, args)
		text := resultText(res)
		if res.IsError {
			t.Fatalf("%s %v: %s", tool, args, text)
		}
		r := wireResponse(t, res)
		if tokens > 0 {
			checkBudget(t, fmt.Sprintf("%s page %d", tool, pages), text, tokens)
		}
		if r.Page == nil {
			t.Fatalf("%s: a cut answer has no page:\n%s", tool, text)
		}
		if r.Page.Returned != len(r.Items) || r.Page.Offset+r.Page.Returned > r.Page.Total {
			t.Fatalf("%s: page %+v does not describe the %d rows returned", tool, *r.Page, len(r.Items))
		}
		if r.Page.Offset != len(rows) {
			t.Fatalf("%s: page %d starts at row %d after %d rows were read", tool, pages, r.Page.Offset, len(rows))
		}
		for _, it := range r.Items {
			rows = append(rows, fmt.Sprintf("%s %s %s:%d", it.Kind, it.FQN, it.Path, it.Line))
		}
		if r.NextCursor == "" {
			if len(rows) != r.Page.Total {
				t.Fatalf("%s: read %d of %d rows and there is no cursor to go on:\n%s", tool, len(rows), r.Page.Total, text)
			}
			return rows, pages
		}
		if len(r.Items) == 0 {
			t.Fatalf("%s: a page with no rows carries a cursor to itself:\n%s", tool, text)
		}
		if !cutMarkerRE.MatchString(firstLine(text)) {
			t.Errorf("%s: a cut answer does not open by saying so: %s", tool, firstLine(text))
		}
		args["cursor"] = r.NextCursor
	}
}

func noDuplicates(t *testing.T, rows []string) {
	t.Helper()
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r] {
			t.Errorf("row returned twice: %s", r)
		}
		seen[r] = true
	}
}

func TestContextAnswerStaysInsideMaxTokens(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedWideService)
	for _, view := range []string{"", "signatures", "bodies"} {
		for _, tokens := range []int{1000, 1200, 2000, 4000, 8000} {
			args := map[string]any{"task": "change what the Service handles", "max_tokens": tokens, "fresh": true}
			if view != "" {
				args["view"] = view
			}
			rows, _ := readAll(t, sess, "context", args, tokens)
			if len(rows) == 0 {
				t.Errorf("view=%q max_tokens=%d answered no row", view, tokens)
			}
			noDuplicates(t, rows)
		}
	}
	res := callTool(t, sess, "context", map[string]any{"task": "change what the Service handles", "view": "bodies", "fresh": true})
	checkBudget(t, "default", resultText(res), contextDefaultTokens)
}

func TestContextSaysAMaxTokensItDidNotUse(t *testing.T) {
	parallelTest(t)
	sess := newGraphTestServer(t, seedWideService)
	for tokens, want := range map[int]string{
		0:   fmt.Sprintf("max_tokens 0 means the default, so the pack was sized for %d", contextDefaultTokens),
		1:   "sized for 1000",
		500: "sized for 1000",
	} {
		text := resultText(callTool(t, sess, "context", map[string]any{"task": "change what the Service handles", "max_tokens": tokens, "fresh": true}))
		if !strings.Contains(text, want) {
			t.Errorf("max_tokens %d is not said to have been raised (%q):\n%s", tokens, want, text)
		}
		checkBudget(t, fmt.Sprintf("max_tokens %d", tokens), text, max(1000, contextDefaultTokens))
	}
	if text := resultText(callTool(t, sess, "context", map[string]any{"task": "change what the Service handles"})); strings.Contains(text, "max_tokens 0") {
		t.Errorf("an omitted max_tokens is reported as 0:\n%s", text)
	}
}

// The signatures of dependency calls are rows of the pack: counted in its
// total, and read by the cursor once each.
func TestContextCountsDependencySignatureRows(t *testing.T) {
	parallelTest(t)
	root, _ := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	args := map[string]any{"task": "change how chargeCustomer charges", "min_confidence": "low", "max_tokens": 8000, "fresh": true}
	whole, _ := readAll(t, fs.sess, "context", args, 8000)
	noDuplicates(t, whole)
	if !strings.Contains(strings.Join(whole, "\n"), "dependency_method") {
		t.Fatalf("the fixture attached no signature: %q", whole)
	}
	args["limit"], args["max_files"] = 1, 20
	paged, pages := readAll(t, fs.sess, "context", args, 8000)
	if strings.Join(paged, "\n") != strings.Join(whole, "\n") || pages != len(whole) {
		t.Errorf("read in %d pages of one:\n%s\nwant\n%s", pages, strings.Join(paged, "\n"), strings.Join(whole, "\n"))
	}
}

func TestChangesBudgetBoundsTheWholeAnswer(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(60), withRepoRoot(root))
	for _, view := range []string{"", "review"} {
		base := map[string]any{"base": "HEAD", "head": "WORKTREE"}
		if view != "" {
			base["view"] = view
		}
		args := func(budget int) map[string]any {
			a := maps.Clone(base)
			a["budget"] = budget
			return a
		}
		all, _ := readAll(t, fs.sess, "changes", args(20000), 20000)
		noDuplicates(t, all)
		if len(all) < 60 {
			t.Fatalf("view=%q: the fixture gave %d rows", view, len(all))
		}
		sizes := map[int]int{}
		// In a conversation of its own, which holds none of the standing text.
		alone := newFullServer(t, seedReview(60), withRepoRoot(root))
		checkBudget(t, "budget 200", resultText(callTool(t, alone.sess, "changes", args(200))), 200)
		for _, budget := range []int{800, 2000} {
			got, pages := readAll(t, fs.sess, "changes", args(budget), budget)
			sizes[budget] = pages
			if strings.Join(got, "\n") != strings.Join(all, "\n") {
				t.Errorf("view=%q budget=%d read %d rows through its cursors, not the %d of the whole answer in order", view, budget, len(got), len(all))
			}
		}
		if sizes[800] <= sizes[2000] {
			t.Errorf("view=%q: the budget changed nothing: pages %v", view, sizes)
		}
		if res := callTool(t, fs.sess, "changes", args(1)); !res.IsError || !strings.Contains(resultText(res), "200 to 20000") {
			t.Errorf("view=%q: budget 1 was not refused with the range:\n%s", view, resultText(res))
		}
	}
}

// Without limit or budget the list is a page too: its rows past the cap were
// "cut" with nothing to pass for them.
func TestChangesReadsOnWithoutALimit(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(60), withRepoRoot(root))
	rows, pages := readAll(t, fs.sess, "changes", map[string]any{"base": "HEAD", "head": "WORKTREE"}, 0)
	noDuplicates(t, rows)
	if pages < 2 {
		t.Errorf("%d rows came in %d page; want the default cap to cut them", len(rows), pages)
	}
}

func TestFrontdoorChangesListTakesABudget(t *testing.T) {
	parallelTest(t)
	root := reviewRepo(t, "package svc\nfunc leaf() { println(1) }\n")
	fs := newFullServer(t, seedReview(60), withRepoRoot(root), withProfile(config.MCPCompact))
	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "changes", "name": "HEAD", "query": "WORKTREE", "budget": 600})
	text := resultText(res)
	if res.IsError || nextCursorOf(text) == "" {
		t.Fatalf("changes with a budget:\n%s", text)
	}
	checkBudget(t, "changes", text, 600)
}

// A budget that holds no row says which one does, and gives no cursor: the
// same call at the same place would answer the same for ever.
func TestABudgetTooSmallForARowNamesOneThatIsNot(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedLongFan, withProfile(config.MCPCompact))
	args := map[string]any{"action": "callers", "name": "target", "limit": 40, "budget": 1}
	text := resultText(callTool(t, fs.sess, "graphlume", args))
	if n := len(rowLines(text)); n != 0 {
		t.Fatalf("budget=1 left %d rows", n)
	}
	if cur := nextCursorOf(text); cur != "" {
		t.Errorf("an answer with no row carries a cursor to itself:\n%s", text)
	}
	m := regexp.MustCompile(`repeat the call with budget=(\d+) or more`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no budget that would do is named:\n%s", text)
	}
	args["budget"], _ = strconv.Atoi(m[1])
	text = resultText(callTool(t, fs.sess, "graphlume", args))
	if n := len(rowLines(text)); n == 0 {
		t.Errorf("budget=%v, the one it named, holds no row either:\n%s", args["budget"], text)
	}
	checkBudget(t, "callers", text, args["budget"].(int))

	// The cursor of a cut page may be read on with a larger budget.
	args["cursor"], args["budget"] = nextCursorOf(text), 4000
	if res := callTool(t, fs.sess, "graphlume", args); res.IsError || len(rowLines(resultText(res))) == 0 {
		t.Errorf("a larger budget refused the cursor:\n%s", resultText(res))
	}
}
