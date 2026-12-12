package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// streamProjects are the two TypeScript projects of the streaming tests: the
// repository root and one nested project. Each has a.ts, where caller (lines
// 4-6) calls hello (lines 1-2) on line 5.
var streamProjects = []string{".", "sub"}

const streamSource = "function hello() {\n}\n\nfunction caller() {\n  hello()\n}\n"

// streamRepo writes the two projects and a committed index of them: the
// definitions, and the call the parser recorded on line 5 of each file.
func streamRepo(t *testing.T) (string, *registry.Registry, int64, *store.DB) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range streamProjects {
		d := filepath.Join(root, dir)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string]string{
			"package.json": `{"name":"proj"}`, "a.ts": streamSource,
		} {
			if err := os.WriteFile(filepath.Join(d, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range streamProjects {
		path := filepath.ToSlash(filepath.Join(dir, "a.ts"))
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "typescript", ContentHash: "v1-" + path})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []struct {
			name       string
			start, end int
		}{{"hello", 1, 2}, {"caller", 4, 6}} {
			if _, err := w.AddSymbol(ctx, &model.Symbol{
				FileID: fid, Kind: model.KindFunction, Name: s.name, FQN: path + ":" + s.name,
				Range:      model.Range{Start: model.Position{Line: s.start}, End: model.Position{Line: s.end}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.AddReference(ctx, fid, registry.Reference{
			Name: "hello", Kind: "reference.call", Line: 5, Col: 3, ArgCount: 0,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return root, reg, run.ID, db
}

// gatedIndexers is fakeIndexers whose scip-typescript writes the index of
// streamSource (both definitions and the call), after gate lets it.
type gatedIndexers struct {
	*fakeIndexers
	gate func(dir string)
}

func (g *gatedIndexers) Run(ctx context.Context, c indexer.Command) (indexer.Result, error) {
	if filepath.Base(c.Path) != "scip-typescript" || len(c.Args) == 0 || c.Args[0] != "index" {
		return g.fakeIndexers.Run(ctx, c)
	}
	if g.gate != nil {
		g.gate(c.Dir)
	}
	out := ""
	for i, a := range c.Args {
		if a == "--output" && i+1 < len(c.Args) {
			out = c.Args[i+1]
		}
	}
	occ := func(sym string, roles scippb.SymbolRole, line, from, to int32, enclosing ...int32) *scippb.Occurrence {
		o := &scippb.Occurrence{Symbol: sym, SymbolRoles: int32(roles)}
		o.SetSourceRange(scippb.Range{Start: scippb.Position{Line: line, Character: from}, End: scippb.Position{Line: line, Character: to}})
		if len(enclosing) == 2 {
			o.SetEnclosingSourceRange(scippb.Range{Start: scippb.Position{Line: enclosing[0]}, End: scippb.Position{Line: enclosing[1], Character: 1}})
		}
		return o
	}
	const hello, caller = "scip-typescript npm proj 1.0.0 `a.ts`/hello().", "scip-typescript npm proj 1.0.0 `a.ts`/caller()."
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{
			ProjectRoot: "file://" + c.Dir,
			ToolInfo:    &scippb.ToolInfo{Name: "scip-typescript", Version: "1.2.3"},
		},
		Documents: []*scippb.Document{{
			RelativePath: "a.ts", Language: "typescript",
			PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
			Symbols: []*scippb.SymbolInformation{
				{Symbol: hello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
				{Symbol: caller, Kind: scippb.SymbolInformation_Function, DisplayName: "caller"},
			},
			Occurrences: []*scippb.Occurrence{
				occ(hello, scippb.SymbolRole_Definition, 0, 9, 14, 0, 1),
				occ(caller, scippb.SymbolRole_Definition, 3, 9, 15, 3, 5),
				occ(hello, 0, 4, 2, 7),
			},
		}},
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		return indexer.Result{}, err
	}
	res := indexer.Result{Argv: c.Argv(), Dir: c.Dir, Stdout: []byte("scip-typescript 1.2.3\n")}
	return res, os.WriteFile(out, raw, 0o600)
}

// phases records the import phases RunCompilerIndexers names.
type phases struct {
	mu   sync.Mutex
	seen []string
}

func (p *phases) add(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, what)
}

func (p *phases) imports() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, s := range p.seen {
		if strings.HasPrefix(s, "Importing ") {
			out = append(out, s)
		}
	}
	return out
}

// waitOrNote waits for ch; a wait that would never end is reported, not hung.
func waitOrNote(ch <-chan struct{}, missed *bool, mu *sync.Mutex) {
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		mu.Lock()
		*missed = true
		mu.Unlock()
	}
}

// TestCompilerIndexImportsWhileOtherIndexersRun: the first project's index is
// imported as soon as its indexer has exited, while the second project's
// indexer is still running, not after the last indexer exits.
func TestCompilerIndexImportsWhileOtherIndexersRun(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := streamRepo(t)

	firstImport := make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	runs, missed := 0, false
	fake := &gatedIndexers{
		fakeIndexers: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}},
		gate: func(string) {
			mu.Lock()
			runs++
			second := runs == 2
			mu.Unlock()
			if second {
				// The second indexer does not exit until the first index
				// has started importing.
				waitOrNote(firstImport, &missed, &mu)
			}
		},
	}
	var ph phases
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{
		Root: root, Config: autoConfig(), Runner: fake,
		OnPhase: func(what string) {
			ph.add(what)
			if strings.HasPrefix(what, "Importing ") {
				once.Do(func() { close(firstImport) })
			}
		},
	})
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if len(out.Steps) != 2 || out.Imported() != 2 {
		t.Fatalf("steps %+v, imported %d, want both projects imported", out.Steps, out.Imported())
	}
	if missed {
		t.Fatal("no index was imported while the second indexer ran: imports waited for the last indexer")
	}
	got := ph.imports()
	want := []string{
		fmt.Sprintf("Importing scip-typescript's index of %s (1 of 2)", dirLabelOf(out.Steps[0].Dir)),
		fmt.Sprintf("Importing scip-typescript's index of %s (2 of 2)", dirLabelOf(out.Steps[1].Dir)),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("import phases:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// runOutOfOrder runs both projects two at a time, the first project's indexer
// exiting only after the second's has, with or without BeforeImport (which
// keeps every import until the last indexer has exited).
func runOutOfOrder(t *testing.T, beforeImport bool) (CompilerIndexOutcome, []string, *store.DB, int64) {
	t.Helper()
	ctx := context.Background()
	root, reg, runID, db := streamRepo(t)

	secondDone := make(chan struct{})
	var mu sync.Mutex
	missed := false
	fake := &gatedIndexers{
		fakeIndexers: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}},
		gate: func(dir string) {
			if filepath.Base(dir) != "sub" {
				waitOrNote(secondDone, &missed, &mu)
			}
		},
	}
	cfg := autoConfig()
	cfg.IndexerMaxParallel = 2
	var ph phases
	opts := CompilerIndexOptions{
		Root: root, Config: cfg, Runner: fake,
		OnStepDone: func(step indexer.Step, _, _ int, _ time.Duration, _ bool, _ error) {
			if step.Project.Dir == "sub" {
				close(secondDone)
			}
		},
		OnPhase: ph.add,
	}
	if beforeImport {
		opts.BeforeImport = func(context.Context) (int64, func(), error) { return runID, func() {}, nil }
	}
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	if missed {
		t.Fatal("the root project's indexer was not let exit after the nested one")
	}
	if out.Imported() != 2 {
		t.Fatalf("imported %d of 2: %+v", out.Imported(), out.Steps)
	}
	return out, ph.imports(), db, runID
}

// TestCompilerIndexImportsInPlanOrder: the nested project's indexer exits
// first, and its index is still imported second, after the root project's:
// the order of the imports is the plan's, never the order the indexers end.
func TestCompilerIndexImportsInPlanOrder(t *testing.T) {
	out, got, _, _ := runOutOfOrder(t, false)
	if out.Steps[0].Dir != "." || out.Steps[1].Dir != "sub" {
		t.Fatalf("plan order is %q, %q; the test expects the root first", out.Steps[0].Dir, out.Steps[1].Dir)
	}
	want := []string{
		"Importing scip-typescript's index of the repository root (1 of 2)",
		"Importing scip-typescript's index of sub (2 of 2)",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("import phases:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestCompilerIndexStreamingWritesTheSameGraph: importing as the indexers
// exit writes, row for row and id for id, the graph that importing after the
// last one does.
func TestCompilerIndexStreamingWritesTheSameGraph(t *testing.T) {
	streamed, _, sdb, srun := runOutOfOrder(t, false)
	waited, _, wdb, wrun := runOutOfOrder(t, true)

	dump := func(db *store.DB, runID int64) string {
		t.Helper()
		var b strings.Builder
		for _, q := range []string{
			`SELECT id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col,
			        source, COALESCE(detail, ''), prior_confidence, prior_source
			   FROM edges_v WHERE index_run_id = ? ORDER BY id`,
			`SELECT id, file_id, name, start_line, start_col, resolution, resolution_source,
			        prior_resolution, COALESCE(resolved_symbol_id, 0)
			   FROM symbol_references WHERE index_run_id = ? ORDER BY id`,
			`SELECT id, file_id, name, kind, start_line FROM symbols WHERE index_run_id = ? ORDER BY id`,
		} {
			rows, err := db.QueryContext(context.Background(), q, runID)
			if err != nil {
				t.Fatal(err)
			}
			cols, _ := rows.Columns()
			for rows.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					t.Fatal(err)
				}
				fmt.Fprintln(&b, vals...)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			b.WriteString("--\n")
		}
		return b.String()
	}
	s, w := dump(sdb, srun), dump(wdb, wrun)
	for i, st := range streamed.Steps {
		if st.Import.Promote.Promoted != 1 || st.Import.Resolutions.Bound != 1 {
			t.Fatalf("step %d proved no call and settled no reference; the comparison proves nothing: %+v", i, st.Import)
		}
	}
	if s != w {
		t.Errorf("streamed imports wrote another graph.\nstreamed:\n%s\nafter the last indexer:\n%s", s, w)
	}
	for i := range streamed.Steps {
		a, b := streamed.Steps[i].Import, waited.Steps[i].Import
		// The one difference allowed: each test repository has its own root.
		a.Ingest.ProjectRoot, b.Ingest.ProjectRoot = "", ""
		if fmt.Sprintf("%+v", a) != fmt.Sprintf("%+v", b) {
			t.Errorf("step %d imported differently:\nstreamed %+v\nwaited   %+v", i, a, b)
		}
	}
}
