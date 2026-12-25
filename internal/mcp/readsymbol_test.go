package mcp

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/tee"
)

// readFixture serves content as calc.go, in which Add spans lines 3 to end,
// through a compact server that keeps outputs.
func readFixture(t *testing.T, content string, end int) *Server {
	t.Helper()
	srv, _ := editFixtureSpan(t, &countingRefresher{}, []byte(content), "calc.go", fs.HashBytes([]byte(content)), end)
	deps := srv.deps
	deps.Config.MCPProfile = config.MCPCompact
	deps.KeepOutputs = true
	out, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func longFunc(lines int) string {
	var b strings.Builder
	b.WriteString("package calc\n\nfunc Add(a, b int) int {\n")
	for i := range lines {
		fmt.Fprintf(&b, "\ta += %d // step %d\n", i, i)
	}
	b.WriteString("\treturn a + b\n}\n")
	return b.String()
}

func TestReadSymbolReturnsEveryLine(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	src := longFunc(300)
	srv := readFixture(t, src, 305)
	res, r, err := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "read_symbol", Name: "Add"})
	if err != nil || res.IsError {
		t.Fatalf("read_symbol: %v\n%s", err, resultText(res))
	}
	if want := symbolLines(src, 3, 305); r.Items[0].Excerpt != want {
		t.Errorf("the body is not the symbol's text (%d bytes, want %d)", len(r.Items[0].Excerpt), len(want))
	}
	if !strings.Contains(r.Summary, "symbol_hash: "+symbolHash(src, 3, 305)) {
		t.Errorf("no symbol_hash in %q", r.Summary)
	}
	// The same call with its etag costs a line.
	_, again, _ := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "read_symbol", Name: "Add", IfNoneMatch: r.Etag})
	if !again.NotModified {
		t.Error("an unchanged symbol is sent again")
	}
	// definition whole=true is the same answer in the default profile.
	_, d, err := srv.getDefinition(ctx, nil, definitionArgs{symbolRefArgs: symbolRefArgs{Name: "Add"}, Whole: true})
	if err != nil || d.Items[0].Excerpt != r.Items[0].Excerpt {
		t.Errorf("definition whole=true differs from read_symbol: %v", err)
	}
}

func TestReadSymbolRefusesAFileTheIndexDidNotRead(t *testing.T) {
	parallelTest(t)
	srv := readFixture(t, editInitialContent, 5)
	if err := os.WriteFile(srv.deps.Config.RepoRoot+"/calc.go", []byte("package calc\n\n// new\n\n\nfunc Add() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _, err := srv.graphlumeFrontdoor(context.Background(), nil, frontdoorArgs{Action: "read_symbol", Name: "Add"})
	if err != nil || !res.IsError || !strings.Contains(resultText(res), "stale_index") {
		t.Errorf("lines were read from a file the index does not describe: %v\n%s", err, resultText(res))
	}
}

// A symbol over the answer's limit is cut, kept whole, and can be read to its
// end with the id the answer names; the id is the same each time.
func TestCutAnswerIsKeptAndReadOn(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	src := longFunc(2000)
	srv := readFixture(t, src, 2005)
	var told []SparedAnswer
	srv.deps.Spared = func(_ context.Context, a SparedAnswer) { told = append(told, a) }
	res, r, err := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "read_symbol", Name: "Add"})
	if err != nil || res.IsError {
		t.Fatalf("%v\n%s", err, resultText(res))
	}
	text := resultText(res)
	if n := len(text); n > DefaultLimits().MaxTotalBytes {
		t.Errorf("the answer is %d bytes", n)
	}
	if len(told) != 1 || told[0] != (SparedAnswer{Path: "calc.go", FileBytes: int64(len(src)), FileLines: 2006, Shown: int64(len(r.Items[0].Excerpt))}) {
		t.Errorf("the savings ledger was told %+v", told)
	}
	if strings.Contains(r.Summary, ", whole") || strings.Contains(text, "symbol_hash: ") || !strings.Contains(r.Summary, "not whole") {
		t.Errorf("a cut answer says it is whole, or gives the hash that vouches for it: %s", r.Summary)
	}
	m := regexp.MustCompile(`sandbox_id: \\?"(ans-[0-9a-f]{16})\\?".*line: (\d+)`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("the cut answer names no sandbox_id:\n%s", clipRunes(text, 900))
	}
	again, _, _ := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "read_symbol", Name: "Add", Fresh: true})
	if !strings.Contains(resultText(again), m[1]) {
		t.Error("the same answer was kept under another id")
	}
	// Read on until nothing follows: every line of the symbol was seen.
	var line int
	_, _ = fmt.Sscan(m[2], &line)
	shown := strings.TrimSuffix(r.Items[0].Excerpt, truncatedMark)
	seen := strings.Split(shown, "\n")
	seen = seen[:line-1]
	for range 50 {
		sres, sr, err := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "sandbox_query", SandboxID: m[1], Kind: "lines", Line: line, Limit: 400})
		if err != nil || sres.IsError {
			t.Fatalf("%v\n%s", err, resultText(sres))
		}
		for _, l := range strings.Split(sr.Items[0].Excerpt, "\n") {
			_, l, _ = strings.Cut(l, ": ")
			seen = append(seen, l)
		}
		next := regexp.MustCompile(`pass line=(\d+)`).FindStringSubmatch(strings.Join(sr.Notes, "\n"))
		if next == nil {
			break
		}
		_, _ = fmt.Sscan(next[1], &line)
	}
	if last := told[len(told)-1]; !last.Kept || !last.OfAnswer || last.Shown == 0 {
		t.Errorf("reading on told the savings ledger %+v", last)
	}
	if got, want := strings.Join(seen, "\n"), symbolLines(src, 3, 2005); got != want {
		t.Errorf("reading on gives %d lines, want the symbol's %d", len(seen), strings.Count(want, "\n")+1)
	}
}

func TestSandboxQueryServesOnlyTheLocalUser(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv := readFixture(t, longFunc(2000), 2005)
	remote, err := srv.ScopedAs(config.MCPCompact, nil, Permissions{ListAllProjects: true})
	if err != nil {
		t.Fatal(err)
	}
	ro := srv.deps
	ro.Config.ReadOnly = true
	readOnly, err := New(ro)
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*Server{"a token holder": remote, "a read-only server": readOnly} {
		res, _, _ := s.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "sandbox_query"})
		if !res.IsError {
			t.Errorf("%s may list kept outputs:\n%s", name, resultText(res))
		}
		if _, r, _ := s.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "read_symbol", Name: "Add"}); strings.Contains(strings.Join(r.Notes, " "), "sandbox_id") {
			t.Errorf("%s is told of an id it cannot read", name)
		}
	}
	if _, err := os.Stat(srv.deps.Config.RepoRoot + "/.graphlume/tee"); !os.IsNotExist(err) {
		t.Errorf("a server that keeps no outputs wrote some: %v", err)
	}
	res, _, _ := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "sandbox_query", SandboxID: "../../calc"})
	if !res.IsError || !strings.Contains(resultText(res), "not_found") {
		t.Errorf("an id that names no kept output: %s", resultText(res))
	}
}

// TestBatchReadsWholeOrSaysNot: a definition read inside a batch is there to
// its last line with its hash, or it is said not to be and no hash vouches
// for the lines left out.
func TestBatchReadsWholeOrSaysNot(t *testing.T) {
	parallelTest(t)
	for lines, whole := range map[int]bool{100: true, 2000: false} {
		src := longFunc(lines)
		srv := readFixture(t, src, lines+5)
		res, r, err := srv.graphlumeFrontdoor(context.Background(), nil, frontdoorArgs{Action: "batch", Items: []batchItem{
			{Action: "read_symbol", Args: map[string]any{"name": "Add"}},
			{Action: "symbol", Args: map[string]any{"name": "Add"}}}})
		if err != nil || res.IsError {
			t.Fatalf("%v\n%s", err, resultText(res))
		}
		text := resultText(res)
		if n := len(text); n > DefaultLimits().MaxTotalBytes {
			t.Errorf("%d lines: the answer is %d bytes", lines, n)
		}
		full := r.Items[0].Excerpt == symbolLines(src, 3, lines+5)
		if hash := strings.Contains(text, "symbol_hash: "); full != whole || hash != whole || strings.Contains(text, "not whole") == whole {
			t.Errorf("%d lines: whole %v, hash given %v:\n%s", lines, full, hash, clipRunes(text, 700))
		}
	}
	// Two that fit alone and not together.
	src := longFunc(450)
	srv := readFixture(t, src, 455)
	one := batchItem{Action: "read_symbol", Args: map[string]any{"name": "Add"}}
	res, r, err := srv.graphlumeFrontdoor(context.Background(), nil, frontdoorArgs{Action: "batch", Items: []batchItem{one, one, one}})
	if err != nil || res.IsError {
		t.Fatalf("%v\n%s", err, resultText(res))
	}
	if strings.Contains(resultText(res), "symbol_hash: ") && !strings.Contains(r.Items[0].Excerpt, "step 449") {
		t.Errorf("a cut definition keeps its hash:\n%s", clipRunes(resultText(res), 900))
	}
}

// explore shows a definition whole when it is short enough, with the hash an
// edit takes, and says so when it shows only the opening.
func TestExploreShowsAShortDefinitionWhole(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	src := longFunc(40)
	srv := readFixture(t, src, 45)
	res, r, err := srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "explore", Name: "Add"})
	if err != nil || res.IsError {
		t.Fatalf("explore: %v\n%s", err, resultText(res))
	}
	if want := symbolLines(src, 3, 45); r.Items[0].Excerpt != want {
		t.Errorf("the body is not the symbol's text:\n%s", r.Items[0].Excerpt)
	}
	if !strings.Contains(r.Summary, "Its excerpt is the whole source, lines 3-45; symbol_hash: "+symbolHash(src, 3, 45)) {
		t.Errorf("summary = %q", r.Summary)
	}

	// Without the file to read whole, the excerpt says that it is cut.
	f := newDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("v1", 40), 1, 40, dedupSymbol)
	cut := resultText(callTool(t, f.connect(t), "explore", map[string]any{"name": dedupSymbol}))
	if strings.Contains(cut, "symbol_hash") || !strings.Contains(cut, "Only the opening of its 40 lines is shown. Call 'definition' with whole: true for all of them.") {
		t.Errorf("a cut definition does not say so:\n%s", cut)
	}

	// A file that moved on since it was indexed is never called whole.
	srv = readFixture(t, src, 45)
	if err := os.WriteFile(srv.deps.Config.RepoRoot+"/calc.go", []byte(longFunc(41)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, r, _ = srv.graphlumeFrontdoor(ctx, nil, frontdoorArgs{Action: "explore", Name: "Add"}); strings.Contains(r.Summary, "whole") {
		t.Errorf("a changed file's lines are called whole: %q", r.Summary)
	}
}

// A query says what to look for, so without a kind it is searched for; a kind
// that takes no query says it did not use one.
func TestSandboxQuerySearchesForAQuery(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv := readFixture(t, longFunc(2000), 2005)
	id, err := tee.Keep(srv.deps.Config.RepoRoot, "ok 1\nnot ok 2 - want: 401\nok 3\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ask := func(a frontdoorArgs) (*Response, string) {
		t.Helper()
		a.Action = "sandbox_query"
		res, r, err := srv.graphlumeFrontdoor(ctx, nil, a)
		if err != nil || res.IsError {
			t.Fatalf("%+v: %v\n%s", a, err, resultText(res))
		}
		return r, resultText(res)
	}
	r, text := ask(frontdoorArgs{SandboxID: id, Query: "want: 401"})
	if !strings.HasPrefix(r.Summary, "1 of 3 lines match.") || !strings.Contains(r.Items[0].Excerpt, "not ok 2") || strings.Contains(r.Items[0].Excerpt, "ok 3") {
		t.Errorf("a query without a kind was not searched for:\n%s", text)
	}
	if r, text := ask(frontdoorArgs{SandboxID: id}); !strings.HasPrefix(r.Summary, "summary of ") || strings.Contains(text, "query was not used") {
		t.Errorf("without a query the summary is not given:\n%s", text)
	}
	if r, text := ask(frontdoorArgs{SandboxID: id, Kind: "head", Query: "want"}); !strings.HasPrefix(r.Summary, "head of ") || !strings.Contains(text, "query was not used") {
		t.Errorf("kind=head drops the query without a word:\n%s", text)
	}
	if _, text := ask(frontdoorArgs{Query: "want"}); !strings.Contains(text, id) || !strings.Contains(text, "query was not used") {
		t.Errorf("the list of outputs drops the query without a word:\n%s", text)
	}
}
