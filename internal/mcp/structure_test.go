package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fullServer is a fully wired server on the `full` profile, returned both as
// the *Server (for NewInvoker and Tools) and as a connected protocol client.
type fullServer struct {
	srv  *Server
	sess *sdk.ClientSession
	reg  *registry.Registry
}

type fullOption func(*Deps)

func withHistory(h hotspots.History) fullOption { return func(d *Deps) { d.History = h } }
func withAudit(a *AuditLog) fullOption          { return func(d *Deps) { d.Audit = a } }
func withProfile(p config.MCPProfile) fullOption {
	return func(d *Deps) { d.Config.MCPProfile = p }
}
func textOnlyWire(d *Deps) { d.Config.MCPStructuredContent = false }

// structuredDefaults is the default configuration with the structured copy
// on, for a test that reads the envelope from a server on the default profile.
func structuredDefaults() config.Config {
	cfg := config.Defaults()
	cfg.MCPStructuredContent = true
	return cfg
}
func withJudgeable(f func(string) bool) fullOption { return func(d *Deps) { d.Judgeable = f } }

func newFullServer(t *testing.T, seed func(context.Context, *registry.Registry, int64), opts ...fullOption) fullServer {
	t.Helper()
	return newFullServerClient(t, seed, nil, opts...)
}

// newFullServerClient is newFullServer with options for the protocol client,
// for tests that need to hear notifications.
func newFullServerClient(t *testing.T, seed func(context.Context, *registry.Registry, int64), copts *sdk.ClientOptions, opts ...fullOption) fullServer {
	t.Helper()
	ctx := context.Background()

	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(ctx, reg, run.ID)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	// Its own empty folder: with no root the server opened the directory the
	// test ran in, the GraphLume checkout itself, and a shallow clone of it
	// (the release job's) changed what the history tools reported.
	cfg.RepoRoot = t.TempDir()
	cfg.MCPProfile = config.MCPFull
	// A test that picks a text-only profile (withProfile) usually still reads
	// the structured envelope; textOnlyWire turns it back off.
	cfg.MCPStructuredContent = true
	deps := Deps{Registry: reg, Graph: graph.New(db), Config: cfg}
	for _, o := range opts {
		o(&deps)
	}

	srv, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, copts)
	sess, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return fullServer{srv: srv, sess: sess, reg: reg}
}

// seedChain builds entry -> middle -> leaf, an uncalled unexported helper, and
// an exported function nothing calls.
func seedChain(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/flow.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 4000}
	fid, _ := w.AddFile(ctx, &f)
	g := model.File{Path: "svc/store.go", Language: "go", ContentHash: "c2", ParseStatus: "ok", SizeBytes: 800}
	gid, _ := w.AddFile(ctx, &g)

	sym := func(fileID int64, name string, line, end int, exported bool) int64 {
		s := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "svc." + name, Exported: exported,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	entry := sym(fid, "entry", 1, 10, true)
	middle := sym(fid, "middle", 20, 30, false)
	leaf := sym(gid, "leaf", 1, 5, false)
	sym(fid, "orphanHelper", 40, 90, false)
	sym(gid, "PublicUnused", 10, 12, true)
	_ = w.Flush(ctx)
	_ = w.Close()

	edge := func(src, dst int64, file string, line int, conf model.Confidence) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: conf,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "same package"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(entry, middle, f.Path, 5, model.ConfidenceHigh),
		edge(middle, leaf, f.Path, 25, model.ConfidenceMedium),
	})
}

func TestFullProfileExposesTheStructureTools(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	have := map[string]bool{}
	for _, name := range fs.srv.Tools() {
		have[name] = true
	}
	for _, want := range FullOnlyTools() {
		if !have[want] {
			t.Errorf("full profile does not expose %q", want)
		}
	}
}

// The standard profile is a size its users chose. Adding tools must not grow
// it behind their backs.
func TestStandardProfileDoesNotGainTheStructureTools(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPStandard))
	for _, name := range fs.srv.Tools() {
		for _, fullOnly := range FullOnlyTools() {
			if name == fullOnly {
				t.Errorf("standard profile exposes full-only tool %q", name)
			}
		}
	}
	_, standard := ProfileTools()
	if got := len(fs.srv.Tools()); got != len(standard) {
		t.Errorf("standard exposes %d tools, its list names %d", got, len(standard))
	}
}

func TestFindCalleesListsWhatASymbolCalls(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "callees", map[string]any{"name": "entry"})
	text := resultText(res)

	if res.IsError {
		t.Fatalf("callees failed:\n%s", text)
	}
	if !strings.Contains(text, "middle") {
		t.Errorf("callee missing:\n%s", text)
	}
	if strings.Contains(text, "leaf") {
		t.Errorf("callees is one hop; leaf is two away:\n%s", text)
	}
	if !strings.Contains(text, "INSIDE this index") {
		t.Errorf("the library-call limit is not stated:\n%s", text)
	}
}

func TestFindCalleesHonoursTheConfidenceFloor(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	text := resultText(callTool(t, fs.sess, "callees", map[string]any{"name": "middle", "min_confidence": "high"}))
	if strings.Contains(text, "- calls leaf") {
		t.Errorf("a medium edge passed a high floor:\n%s", text)
	}
}

func TestFindImplementationsReportsBothDirections(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedDispatchGraph)

	down := resultText(callTool(t, fs.sess, "implementations", map[string]any{"name": "persist"}))
	if !strings.Contains(down, "persistMySQL") || !strings.Contains(down, "subtype") {
		t.Errorf("the implementer is missing or unlabelled:\n%s", down)
	}

	up := resultText(callTool(t, fs.sess, "implementations", map[string]any{"name": "persistMySQL"}))
	if !strings.Contains(up, "supertype") || !strings.Contains(up, "persist") {
		t.Errorf("the supertype is missing or unlabelled:\n%s", up)
	}
	if !strings.Contains(up, "none declared") {
		t.Errorf("the structural-typing limit is not stated:\n%s", up)
	}
}

func TestTraceCallPathReturnsEveryHopWithEvidence(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf"})
	text := resultText(res)

	if res.IsError {
		t.Fatalf("trace failed:\n%s", text)
	}
	for _, want := range []string{"entry -> middle", "middle -> leaf", "2 hop(s)", "hop 1 of 2", "hop 2 of 2", "svc/flow.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	// The weakest hop is medium, and the agent must be able to see that.
	if !strings.Contains(text, "medium") {
		t.Errorf("the medium hop's confidence is not shown:\n%s", text)
	}
}

func TestTraceCallPathExcludeRemovesARoute(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	// The only route from entry to leaf runs through middle.
	res := callTool(t, fs.sess, "trace", map[string]any{
		"from": "entry", "to": "leaf", "exclude": []string{"middle"},
	})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("trace with exclude failed:\n%s", text)
	}
	if !strings.Contains(text, "No route found") {
		t.Errorf("excluding the only intermediate must leave no route:\n%s", text)
	}

	tooMany := make([]string, maxExcludeNames+1)
	for i := range tooMany {
		tooMany[i] = "x"
	}
	if res := callTool(t, fs.sess, "trace", map[string]any{
		"from": "entry", "to": "leaf", "exclude": tooMany,
	}); !res.IsError {
		t.Error("an exclude list over the limit must be rejected")
	}
}

func TestTraceCallPathWaypoints(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	// entry -> middle -> leaf: middle is on the only route.
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf", "via": "middle"})
	if text := resultText(res); res.IsError || !strings.Contains(text, "entry -> middle") {
		t.Fatalf("a route through via=middle was not found:\n%s", text)
	}
	if res := callTool(t, fs.sess, "trace", map[string]any{
		"from": "entry", "to": "leaf", "through": []string{"middle"},
	}); !res.IsError {
		t.Error("'through' without 'via' must be rejected")
	}
	if res := callTool(t, fs.sess, "trace", map[string]any{
		"from": "entry", "to": "leaf", "via": "middle", "through": []string{"a", "b", "c", "d"},
	}); !res.IsError {
		t.Error("more waypoints than the bound must be rejected")
	}
}

func TestTraceCallPathNoRouteIsNotProof(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	// The graph is directed: leaf does not reach entry.
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "leaf", "to": "entry"})
	text := resultText(res)

	if res.IsError {
		t.Fatalf("no route is an answer, not a failure:\n%s", text)
	}
	if !strings.Contains(text, "No route found") || !strings.Contains(text, "not proof") {
		t.Errorf("an empty route must say it proves nothing:\n%s", text)
	}
}

func TestTraceCallPathRejectsBadArguments(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	if res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": " "}); !res.IsError {
		t.Error("an empty 'to' must be rejected")
	}
	if res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf", "max_depth": -1}); !res.IsError {
		t.Error("a negative max_depth must be rejected")
	}
	// A missing symbol is guidance, not a failure.
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "noSuchSymbol"})
	if res.IsError || !strings.Contains(resultText(res), "No symbol named") {
		t.Errorf("a missing symbol should be guidance:\n%s", resultText(res))
	}
}

func TestFindDeadCodeGradesAndWarns(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "deadcode", map[string]any{})
	text := resultText(res)

	if res.IsError {
		t.Fatalf("deadcode failed:\n%s", text)
	}
	if !strings.Contains(text, "orphanHelper") || !strings.Contains(text, "likely unused") {
		t.Errorf("the unexported, uncalled helper should be listed as likely unused:\n%s", text)
	}
	if strings.Contains(text, "PublicUnused") {
		t.Errorf("exported definitions are off by default:\n%s", text)
	}
	if strings.Contains(text, "- function middle") || strings.Contains(text, "- function leaf") {
		t.Errorf("a called function was listed as dead:\n%s", text)
	}
	if !strings.Contains(text, "not proven unused") {
		t.Errorf("the warning against deleting on this evidence is missing:\n%s", text)
	}
	// The verdict grades edge confidence; a dead-code row has no edge.
	if strings.Contains(text, "VERDICT") {
		t.Errorf("a dead-code answer must not carry an edge-confidence verdict:\n%s", text)
	}
}

func TestFindDeadCodeIncludesExportedWhenAsked(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	text := resultText(callTool(t, fs.sess, "deadcode", map[string]any{"include_exported": true}))
	if !strings.Contains(text, "PublicUnused") || !strings.Contains(text, "possibly unused") {
		t.Errorf("an exported candidate should be listed as possibly unused:\n%s", text)
	}

	only := resultText(callTool(t, fs.sess, "deadcode", map[string]any{"include_exported": true, "min_certainty": "likely"}))
	if strings.Contains(only, "PublicUnused") {
		t.Errorf("min_certainty=likely must drop possible candidates:\n%s", only)
	}
	if res := callTool(t, fs.sess, "deadcode", map[string]any{"min_certainty": "certain"}); !res.IsError {
		t.Error("an unknown min_certainty must be rejected")
	}
}

// seedTestOnly adds to seedChain a test file whose one test calls a production
// function nothing else calls, and a function already called from production.
func seedTestOnly(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	prod := model.File{Path: "svc/parse.go", Language: "go", ContentHash: "t1", ParseStatus: "ok", SizeBytes: 900}
	pid, _ := w.AddFile(ctx, &prod)
	test := model.File{Path: "svc/parse_test.go", Language: "go", ContentHash: "t2", ParseStatus: "ok", SizeBytes: 400}
	tid, _ := w.AddFile(ctx, &test)

	sym := func(fileID int64, name string, line, end int) int64 {
		s := model.Symbol{
			FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "svc." + name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	legacy := sym(pid, "legacyParse", 1, 30)
	shared := sym(pid, "sharedParse", 40, 50)
	prodCaller := sym(pid, "parseAll", 60, 70)
	testFn := sym(tid, "TestLegacyParse", 1, 20)
	_ = w.Flush(ctx)
	_ = w.Close()

	edge := func(src, dst int64, file string, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "same package"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(testFn, legacy, test.Path, 5),
		edge(testFn, shared, test.Path, 6),
		edge(prodCaller, shared, prod.Path, 65),
	})
}

// The second finding is opt-in, is never called likely or unused, and leaves
// the first finding's answer as it was.
func TestFindDeadCodeListsTestOnlyCodeOnlyWhenAsked(t *testing.T) {
	parallelTest(t)
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		seedChain(ctx, reg, runID)
		seedTestOnly(ctx, reg, runID)
	}
	fs := newFullServer(t, seed)

	plain := resultText(callTool(t, fs.sess, "deadcode", map[string]any{}))
	if strings.Contains(plain, "legacyParse") || strings.Contains(plain, "only in test files") {
		t.Errorf("the default answer must not mention code only tests reach:\n%s", plain)
	}

	res := callTool(t, fs.sess, "deadcode", map[string]any{"include_test_only": true})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("deadcode include_test_only failed:\n%s", text)
	}
	if !strings.Contains(text, "legacyParse") || !strings.Contains(text, "reached only from tests (possible, never likely)") {
		t.Errorf("legacyParse should be listed as reached only from tests, and labelled possible:\n%s", text)
	}
	if !strings.Contains(text, "1 definition(s) have callers only in test files") {
		t.Errorf("the summary should count the test-only definitions separately:\n%s", text)
	}
	if strings.Contains(text, "sharedParse") {
		t.Errorf("sharedParse has a production caller and must not be listed:\n%s", text)
	}
	if strings.Contains(text, "- function TestLegacyParse") {
		t.Errorf("a test must not be listed as code only tests reach:\n%s", text)
	}
	// The first finding is still there, still graded as it was.
	if !strings.Contains(text, "orphanHelper") || !strings.Contains(text, "likely unused") {
		t.Errorf("the unreferenced answer changed when the second section was added:\n%s", text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "legacyParse") && strings.Contains(line, "likely unused") {
			t.Errorf("a test-only row is described as likely unused: %q", line)
		}
	}
	if !strings.Contains(text, "judgement") {
		t.Errorf("the answer must say that deleting test-only code is a judgement it does not make:\n%s", text)
	}
}

func TestFindDeadCodeSkipsUnjudgedLanguages(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withJudgeable(func(string) bool { return false }))
	text := resultText(callTool(t, fs.sess, "deadcode", map[string]any{}))
	if strings.Contains(text, "- function orphanHelper") {
		t.Errorf("a language the index cannot judge must not produce candidates:\n%s", text)
	}
	if !strings.Contains(text, "were not judged") {
		t.Errorf("the unjudged languages must be reported:\n%s", text)
	}
}

type fixedHistory []hotspots.Commit

func (f fixedHistory) Commits(_ context.Context, limit int) ([]hotspots.Commit, error) {
	if len(f) > limit {
		return f[:limit], nil
	}
	return f, nil
}

func TestFindHotspotsRanksAndReportsCoupling(t *testing.T) {
	parallelTest(t)
	hist := fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "d", When: 1_700_300_000, Paths: []string{"svc/flow.go"}},
	}
	fs := newFullServer(t, seedChain, withHistory(hist))
	res := callTool(t, fs.sess, "hotspots", map[string]any{})
	text := resultText(res)

	if res.IsError {
		t.Fatalf("hotspots failed:\n%s", text)
	}
	flow, storeAt := strings.Index(text, "- file flow.go"), strings.Index(text, "- file store.go")
	if flow < 0 || storeAt < 0 || flow > storeAt {
		t.Errorf("svc/flow.go (4 commits, 4000 bytes) should rank above svc/store.go:\n%s", text)
	}
	for _, want := range []string{"score 100", "4 commit(s)", "- changes_with store.go  svc/store.go",
		"committed with flow.go in 3 of its 4 commit(s)", "impact cannot see"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
}

// A coupled file must survive long paths: it is a row of its own, so the
// per-item byte bound cannot cut it off the end of the hotspot's reason.
func TestFindHotspotsCouplingSurvivesLongPaths(t *testing.T) {
	parallelTest(t)
	long := strings.Repeat("deeply/nested/", 12)
	a, b := long+"alpha_service.go", long+"beta_repository.go"
	seed := func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		for i, p := range []string{a, b} {
			f := model.File{Path: p, Language: "go", ContentHash: p, ParseStatus: "ok", SizeBytes: int64(1000 * (2 - i))}
			fid, _ := w.AddFile(ctx, &f)
			s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "f", FQN: p + "#f",
				Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 2}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			_, _ = w.AddSymbol(ctx, &s)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	}
	hist := fixedHistory{{SHA: "1", Paths: []string{a, b}}, {SHA: "2", Paths: []string{a, b}}, {SHA: "3", Paths: []string{a, b}}}
	fs := newFullServer(t, seed, withHistory(hist))
	text := resultText(callTool(t, fs.sess, "hotspots", map[string]any{}))
	if !strings.Contains(text, "- changes_with beta_repository.go  "+b) {
		t.Errorf("the coupled file's full path is missing:\n%s", text)
	}
}

func TestFindHotspotsWithoutHistoryIsGuidance(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "hotspots", map[string]any{})
	if res.IsError {
		t.Fatalf("no history is a state of the world, not a malfunction:\n%s", resultText(res))
	}
	if !strings.Contains(resultText(res), "No commit history") {
		t.Errorf("the answer should say why nothing was ranked:\n%s", resultText(res))
	}
}

// ---------------------------------------------------------------- naming

func TestEveryToolNameFollowsTheConvention(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	for _, name := range fs.srv.Tools() {
		if !ValidToolName(name) {
			t.Errorf("tool %q is not a recognized valid tool name", name)
		}
	}
	for _, name := range fs.srv.Prompts() {
		if !ValidPromptName(name) {
			t.Errorf("prompt %q is not a recognized valid prompt name", name)
		}
	}
}

func TestValidToolName(t *testing.T) {
	parallelTest(t)
	for name, want := range map[string]bool{
		"callers": true, "context": true, "impact": true, "trace": true,
		"hotspots": true, "endpoints": true, "overview": true, "symbol": true,
		"impact_analysis": false, "resolution_coverage": false, // noun phrases
		"detect_blindspots": false, // not one of the verbs
		"findCallers":       false, "find": false, "find_": false, "Find_callers": false,
		"find__callers": false, "find_callers_": false, "do_thing": false, "find-callers": false, "": false,
	} {
		if got := ValidToolName(name); got != want {
			t.Errorf("ValidToolName(%q) = %v, want %v", name, got, want)
		}
	}
}

// ---------------------------------------------------------------- guidance

func TestInstructionsAreShortAndNameOnlyAvailableTools(t *testing.T) {
	parallelTest(t)
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		text := serverInstructions(p)
		if len(text) > maxInstructionBytes {
			t.Errorf("%s: instructions are %d bytes, over the %d budget every session pays", p, len(text), maxInstructionBytes)
		}
		for _, must := range []string{"context", "exact", "never that nothing exists"} {
			if !strings.Contains(text, must) {
				t.Errorf("%s: instructions do not mention %q", p, must)
			}
		}
	}
	if strings.Contains(serverInstructions(config.MCPMinimal), "impact") {
		t.Error("the minimal profile does not expose impact; its instructions must not name it")
	}
	if !strings.Contains(serverInstructions(config.MCPStandard), "impact") {
		t.Error("the standard profile exposes impact; its instructions should say when to use it")
	}
}

func TestInstructionsReachTheClient(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	init := fs.sess.InitializeResult()
	if init == nil || !strings.Contains(init.Instructions, "context") {
		t.Errorf("initialize result carries no instructions: %+v", init)
	}
}

func TestPromptsBuildWorkflowsFromAvailableTools(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()

	full := newFullServer(t, seedChain)
	got, err := full.sess.GetPrompt(ctx, &sdk.GetPromptParams{Name: "plan_refactor", Arguments: map[string]string{"symbol": "leaf"}})
	if err != nil {
		t.Fatal(err)
	}
	text := got.Messages[0].Content.(*sdk.TextContent).Text
	for _, want := range []string{`"leaf"`, "callers", "impact", "implementations", "Do not edit any file yet"} {
		if !strings.Contains(text, want) {
			t.Errorf("plan_refactor on full is missing %q:\n%s", want, text)
		}
	}

	minimal := newFullServer(t, seedChain, withProfile(config.MCPMinimal))
	got, err = minimal.sess.GetPrompt(ctx, &sdk.GetPromptParams{Name: "plan_refactor", Arguments: map[string]string{"symbol": "leaf"}})
	if err != nil {
		t.Fatal(err)
	}
	text = got.Messages[0].Content.(*sdk.TextContent).Text
	if strings.Contains(text, "impact") || strings.Contains(text, "implementations") {
		t.Errorf("plan_refactor on minimal names a tool that profile does not expose:\n%s", text)
	}

	if _, err := full.sess.GetPrompt(ctx, &sdk.GetPromptParams{Name: "plan_refactor"}); err == nil {
		t.Error("a missing required argument must be an error")
	}
	if len(full.srv.Prompts()) != len(promptSpecs()) {
		t.Errorf("registered %d prompts, specs define %d", len(full.srv.Prompts()), len(promptSpecs()))
	}
}

// ---------------------------------------------------------------- invoker

// The REST endpoint and the CLI go through the invoker, so its answer must be
// the protocol's answer.
func TestInvokerAnswersExactlyAsTheProtocolDoes(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	ctx := context.Background()

	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"callers", map[string]any{"name": "leaf"}},
		{"callees", map[string]any{"name": "entry"}},
		{"trace", map[string]any{"from": "entry", "to": "leaf"}},
		{"deadcode", map[string]any{}},
		{"overview", map[string]any{}},
	} {
		raw, _ := json.Marshal(tc.args)
		got, err := inv.Call(ctx, tc.tool, raw)
		if err != nil {
			t.Fatalf("%s: %v", tc.tool, err)
		}
		// A fresh protocol session, so neither side has dedup history.
		want := resultText(callTool(t, newFullServer(t, seedChain).sess, tc.tool, tc.args))
		if stripVolatile(got.Text) != stripVolatile(want) {
			t.Errorf("%s: invoker and protocol disagree\n--- invoker\n%s\n--- protocol\n%s", tc.tool, got.Text, want)
		}
		if len(got.Structured) == 0 {
			t.Errorf("%s: no structured result", tc.tool)
		}
	}
}

// stripVolatile removes the index-age line, which differs between two servers
// built a moment apart.
func stripVolatile(s string) string {
	var keep []string
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "second(s) ago") || strings.Contains(line, "indexed ") && strings.Contains(line, " ago") {
			continue
		}
		keep = append(keep, line)
	}
	return strings.Join(keep, "\n")
}

// A front-end session is not a conversation: asking the same question twice
// must return the same full answer, never a pointer back at the first.
func TestInvokerIsStateless(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedPaymentGraph)
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()

	args := json.RawMessage(`{"query":"handleCallback"}`)
	first, err := inv.Call(ctx, "search", args)
	if err != nil {
		t.Fatal(err)
	}
	second, err := inv.Call(ctx, "search", args)
	if err != nil {
		t.Fatal(err)
	}
	if first.Text != second.Text {
		t.Errorf("the second identical call was answered differently:\n--- first\n%s\n--- second\n%s", first.Text, second.Text)
	}
}

func TestInvokerToolsReportTheirCost(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()

	tools, err := inv.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != len(fs.srv.Tools()) {
		t.Fatalf("invoker lists %d tools, server registered %d", len(tools), len(fs.srv.Tools()))
	}
	for i, tool := range tools {
		if i > 0 && tools[i-1].Name >= tool.Name {
			t.Errorf("tools are not sorted: %s before %s", tools[i-1].Name, tool.Name)
		}
		if tool.SchemaBytes <= len(tool.Description) || tool.EstimatedTokens == 0 {
			t.Errorf("%s: schema cost %d bytes / %d tokens is not plausible", tool.Name, tool.SchemaBytes, tool.EstimatedTokens)
		}
		if !json.Valid(tool.InputSchema) {
			t.Errorf("%s: input schema is not JSON", tool.Name)
		}
	}
}

func TestInvokerRejectsUnknownToolsAndBadArguments(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()

	if _, err := inv.Call(ctx, "delete_everything", nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("an unknown tool should return ErrUnknownTool, got %v", err)
	}
	if _, err := inv.Call(ctx, "callers", json.RawMessage(`["not","an","object"]`)); err == nil {
		t.Error("non-object arguments must be rejected")
	}
	// There are no aliases: a name the server never registered is unknown.
	if _, err := inv.Call(ctx, "impact_analysis", json.RawMessage(`{"symbol":"leaf"}`)); err == nil {
		t.Error("an unregistered name was accepted; tools have one name each")
	}
}

// ---------------------------------------------------------------- audit

func TestAuditLogRecordsEveryCallWithoutTheAnswer(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedPaymentGraph, withAudit(NewAuditLog(&buf)))
	ctx := context.Background()

	callTool(t, fs.sess, "impact", map[string]any{"symbol": "updateStatus"})
	callTool(t, fs.sess, "callers", map[string]any{"name": " "}) // rejected: a tool error

	inv, err := fs.srv.NewInvoker(ctx, "rest")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.Call(ctx, "search", json.RawMessage(`{"query":"handleCallback"}`)); err != nil {
		t.Fatal(err)
	}
	_ = inv.Close()

	var events []AuditEvent
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var ev AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("audit line is not JSON: %q: %v", line, err)
		}
		events = append(events, ev)
	}
	if len(events) != 3 {
		t.Fatalf("recorded %d events, want 3:\n%s", len(events), buf.String())
	}

	if events[0].Tool != "impact" {
		t.Errorf("first event names %q, want impact", events[0].Tool)
	}
	if events[0].Transport != "mcp" || events[0].Outcome != "ok" || events[0].ResultBytes == 0 {
		t.Errorf("first event = %+v", events[0])
	}
	// The arguments are recorded as their shape and a hash, never as sent.
	if !hasAuditArg(events[0].ArgShape, "symbol", "string") || events[0].ArgHash == "" {
		t.Errorf("the arguments' shape and hash were not recorded: %+v", events[0])
	}
	if strings.Contains(buf.String(), "updateStatus") {
		t.Errorf("the audit log contains an argument value:\n%s", buf.String())
	}
	if events[1].Outcome != "tool_error" {
		t.Errorf("a rejected call should be recorded as tool_error, got %q", events[1].Outcome)
	}
	if events[2].Transport != "rest" {
		t.Errorf("an invoker call should be attributed to its front end, got %q", events[2].Transport)
	}
	// The answer is repository content and must not be copied into the log.
	if strings.Contains(buf.String(), "public class CallbackController") {
		t.Errorf("the audit log contains source text:\n%s", buf.String())
	}
}

func TestAuditLogRecordsTheSizeOfLargeArguments(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	fs := newFullServer(t, seedChain, withAudit(NewAuditLog(&buf)))
	task := strings.Repeat("payment callback ", 400)
	callTool(t, fs.sess, "context", map[string]any{"task": task})

	var ev AuditEvent
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &ev); err != nil {
		t.Fatalf("audit line is not JSON: %v\n%s", err, buf.String())
	}
	if ev.ArgBytes < int64(len(task)) {
		t.Errorf("arg_bytes = %d, want at least the task's %d bytes", ev.ArgBytes, len(task))
	}
	if !hasAuditArg(ev.ArgShape, "task", "string") {
		t.Errorf("the task argument's shape was not recorded: %+v", ev.ArgShape)
	}
	if buf.Len() > 2048 || strings.Contains(buf.String(), "payment callback") {
		t.Errorf("a large argument was copied into the log (%d bytes):\n%s", buf.Len(), buf.String())
	}
}

// hasAuditArg reports a recorded argument of that name and type.
func hasAuditArg(shape []AuditArg, name, typ string) bool {
	for _, a := range shape {
		if a.Name == name && a.Type == typ {
			return true
		}
	}
	return false
}

func TestNilAuditLogIsSafe(t *testing.T) {
	parallelTest(t)
	var a *AuditLog
	a.Record(AuditEvent{Tool: "x"}) // must not panic
}

// seedTestCaller: target is called from prod.go and from prod_test.go, and
// referenced through the same two call sites.
func seedTestCaller(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	add := func(path string) int64 {
		f := model.File{Path: path, Language: "go", ContentHash: path, ParseStatus: "ok", SizeBytes: 100}
		id, _ := w.AddFile(ctx, &f)
		return id
	}
	lib, prod, tst := add("svc/lib.go"), add("svc/prod.go"), add("svc/prod_test.go")
	sym := func(fileID int64, name string, line int) int64 {
		s := model.Symbol{FileID: fileID, Kind: model.KindFunction, Name: name, FQN: "svc." + name, Exported: true,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	target, caller, testCaller := sym(lib, "Target", 1), sym(prod, "UseTarget", 1), sym(tst, "TestTarget", 1)
	_ = w.Flush(ctx)
	_ = w.Close()
	edge := func(src int64, file string) model.Edge {
		return model.Edge{SrcID: src, DstID: target, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: 2}},
				Source: model.SourceSourceCode, Detail: "same package"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{edge(caller, "svc/prod.go"), edge(testCaller, "svc/prod_test.go")})
}

// TestCallersExcludeTests: exclude_tests drops call sites in test files from
// callers, references and impact, and the answer's count follows.
func TestCallersExcludeTests(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedTestCaller)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"callers", map[string]any{"name": "Target"}},
		{"references", map[string]any{"name": "Target"}},
		{"impact", map[string]any{"symbol": "Target"}},
	} {
		all, _ := answer(t, fs.sess, tc.tool, tc.args)
		if !strings.Contains(all, "prod_test.go") || !strings.Contains(all, "svc/prod.go") {
			t.Fatalf("%s without the flag misses a site:\n%s", tc.tool, all)
		}
		args := map[string]any{"exclude_tests": true}
		for k, v := range tc.args {
			args[k] = v
		}
		got, _ := answer(t, fs.sess, tc.tool, args)
		if strings.Contains(got, "prod_test.go") || !strings.Contains(got, "svc/prod.go") {
			t.Errorf("%s exclude_tests did not drop only the test site:\n%s", tc.tool, got)
		}
		if tc.tool != "impact" && !strings.Contains(firstLine(got), "1 ") {
			t.Errorf("%s summary does not count the remaining site:\n%s", tc.tool, got)
		}
	}
	got, _ := answer(t, fs.sess, "impact", map[string]any{"symbol": "Target", "exclude_tests": true})
	if !strings.Contains(got, "exclude_tests left out") || !strings.Contains(got, "risk score above was computed before that") {
		t.Errorf("impact exclude_tests does not note the left-out callers:\n%s", got)
	}
	bad, _ := answer(t, fs.sess, "impact", map[string]any{"symbol": "Target", "exclude_tests": true, "enumerate": true})
	if !strings.Contains(bad, "invalid_argument") {
		t.Errorf("enumerate with exclude_tests was not refused:\n%s", bad)
	}
}
