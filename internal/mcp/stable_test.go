package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/slice"
	"github.com/sutrakam/graphlume/pkg/model"
)

// seedScope is seedChain plus a test that calls entry, a generated file, a
// lock file and an oversized data file.
func seedScope(ctx context.Context, reg *registry.Registry, runID int64) {
	seedChain(ctx, reg, runID)
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	tf := model.File{Path: "svc/flow_test.go", Language: "go", ContentHash: "t1", ParseStatus: "ok", SizeBytes: 300}
	tfid, _ := w.AddFile(ctx, &tf)
	for _, f := range []model.File{
		{Path: "api/billing.pb.go", Language: "go", ContentHash: "g1", ParseStatus: "ok", SizeBytes: 900},
		{Path: "web/package-lock.json", Language: "json", ContentHash: "l1", ParseStatus: "skipped", SizeBytes: 90000},
		{Path: "data/huge.json", Language: "json", ContentHash: "h1", ParseStatus: "skipped", SizeBytes: 400 * 1024},
	} {
		_, _ = w.AddFile(ctx, &f)
	}
	test := model.Symbol{FileID: tfid, Kind: model.KindFunction, Name: "TestEntry", FQN: "svc.TestEntry",
		Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 9}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	testID, _ := w.AddSymbol(ctx, &test)
	_ = w.Flush(ctx)
	_ = w.Close()
	syms, _ := reg.Symbols(ctx, runID)
	var entry int64
	for _, s := range syms {
		if s.Name == "entry" {
			entry = s.ID
		}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{{SrcID: testID, DstID: entry, Kind: model.EdgeCalls,
		Confidence: model.ConfidenceHigh, Evidence: model.Evidence{FilePath: tf.Path,
			Range: model.Range{Start: model.Position{Line: 5}}, Source: model.SourceSourceCode, Detail: "same package"}}})
}

func structured(t *testing.T, raw any) Response {
	t.Helper()
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// scope reads the task as context does, asks the tests capability for the
// tests, and carries a stable block naming the files not to read.
func TestScopeBriefUsesContextAndTheTestsCapability(t *testing.T) {
	parallelTest(t)
	hist := fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
	}
	fs := newFullServer(t, seedScope, withHistory(hist))
	res := callTool(t, fs.sess, "scope", map[string]any{"task": "change how entry calls middle"})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("scope failed:\n%s", text)
	}
	r := structured(t, res.StructuredContent)

	var files, tests []Item
	for _, it := range r.Items {
		switch it.Kind {
		case "file":
			files = append(files, it)
		case "test":
			tests = append(tests, it)
		}
	}
	if len(files) == 0 || files[0].Path != "svc/flow.go" {
		t.Fatalf("entry files: %+v\n%s", files, text)
	}
	for _, f := range files {
		if strings.HasSuffix(f.Path, "_test.go") {
			t.Errorf("a test file was listed as an entry file: %s", f.Path)
		}
	}
	if len(tests) == 0 || tests[0].Name != "TestEntry" || tests[0].Path != "svc/flow_test.go" {
		t.Fatalf("tests should come from the tests capability: %+v\n%s", tests, text)
	}
	sc := r.Stable
	if sc == nil || sc.DoNotReadTotal != 3 {
		t.Fatalf("stable block: %+v\n%s", sc, text)
	}
	for _, want := range []string{"api/billing.pb.go (ext:.pb.go)", "data/huge.json (size:>250KB)", "web/package-lock.json (lockfile:package-lock.json)"} {
		if !strings.Contains(sc.Text, "do_not_read: "+want) {
			t.Errorf("do_not_read is missing %s:\n%s", want, sc.Text)
		}
	}
	if len(sc.Hotspots) == 0 || !strings.HasPrefix(sc.Hotspots[0], "hotspot: svc/flow.go changed in 3 of the last 3 commit(s), rank 1") ||
		!strings.Contains(sc.Hotspots[0], "changes with store.go") {
		t.Errorf("hotspot advisory: %v", sc.Hotspots)
	}
	if !strings.Contains(text, "stable_context: prefix_sha256="+sc.PrefixSHA256) {
		t.Errorf("the text does not carry the stable block:\n%s", text)
	}

	// The same question against the same index is the same stable bytes.
	again := structured(t, callTool(t, fs.sess, "scope", map[string]any{"task": "change how entry calls middle"}).StructuredContent)
	if again.Stable == nil || again.Stable.Text != sc.Text || again.Stable.PrefixSHA256 != sc.PrefixSHA256 {
		t.Fatalf("the stable block changed between two calls:\n%+v\n%+v", sc, again.Stable)
	}
}

func TestScopeRefusesBadArguments(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedScope)
	for _, args := range []map[string]any{{"task": "  "}, {"task": "x", "max_files": 51}, {"task": "x", "max_files": -1}} {
		if res := callTool(t, fs.sess, "scope", args); !res.IsError {
			t.Errorf("%v was accepted:\n%s", args, resultText(res))
		}
	}
}

// context names the files not to read, the generated file a pack item sits
// in among them, read by its header.
func TestContextCarriesDoNotRead(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedScope)
	root := fs.srv.deps.Config.RepoRoot
	if err := os.MkdirAll(filepath.Join(root, "svc"), 0o755); err != nil {
		t.Fatal(err)
	}
	// flow.go is generated by its header, which only reading it shows.
	if err := os.WriteFile(filepath.Join(root, "svc", "flow.go"), []byte("// Code generated by stringer. DO NOT EDIT.\npackage svc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, fs.sess, "context", map[string]any{"task": "change how entry calls middle"})
	r := structured(t, res.StructuredContent)
	if r.Stable == nil {
		t.Fatalf("no stable block:\n%s", resultText(res))
	}
	if !strings.Contains(r.Stable.Text, "do_not_read: svc/flow.go (header:Code generated)") ||
		!strings.Contains(r.Stable.Text, "do_not_read: api/billing.pb.go") {
		t.Fatalf("do_not_read:\n%s", r.Stable.Text)
	}
	if !strings.HasPrefix(r.Stable.Text, "<tier1_repo_invariants>\n") {
		t.Fatalf("the block is not laid out stable tier first:\n%s", r.Stable.Text)
	}
}

// The handoff capsule starts with the stable block, before the goal and the
// caveats, so its first bytes do not change while the session's diff does.
func TestHandoffLeadsWithTheStableBlock(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	c, text := runHandoff(t, srv, handoffArgs{Goal: "move the flow"}, fakeGit(map[string]string{"HEAD": builtSHA, builtSHA: builtSHA}, editMiddle, nil))
	if c.Stable != nil {
		t.Fatalf("a capsule with nothing not to read carries a stable block: %+v", c.Stable)
	}
	if !strings.HasPrefix(text, "# Session handoff\nGoal: move the flow\n") {
		t.Fatalf("capsule:\n%s", text)
	}

	sc := newStableContext([]slice.FileClassification{{FilePath: "a.pb.go", Reason: "ext:.pb.go"}}, 1, nil)
	c.Stable = sc
	out := formatHandoffCapsule(c, 800)
	if !strings.HasPrefix(out, "# Session handoff\nstable_context: prefix_sha256="+sc.PrefixSHA256+"\n<tier1_repo_invariants>\ndo_not_read: a.pb.go (ext:.pb.go)\n") {
		t.Fatalf("capsule:\n%s", out)
	}
	if len(out) > 800*4 {
		t.Fatalf("over budget: %d bytes", len(out))
	}
}

// The do_not_read cache holds at most stableCacheSize index states and
// evicts the oldest.
func TestStableCacheEvictsTheOldest(t *testing.T) {
	parallelTest(t)
	var c stableCache
	builds := 0
	get := func(k string) {
		if _, err := c.get(k, func() ([]slice.FileInfo, error) { builds++; return []slice.FileInfo{{Path: k}}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < stableCacheSize+3; i++ {
		get(fmt.Sprintf("run%d", i))
	}
	if len(c.entries) != stableCacheSize || len(c.order) != stableCacheSize {
		t.Fatalf("cache holds %d entries (%d ordered), cap %d", len(c.entries), len(c.order), stableCacheSize)
	}
	before := builds
	get(fmt.Sprintf("run%d", stableCacheSize+2)) // newest: a hit
	if builds != before {
		t.Fatal("the newest entry was rebuilt")
	}
	get("run0") // oldest: evicted, so rebuilt
	if builds != before+1 {
		t.Fatal("the oldest entry was not evicted")
	}
}

// Tests found for several definitions are ordered strongest evidence first:
// a proven, direct call outranks a file-name match whichever definition it
// was found for; ties keep the order the definitions were asked in.
func TestRankTestsOrdersByEvidence(t *testing.T) {
	parallelTest(t)
	hit := func(path string, conf model.Confidence, depth int) scopeTest {
		var h tests.TestHit
		h.FilePath, h.Confidence, h.Depth = path, conf, depth
		return scopeTest{hit: h}
	}
	ts := []scopeTest{
		hit("a_name_match_test.go", model.ConfidenceLow, 0),
		hit("b_deep_test.go", model.ConfidenceHigh, 3),
		hit("c_direct_test.go", model.ConfidenceHigh, 1),
		hit("d_unpathed_test.go", model.ConfidenceHigh, 0),
		hit("e_exact_test.go", model.ConfidenceExact, 2),
	}
	rankTests(ts)
	var got []string
	for _, x := range ts {
		got = append(got, x.hit.FilePath)
	}
	want := []string{"e_exact_test.go", "c_direct_test.go", "b_deep_test.go", "d_unpathed_test.go", "a_name_match_test.go"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Under a path scope the stable block names, counts and ranks only the files
// the caller may read.
func TestStableBlockUnderPathScope(t *testing.T) {
	parallelTest(t)
	hist := fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "lib/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "lib/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go", "lib/store.go"}},
	}
	fs := newFullServer(t, seedScope, withHistory(hist))
	fs.srv.deps.PathScope = []string{"svc/**"}
	res := callTool(t, fs.sess, "scope", map[string]any{"task": "change how entry calls middle"})
	text := resultText(res)
	for _, f := range []string{"api/billing.pb.go", "data/huge.json", "web/package-lock.json", "rank ", "changes with"} {
		if strings.Contains(text, f) {
			t.Errorf("the scoped answer carries %q:\n%s", f, text)
		}
	}
	sc := structured(t, res.StructuredContent).Stable
	if sc == nil || len(sc.Hotspots) == 0 || !strings.HasPrefix(sc.Hotspots[0], "hotspot: svc/flow.go") {
		t.Fatalf("the hotspot in the paths is lost: %+v\n%s", sc, text)
	}
	if sc.DoNotReadTotal != 0 {
		t.Errorf("do_not_read_total %d counts files outside the paths", sc.DoNotReadTotal)
	}
}

// The stable block's lines are the same on every context answer in a
// repository. A conversation is sent each of them once: a later answer's text
// counts the lines it already holds and says how to get them again, the
// structured copy still carries the whole block, and fresh: true resends it.
func TestStableBlockIsSentOncePerSession(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedScope)
	args := map[string]any{"task": "change how entry calls middle"}
	const line = "do_not_read: api/billing.pb.go"

	first := callTool(t, fs.sess, "context", args)
	text := resultText(first)
	if !strings.Contains(text, line) || strings.Contains(text, "stable_context_held:") {
		t.Fatalf("the first answer does not carry the block whole:\n%s", text)
	}
	whole := structured(t, first.StructuredContent).Stable
	if whole == nil {
		t.Fatal("no stable block")
	}

	second := callTool(t, fs.sess, "context", args)
	text = resultText(second)
	if strings.Contains(text, line) || strings.Contains(text, "<tier1_repo_invariants>") {
		t.Errorf("the second answer repeats a line this session holds:\n%s", text)
	}
	n := len(stableLines(whole))
	for _, want := range []string{
		"stable_context: prefix_sha256=" + whole.PrefixSHA256 + "\n",
		fmt.Sprintf("stable_context_held: %d line(s) of this block were sent earlier in this session and still hold", n),
		"fresh: true resends them",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the second answer does not say %q:\n%s", want, text)
		}
	}
	if again := structured(t, second.StructuredContent).Stable; again == nil || again.Text != whole.Text {
		t.Errorf("the structured copy lost the block: %+v", again)
	}

	args["fresh"] = true
	fresh := resultText(callTool(t, fs.sess, "context", args))
	if !strings.Contains(fresh, line) || strings.Contains(fresh, "stable_context_held:") {
		t.Errorf("fresh: true does not resend the block:\n%s", fresh)
	}

	// Another conversation holds nothing.
	other := newFullServer(t, seedScope)
	if text := resultText(callTool(t, other.sess, "context", map[string]any{"task": "change how entry calls middle"})); !strings.Contains(text, line) {
		t.Errorf("a new session was not sent the block:\n%s", text)
	}
}

// A block with lines the session holds and lines it does not sends the new
// ones under their tier, and a line last sent longer ago than the call window
// is sent again.
func TestStableBlockSendsOnlyNewLines(t *testing.T) {
	block := func(deny []string, adv ...string) *Response {
		cls := make([]slice.FileClassification, 0, len(deny))
		for _, d := range deny {
			cls = append(cls, slice.FileClassification{FilePath: d, Kind: "oversized", Reason: "size:>250KB"})
		}
		return &Response{Summary: "s", IndexRevision: 1, Stable: newStableContext(cls, len(cls), adv)}
	}
	held := []string{"docs/img/deployment/a.svg", "docs/img/deployment/b.svg", "docs/img/tutorial/package.svg", "docs/release-notes.md"}
	l := newSessionLedger()
	a := block(held)
	l.deliver("p", a, true)
	if saved := l.deliverStable("p", a, true); saved != 0 || a.stableHeld != nil {
		t.Fatalf("a first block was withheld: %d %v", saved, a.stableHeld)
	}
	b := block(append(append([]string(nil), held...), "c.svg"), "hotspot: x.go changed 40 times")
	l.deliver("p", b, true)
	saved := l.deliverStable("p", b, true)
	text := b.Stable.render(b.stableHeld)
	if saved != len(b.Stable.render(nil))-len(text) || saved <= 0 {
		t.Errorf("saved %d, the text lost %d", saved, len(b.Stable.render(nil))-len(text))
	}
	for _, want := range []string{"<tier1_repo_invariants>\n", "c.svg", "</tier1_repo_invariants>\n", "<tier2_structure>\nhotspot: x.go changed 40 times\n</tier2_structure>\n", "stable_context_held: 4 line(s)"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "a.svg") || strings.Contains(text, "release-notes") {
		t.Errorf("held lines were repeated:\n%s", text)
	}

	// Two short lines cost less than saying they were held: sent whole.
	short := newSessionLedger()
	for i := 0; i < 2; i++ {
		r := block([]string{"a", "b"})
		short.deliver("p", r, true)
		if short.deliverStable("p", r, true) != 0 || r.stableHeld != nil {
			t.Errorf("call %d: a block shorter than its pointer was withheld", i)
		}
	}

	// Another index revision starts again: the block is derived from it.
	c := block(held)
	c.IndexRevision = 2
	l.deliver("p", c, true)
	if l.deliverStable("p", c, true) != 0 {
		t.Error("lines sent at another revision were withheld")
	}

	// Past the call window the lines are sent again.
	for i := 0; i <= maxCallsRetained; i++ {
		l.deliver("p", &Response{}, true)
	}
	d := block(held)
	d.IndexRevision = 2
	if l.deliverStable("p", d, true) != 0 || d.stableHeld != nil {
		t.Error("lines older than the call window were withheld")
	}
}
