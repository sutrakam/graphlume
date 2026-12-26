package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// unprovenFiles hold one call, `go()` on line 3 of sub/main.ts, that reaches
// sub/one.ts or sub/two.ts. Both the root project and sub read all three.
var unprovenFiles = map[string]string{
	"package.json":      `{"name":"root"}`,
	"sub/package.json":  `{"name":"sub"}`,
	"tsconfig.json":     `{}`,
	"sub/tsconfig.json": `{}`,
	"sub/one.ts":        "export function go() {\n}\n",
	"sub/two.ts":        "export function go() {\n}\n",
	"sub/main.ts":       "import { go } from \"./one\";\nexport function run() {\n  go();\n}\n",
}

// provingIndexers is a scip-typescript whose index of a project resolves the
// call to the files named for it, "" being a call it resolves nowhere. A
// project with no entry fails.
type provingIndexers struct {
	*fakeIndexers
	proves map[string]string
}

func (g *provingIndexers) Run(ctx context.Context, c indexer.Command) (indexer.Result, error) {
	if filepath.Base(c.Path) != "scip-typescript" || len(c.Args) == 0 || c.Args[0] != "index" {
		return g.fakeIndexers.Run(ctx, c)
	}
	res := indexer.Result{Argv: c.Argv(), Dir: c.Dir}
	dir, prefix := ".", "sub/"
	if filepath.Base(c.Dir) == "sub" {
		dir, prefix = "sub", ""
	}
	target, ok := g.proves[dir]
	if !ok {
		res.ExitCode, res.Stderr = 1, []byte("the program could not be loaded")
		return res, nil
	}
	occ := func(sym string, roles scippb.SymbolRole, line, from, to int32, enclosing ...int32) *scippb.Occurrence {
		o := &scippb.Occurrence{Symbol: sym, SymbolRoles: int32(roles)}
		o.SetSourceRange(scippb.Range{Start: scippb.Position{Line: line, Character: from}, End: scippb.Position{Line: line, Character: to}})
		if len(enclosing) == 2 {
			o.SetEnclosingSourceRange(scippb.Range{Start: scippb.Position{Line: enclosing[0]}, End: scippb.Position{Line: enclosing[1], Character: 1}})
		}
		return o
	}
	doc := func(file, sym, name string, occs ...*scippb.Occurrence) *scippb.Document {
		return &scippb.Document{RelativePath: prefix + file, Language: "typescript",
			Symbols:     []*scippb.SymbolInformation{{Symbol: sym, Kind: scippb.SymbolInformation_Function, DisplayName: name}},
			Occurrences: occs}
	}
	sym := func(file, name string) string {
		return "scip-typescript npm sub 1.0.0 `" + file + "`/" + name + "()."
	}
	def := func(file string) *scippb.Document {
		return doc(file, sym(file, "go"), "go", occ(sym(file, "go"), scippb.SymbolRole_Definition, 0, 16, 18, 0, 1))
	}
	main := doc("main.ts", sym("main.ts", "run"), "run", occ(sym("main.ts", "run"), scippb.SymbolRole_Definition, 1, 16, 19, 1, 3))
	if target != "" {
		main.Occurrences = append(main.Occurrences, occ(sym(target, "go"), 0, 2, 2, 4))
	}
	raw, err := proto.Marshal(&scippb.Index{
		Metadata:  &scippb.Metadata{ProjectRoot: "file://" + c.Dir, ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "1.2.3"}},
		Documents: []*scippb.Document{def("one.ts"), def("two.ts"), main},
	})
	if err != nil {
		return res, err
	}
	for i, a := range c.Args {
		if a == "--output" && i+1 < len(c.Args) {
			return res, os.WriteFile(c.Args[i+1], raw, 0o600)
		}
	}
	return res, nil
}

// unprovenRepo is a tree with an index the resolver has bound.
type unprovenRepo struct {
	t      *testing.T
	root   string
	reg    *registry.Registry
	db     *store.DB
	runID  int64
	stream bool
}

func newUnprovenRepo(t *testing.T, stream bool) *unprovenRepo {
	t.Helper()
	root := t.TempDir()
	for p, content := range unprovenFiles {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	h := &unprovenRepo{t: t, root: root, stream: stream}
	h.index()
	return h
}

// index makes a new index of the tree, with no compiler edge.
func (h *unprovenRepo) index() {
	h.t.Helper()
	ctx := context.Background()
	path := filepath.Join(h.t.TempDir(), "index.db")
	h.reg, h.runID, _ = indexTree(h.t, h.root, path)
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{RepoRoot: h.root}); err != nil {
		h.t.Fatal(err)
	}
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = db.Close() })
	h.db = db
}

// pass runs every indexer again: the manifests it reads have changed, and no
// source has.
func (h *unprovenRepo) pass(proves map[string]string) CompilerIndexOutcome {
	h.t.Helper()
	h.t.Setenv(SCIPCacheEnv, filepath.Join(h.t.TempDir(), "scip"))
	return h.passKeepingCache(proves)
}

func (h *unprovenRepo) passKeepingCache(proves map[string]string) CompilerIndexOutcome {
	h.t.Helper()
	cfg := autoConfig()
	cfg.IndexerStreamingProof = h.stream
	opts := CompilerIndexOptions{Root: h.root, Config: cfg, Runner: &provingIndexers{
		fakeIndexers: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}, proves: proves}}
	if h.stream {
		opts.BeforeImport = func(context.Context) (int64, func(), error) { return h.runID, func() {}, nil }
	}
	out := RunCompilerIndexers(context.Background(), h.reg, h.runID, opts)
	if out.Err != nil {
		h.t.Fatal(out.Err)
	}
	return out
}

// calls are the edges of the call, as "file confidence source", sorted.
func (h *unprovenRepo) calls() string {
	h.t.Helper()
	var out string
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT COALESCE(group_concat(x, ', '), '') FROM (
		  SELECT f.path || ' ' || e.confidence || ' ' || e.source AS x
		    FROM edges_v e JOIN symbols d ON d.id = e.dst_id JOIN files f ON f.id = d.file_id
		   WHERE e.index_run_id = ? AND e.kind = 'CALLS' AND e.evidence_file = 'sub/main.ts' ORDER BY x)`, h.runID).Scan(&out); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// dump is streamDump with what else the withdrawal touches: columns, the
// claims under upgraded edges, bound targets, and recorded withdrawals.
func (h *unprovenRepo) dump() string {
	h.t.Helper()
	var more string
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT COALESCE(group_concat(x, char(10)), '') FROM (
		  SELECT 'edge+ ' || s.fqn || ' ' || d.fqn || ' ' || e.kind || ' ' || e.evidence_line || ':' || e.evidence_col || ' ' ||
		         COALESCE(e.detail, '') || ' prior ' || e.prior_confidence || '/' || e.prior_source AS x
		    FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols d ON d.id = e.dst_id WHERE e.index_run_id = ?1
		  UNION ALL
		  SELECT 'ref+ ' || f.path || ':' || r.start_line || ':' || r.start_col || ' ' || r.name || ' ' || COALESCE(d.fqn, '-') || ' ' ||
		         r.prior_resolution || ' ' || r.external
		    FROM symbol_references r JOIN files f ON f.id = r.file_id LEFT JOIN symbols d ON d.id = r.resolved_symbol_id WHERE r.index_run_id = ?1
		  UNION ALL
		  SELECT 'withdrawn ' || w.evidence_file || ':' || w.evidence_line || ' ' || d.fqn || ' ' || w.confidence || ' ' || w.reason
		    FROM edge_withdrawals w JOIN symbols d ON d.id = w.dst_id WHERE w.index_run_id = ?1
		  ORDER BY x)`, h.runID).Scan(&more); err != nil {
		h.t.Fatal(err)
	}
	return streamDump(h.t, h.db, h.runID) + "\n" + more
}

// TestAnImportWithdrawsWhatNoIndexProvesNow: a second pass over the same
// sources leaves what a pass over a new index of them leaves.
func TestAnImportWithdrawsWhatNoIndexProvesNow(t *testing.T) {
	const one, two = "sub/one.ts exact compiler", "sub/two.ts exact compiler"
	for _, tc := range []struct {
		name          string
		first, second map[string]string // project: the file its index binds the call to
		before, after string
		withdrawn     bool
	}{
		{"the call moved", map[string]string{".": "one.ts", "sub": "one.ts"}, map[string]string{".": "two.ts", "sub": "two.ts"}, one, two, true},
		{"the call moved back to the resolver's", map[string]string{".": "two.ts", "sub": "two.ts"}, map[string]string{".": "one.ts", "sub": "one.ts"}, two, one, true},
		{"the call is resolved nowhere", map[string]string{".": "two.ts", "sub": "two.ts"}, map[string]string{".": "", "sub": ""}, two, "sub/one.ts high source_code", true},
		{"one index of two proves it", map[string]string{".": "one.ts", "sub": "one.ts"}, map[string]string{".": "", "sub": "one.ts"}, one, one, false},
		{"two indexes prove different calls", map[string]string{".": "one.ts", "sub": "one.ts"}, map[string]string{".": "one.ts", "sub": "two.ts"}, one, one + ", " + two, false},
		{"nothing changed", map[string]string{".": "one.ts", "sub": "one.ts"}, map[string]string{".": "one.ts", "sub": "one.ts"}, one, one, false},
	} {
		for _, stream := range []bool{false, true} {
			name := tc.name
			if stream {
				name += ", streamed"
			}
			t.Run(name, func(t *testing.T) {
				h := newUnprovenRepo(t, stream)
				h.pass(tc.first)
				if got := h.calls(); got != tc.before {
					t.Fatalf("after the first pass: %s, want %s", got, tc.before)
				}
				out := h.pass(tc.second)
				if got := h.calls(); got != tc.after {
					t.Errorf("after the second pass: %s, want %s", got, tc.after)
				}
				if (out.Unproven > 0) != tc.withdrawn || out.Held != 0 {
					t.Errorf("withdrew %d and held %d edges, want some withdrawn: %v", out.Unproven, out.Held, tc.withdrawn)
				}
				got := h.dump()
				h.index()
				h.pass(tc.second)
				if want := h.dump(); got != want {
					t.Errorf("not what a new index holds\ngot:\n%s\nwant:\n%s", got, want)
				}
			})
		}
	}
}

// TestAnImportHoldsWhatItCannotJudge: when an index that could have proved the
// edge is missing from the pass, or the file is not the one indexed, the edge
// stays, and the next pass that can judge it does.
func TestAnImportHoldsWhatItCannotJudge(t *testing.T) {
	const one, two = "sub/one.ts exact compiler", "sub/two.ts exact compiler"
	first := map[string]string{".": "one.ts", "sub": "one.ts"}
	moved := map[string]string{".": "two.ts", "sub": "two.ts"}
	for _, stream := range []bool{false, true} {
		name := "batch"
		if stream {
			name = "streamed"
		}
		t.Run(name+", an indexer failed", func(t *testing.T) {
			h := newUnprovenRepo(t, stream)
			h.pass(first)
			out := h.pass(map[string]string{".": "two.ts"})
			if got := h.calls(); got != one+", "+two || out.Held == 0 || out.Unproven != 0 {
				t.Fatalf("calls %s, held %d, withdrew %d: want the edge the failed index may prove kept", got, out.Held, out.Unproven)
			}
			// The failed one is still failing and nothing is new: held again,
			// not taken for done.
			if out := h.passKeepingCache(map[string]string{".": "two.ts"}); out.Held == 0 {
				t.Errorf("a pass that held edges was recorded as complete: %+v", out.Steps)
			}
			h.passKeepingCache(moved)
			if got := h.calls(); got != two {
				t.Errorf("once it ran: %s, want %s", got, two)
			}
		})
		t.Run(name+", the file was edited since", func(t *testing.T) {
			h := newUnprovenRepo(t, stream)
			h.pass(first)
			p := filepath.Join(h.root, "sub", "main.ts")
			if err := os.WriteFile(p, []byte("// edited\n"+unprovenFiles["sub/main.ts"]), 0o600); err != nil {
				t.Fatal(err)
			}
			out := h.pass(moved)
			if got := h.calls(); !strings.Contains(got, one) || out.Held == 0 {
				t.Errorf("calls %s, held %d: an index of another version of the file judged the edge", got, out.Held)
			}
		})
	}
}

// TestAnImportLeavesOtherCompilersEdges: the Go type check and a language
// server are not answered for by an index.
func TestAnImportLeavesOtherCompilersEdges(t *testing.T) {
	ctx := context.Background()
	for _, detail := range []string{registry.GoTypesDetail, "lsp: tsserver"} {
		h := newUnprovenRepo(t, false)
		h.pass(map[string]string{".": "one.ts", "sub": "one.ts"})
		if _, err := h.db.ExecContext(ctx, `UPDATE edges SET detail = ? WHERE source_id = 1`, detail); err != nil {
			t.Fatal(err)
		}
		h.pass(map[string]string{".": "two.ts", "sub": "two.ts"})
		if got := h.calls(); !strings.Contains(got, "sub/one.ts exact compiler") {
			t.Errorf("%s: its edge was withdrawn: %s", detail, got)
		}
	}
}
