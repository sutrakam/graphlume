package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	afs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The bridge tests below start a real process for the language server: this
// test binary, re-run with fakeServerEnv set, answering every definition
// request with the locations in fakeDefEnv. A server gets childenv's
// environment, which never carries GRAPHLUME_* variables, so the wrapper
// script sets both itself, the answer read from fakeDefFile.
const (
	fakeServerEnv = "GRAPHLUME_TEST_FAKE_LSP"
	fakeDefEnv    = "GRAPHLUME_TEST_FAKE_LSP_DEF"
)

// fakeDefFile is where answer writes what the fake server answers. The tests
// that use it set PATH with t.Setenv, so none runs in parallel.
var fakeDefFile string

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) == "1" {
		serveFakeLSP(os.Stdin, os.Stdout, os.Getenv(fakeDefEnv))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func serveFakeLSP(r io.Reader, w io.Writer, def string) {
	if def == "" {
		def = "null"
	}
	br := bufio.NewReader(r)
	reply := func(id json.RawMessage, result string) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": json.RawMessage(result)})
		_ = WriteMessage(w, b)
	}
	for {
		msg, err := ReadMessage(br)
		if err != nil {
			return
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		var method string
		_ = json.Unmarshal(m["method"], &method)
		switch method {
		case "initialize":
			reply(m["id"], `{"capabilities":{"definitionProvider":true}}`)
		case "textDocument/definition":
			reply(m["id"], def)
		case "shutdown":
			reply(m["id"], "null")
		case "exit":
			return
		}
	}
}

// installServers puts one executable per binary name on an otherwise empty
// PATH. A name mapped to "" is the fake server; any other value is a file the
// script creates when it is run, proving it ran.
func installServers(t *testing.T, servers map[string]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake servers are shell scripts")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fakeDefFile = filepath.Join(t.TempDir(), "answer.json")
	for name, marker := range servers {
		// PATH holds only these scripts, so the answer is read with the
		// shell's own read rather than cat.
		body := "#!/bin/sh\nD=\n[ -f '" + fakeDefFile + "' ] && IFS= read -r D < '" + fakeDefFile + "'\n" +
			fakeServerEnv + "=1 " + fakeDefEnv + "=\"$D\" exec '" + exe + "'\n"
		if marker != "" {
			body = "#!/bin/sh\n: > '" + marker + "'\nexit 1\n"
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil { //nolint:gosec // an executable test fixture
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir()) // no ~/.graphlume/bin
}

type fxFile struct{ path, lang, text string }

type fxSym struct {
	file, name     string
	sl, sc, el, ec int
}

type bridgeFixture struct {
	files []fxFile
	syms  []fxSym
	// edge, when set, is a heuristic call edge src -> dst at file:line:col.
	edge *struct {
		src, dst, file string
		line, col      int
	}
	// ref, when set, is an unresolved call of name at file:line:col.
	ref *struct {
		file, name string
		line, col  int
	}
	// otherRefs are further unresolved calls, as ref.
	otherRefs []fxRef
}

type fxRef struct {
	file, name string
	line, col  int
}

// build writes the files under a new root and indexes them as one run.
func (fx bridgeFixture) build(t *testing.T) (reg *registry.Registry, runID int64, root string, ids map[string]int64) {
	t.Helper()
	ctx := context.Background()
	reg, cleanup := setupTestRegistry(t)
	t.Cleanup(cleanup)
	root = t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	run, err := reg.BeginRun(ctx, "auto", "rev1")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fileIDs := map[string]int64{}
	for _, f := range fx.files {
		abs := filepath.Join(root, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(f.text), 0o600); err != nil {
			t.Fatal(err)
		}
		id, err := w.AddFile(ctx, &model.File{Path: f.path, Language: f.lang, ContentHash: afs.HashBytes([]byte(f.text)),
			SizeBytes: int64(len(f.text)), ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		fileIDs[f.path] = id
	}
	ids = map[string]int64{}
	for _, s := range fx.syms {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fileIDs[s.file], Kind: model.KindFunction, Name: s.name,
			FQN: s.file + "#" + s.name, Range: model.Range{Start: model.Position{Line: s.sl, Col: s.sc}, End: model.Position{Line: s.el, Col: s.ec}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		ids[s.name] = id
	}
	if e := fx.edge; e != nil {
		if _, err := w.AddEdge(ctx, &model.Edge{SrcID: ids[e.src], DstID: ids[e.dst], Kind: model.EdgeCalls,
			Confidence: model.ConfidenceLow, Evidence: model.Evidence{FilePath: e.file,
				Range: model.Range{Start: model.Position{Line: e.line, Col: e.col}}, Source: model.SourceSourceCode}}); err != nil {
			t.Fatal(err)
		}
	}
	if r := fx.ref; r != nil {
		if err := w.AddReference(ctx, fileIDs[r.file], registry.Reference{Name: r.name, Kind: "call", Line: r.line, Col: r.col}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range fx.otherRefs {
		if err := w.AddReference(ctx, fileIDs[r.file], registry.Reference{Name: r.name, Kind: "call", Line: r.line, Col: r.col}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if fx.ref != nil || len(fx.otherRefs) > 0 {
		var outcomes []registry.RefOutcome
		if err := reg.EachFileWithRefs(ctx, run.ID, func(fr registry.FileRefs) error {
			for _, r := range fr.Refs {
				outcomes = append(outcomes, registry.RefOutcome{RefID: r.ID, Resolution: registry.ResolutionUnresolved})
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(outcomes) == 0 {
			t.Fatal("the fixture's reference was not stored")
		}
		if err := reg.MarkResolutions(ctx, outcomes); err != nil {
			t.Fatal(err)
		}
	}
	return reg, run.ID, root, ids
}

// answer sets what the fake server answers: one location in file at the
// given 0-based range.
func answer(t *testing.T, root, file string, sl, sc, el, ec int) {
	t.Helper()
	loc := Location{URI: FilePathToURI(filepath.Join(root, filepath.FromSlash(file))),
		Range: Range{Start: Position{Line: sl, Character: sc}, End: Position{Line: el, Character: ec}}}
	b, err := json.Marshal([]Location{loc})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeDefFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func edgeBetween(t *testing.T, reg *registry.Registry, runID, src, dst int64) model.Edge {
	t.Helper()
	edges, err := reg.Edges(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range edges {
		if e.SrcID == src && e.DstID == dst {
			return e
		}
	}
	t.Fatalf("no edge %d -> %d among %+v", src, dst, edges)
	return model.Edge{}
}

func stepFor(t *testing.T, out BridgeOutcome, lang string) BridgeStep {
	t.Helper()
	if out.Err != nil {
		t.Fatalf("bridge: %v", out.Err)
	}
	for _, s := range out.Steps {
		if s.Language == lang {
			return s
		}
	}
	t.Fatalf("no %s step in %+v", lang, out.Steps)
	return BridgeStep{}
}

// cppFixture: main (main.cpp 1-5) calls compute (lib.cpp 3-5) on line 3,
// where the heuristic resolver bound the call to other (lib.cpp 1).
func cppFixture(withEdge, withRef bool) bridgeFixture {
	fx := bridgeFixture{
		files: []fxFile{
			{"src/main.cpp", "cpp", "int main() {\n  int x = 0;\n  compute();\n  return x;\n}\n"},
			{"src/lib.cpp", "cpp", "int other() { return 0; }\n\nint compute() {\n  return 1;\n}\n"},
		},
		syms: []fxSym{
			{"src/main.cpp", "main", 1, 0, 5, 1},
			{"src/lib.cpp", "other", 1, 0, 1, 25},
			{"src/lib.cpp", "compute", 3, 0, 5, 1},
		},
	}
	if withEdge {
		fx.edge = &struct {
			src, dst, file string
			line, col      int
		}{"main", "other", "src/main.cpp", 3, 2}
	}
	if withRef {
		fx.ref = &struct {
			file, name string
			line, col  int
		}{"src/main.cpp", "compute", 3, 2}
	}
	return fx
}

// A server's answer whose location spells the target's name on the line the
// target starts is the compiler's proof: the edge is exact, from the
// compiler, whatever engine.edge_correctness says.
func TestLSPBridgeKeepsADirectCompilerAnswerExact(t *testing.T) {
	for _, on := range []bool{false, true} {
		restore := engine.SwapEdgeCorrectness(on)
		installServers(t, map[string]string{"clangd": ""})
		reg, runID, root, ids := cppFixture(true, false).build(t)
		answer(t, root, "src/lib.cpp", 2, 4, 2, 11) // "compute" on line 3
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, "cpp"); !s.Ran || s.Resolved != 1 {
			t.Fatalf("edge_correctness %v: step %+v", on, s)
		}
		e := edgeBetween(t, reg, runID, ids["main"], ids["compute"])
		if e.Confidence != model.ConfidenceExact || e.Evidence.Source != model.SourceCompiler {
			t.Errorf("edge_correctness %v: %s from %s, want exact from the compiler", on, e.Confidence, e.Evidence.Source)
		}
		restore()
	}
}

// A location mapped onto a stored definition by its line alone, or by the
// definition whose span holds it, is a guess about which definition the
// server meant: never exact, even with engine.edge_correctness off.
func TestLSPBridgeNeverStoresAMappedTargetAsExact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	for _, tc := range []struct {
		name           string
		sl, sc, el, ec int
	}{
		{"line only", 2, 0, 2, 3},      // "int" on compute's line: not its name
		{"enclosing span", 3, 2, 4, 1}, // a range inside compute's body
	} {
		installServers(t, map[string]string{"clangd": ""})
		reg, runID, root, ids := cppFixture(true, false).build(t)
		answer(t, root, "src/lib.cpp", tc.sl, tc.sc, tc.el, tc.ec)
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, "cpp"); s.Resolved != 1 || s.Mapped != 1 {
			t.Errorf("%s: step %+v, want one resolved, one mapped", tc.name, s)
		}
		if e := edgeBetween(t, reg, runID, ids["main"], ids["compute"]); e.Confidence != model.ConfidenceHigh {
			t.Errorf("%s: %s from %s, want high", tc.name, e.Confidence, e.Evidence.Source)
		}
	}
}

// An unresolved reference names no caller: the bridge finds it by the
// definition enclosing the call, a mapping, so the edge is not exact however
// directly the target matched (the SCIP importer grades a source found that
// way the same).
func TestLSPBridgeGradesAnEnclosingMappedSourceAsMapped(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	installServers(t, map[string]string{"clangd": ""})
	reg, runID, root, ids := cppFixture(false, true).build(t)
	answer(t, root, "src/lib.cpp", 2, 4, 2, 11)
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
	if s := stepFor(t, out, "cpp"); s.Resolved != 1 {
		t.Fatalf("step %+v", s)
	}
	if e := edgeBetween(t, reg, runID, ids["main"], ids["compute"]); e.Confidence != model.ConfidenceHigh {
		t.Errorf("%s from %s, want high", e.Confidence, e.Evidence.Source)
	}
}

// Ruby and PHP servers, and tsserver on plain JavaScript, answer from names
// and inferred types, not a type checker's proof: high at best, inferred.
func TestLSPBridgeCapsInferenceServersAtHigh(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	for _, tc := range []struct {
		binary, lang, step, ext string
		def                     string // line 1 of the callee's file
		col                     int    // where the callee's name starts on it
		want                    model.Confidence
		wantSource              model.SourceType
	}{
		{"ruby-lsp", "ruby", "ruby", "rb", "def greet", 4, model.ConfidenceHigh, model.SourceInferred},
		{"solargraph", "ruby", "ruby", "rb", "def greet", 4, model.ConfidenceHigh, model.SourceInferred},
		{"phpactor", "php", "php", "php", "function greet() {", 9, model.ConfidenceHigh, model.SourceInferred},
		{"intelephense", "php", "php", "php", "function greet() {", 9, model.ConfidenceHigh, model.SourceInferred},
		{"typescript-language-server", "javascript", "typescript", "js", "function greet() {", 9, model.ConfidenceHigh, model.SourceInferred},
		{"typescript-language-server", "jsx", "typescript", "jsx", "function greet() {", 9, model.ConfidenceHigh, model.SourceInferred},
		// Checked TypeScript is the compiler's answer.
		{"typescript-language-server", "typescript", "typescript", "ts", "function greet() {", 9, model.ConfidenceExact, model.SourceCompiler},
	} {
		installServers(t, map[string]string{tc.binary: ""})
		fx := bridgeFixture{
			files: []fxFile{
				{"app." + tc.ext, tc.lang, "run\n  greet\nend\n"},
				{"lib." + tc.ext, tc.lang, tc.def + "\n  1\nend\n"},
			},
			syms: []fxSym{{"app." + tc.ext, "run", 1, 0, 3, 3}, {"lib." + tc.ext, "greet", 1, 0, 3, 3}},
			edge: &struct {
				src, dst, file string
				line, col      int
			}{"run", "greet", "app." + tc.ext, 2, 2},
		}
		reg, runID, root, ids := fx.build(t)
		answer(t, root, "lib."+tc.ext, 0, tc.col, 0, tc.col+len("greet"))
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
		if s := stepFor(t, out, tc.step); !s.Ran || s.Server != tc.binary || s.Resolved != 1 {
			t.Errorf("%s on %s: step %+v", tc.binary, tc.ext, s)
			continue
		}
		if e := edgeBetween(t, reg, runID, ids["run"], ids["greet"]); e.Confidence != tc.want || e.Evidence.Source != tc.wantSource {
			t.Errorf("%s on %s: %s from %s, want %s from %s", tc.binary, tc.ext, e.Confidence, e.Evidence.Source, tc.want, tc.wantSource)
		}
	}
}

// ruby-lsp and solargraph load the project's Gemfile through Bundler, and
// phpactor includes the project's Composer autoloader: each runs code the
// repository chooses, so none starts without --allow-repo-build.
func TestLSPBridgeNeedsRepoBuildConsentForRubyAndPHPServers(t *testing.T) {
	for _, tc := range []struct{ binary, lang, ext string }{
		{"ruby-lsp", "ruby", "rb"},
		{"solargraph", "ruby", "rb"},
		{"phpactor", "php", "php"},
	} {
		marker := filepath.Join(t.TempDir(), "ran")
		installServers(t, map[string]string{tc.binary: marker})
		fx := bridgeFixture{files: []fxFile{{"app." + tc.ext, tc.lang, "x\n"}}}
		reg, runID, root, _ := fx.build(t)
		out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root})
		s := stepFor(t, out, tc.lang)
		if s.Ran || s.SkippedReason != "requires --allow-repo-build" {
			t.Errorf("%s: step %+v, want skipped for --allow-repo-build", tc.binary, s)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("%s was started without --allow-repo-build", tc.binary)
		}
	}
}

// intelephense parses PHP without running any of it, so it needs no consent.
func TestLSPBridgeRunsIntelephenseWithoutRepoBuildConsent(t *testing.T) {
	installServers(t, map[string]string{"intelephense": ""})
	fx := bridgeFixture{files: []fxFile{{"app.php", "php", "x\n"}}}
	reg, runID, root, _ := fx.build(t)
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root})
	if s := stepFor(t, out, "php"); !s.Ran || s.Server != "intelephense" {
		t.Errorf("step %+v, want intelephense run", s)
	}
}

// With phpactor needing consent it has not got, the bridge uses intelephense
// when that is installed too, rather than nothing.
func TestLSPBridgeFallsBackToAServerThatNeedsNoConsent(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	installServers(t, map[string]string{"phpactor": marker, "intelephense": ""})
	fx := bridgeFixture{files: []fxFile{{"app.php", "php", "x\n"}}}
	reg, runID, root, _ := fx.build(t)
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root})
	if s := stepFor(t, out, "php"); !s.Ran || s.Server != "intelephense" {
		t.Errorf("step %+v, want intelephense run", s)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("phpactor was started without --allow-repo-build")
	}
}

// allow_repo_build: false beats --allow-repo-build inside the bridge too, so
// a caller that skipped the command-line clamp still starts no such server.
func TestLSPBridgeObeysARestrictionAgainstRepoBuilds(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	installServers(t, map[string]string{"clangd": marker, "ruby-lsp": marker})
	fx := bridgeFixture{files: []fxFile{{"main.cpp", "cpp", "x\n"}, {"app.rb", "ruby", "x\n"}}}
	reg, runID, root, _ := fx.build(t)
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true,
		Restrictions: security.Restrictions{RepoBuildForbiddenBy: "OS policy /etc/graphlume/policy.yaml"}})
	for _, lang := range []string{"cpp", "ruby"} {
		s := stepFor(t, out, lang)
		if s.Ran || !strings.Contains(s.SkippedReason, security.KeyAllowRepoBuild) {
			t.Errorf("%s: step %+v, want skipped naming %s", lang, s, security.KeyAllowRepoBuild)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a server that runs repository code started under allow_repo_build: false")
	}
}
