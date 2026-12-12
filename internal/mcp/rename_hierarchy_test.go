package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// hierFixture is one source file and the symbols declared in it.
type hierFile struct {
	path, lang, src string
	syms            []hierSym
}

type hierSym struct {
	key, name string
	kind      model.EntityKind
	from, to  int
}

type hierEdge struct {
	src, dst string
	conf     model.Confidence
}

// seedHierarchy writes the files under root and indexes their symbols and
// the given hierarchy edges.
func seedHierarchy(t *testing.T, root string, files []hierFile, edges []hierEdge) func(context.Context, *registry.Registry, int64) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(root, f.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		defer w.Close()
		ids := map[string]int64{}
		for _, f := range files {
			ff := model.File{Path: f.path, Language: f.lang, ContentHash: "h" + f.path, ParseStatus: "ok"}
			fid, _ := w.AddFile(ctx, &ff)
			for _, s := range f.syms {
				sym := model.Symbol{
					FileID: fid, Kind: s.kind, Name: s.name, FQN: s.key, Exported: true,
					Range:      model.Range{Start: model.Position{Line: s.from}, End: model.Position{Line: s.to}},
					Confidence: model.ConfidenceExact, Source: model.SourceCompiler,
				}
				id, serr := w.AddSymbol(ctx, &sym)
				if serr != nil {
					panic(serr)
				}
				ids[s.key] = id
			}
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		var es []model.Edge
		for _, e := range edges {
			var path string
			var line int
			for _, f := range files {
				for _, s := range f.syms {
					if s.key == e.src {
						path, line = f.path, s.from
					}
				}
			}
			es = append(es, model.Edge{
				SrcID: ids[e.src], DstID: ids[e.dst], Kind: model.EdgeImplements, Confidence: e.conf,
				Evidence: model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: line}}, Source: model.SourceCompiler},
			})
		}
		if _, err := reg.AddResolvedEdges(ctx, runID, es); err != nil {
			panic(err)
		}
	}
}

type planSites struct {
	RenamePlan *RenamePlan `json:"rename_plan"`
}

func renamePlanFor(t *testing.T, root string, seed func(context.Context, *registry.Registry, int64), args map[string]any) *RenamePlan {
	t.Helper()
	sess := newGraphTestServerAt(t, root, seed)
	res := callTool(t, sess, "rename", args)
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var resp planSites
	if err := json.Unmarshal(raw, &resp); err != nil || resp.RenamePlan == nil {
		t.Fatalf("no rename_plan in %s (%v)", raw, err)
	}
	return resp.RenamePlan
}

func hasSite(p *RenamePlan, path string, line int) bool {
	all := append(append([]RenameEdit{}, p.Apply...), p.Review...)
	if p.Definition != nil {
		all = append(all, *p.Definition)
	}
	for _, e := range all {
		if e.Path == path && e.Line == line {
			return true
		}
	}
	return false
}

func TestRenameInterfaceMethodIncludesImplementations(t *testing.T) {
	t.Run("go", func(t *testing.T) {
		root := t.TempDir()
		files := []hierFile{
			{path: "go.mod", lang: "text", src: "module hier\n\ngo 1.21\n"},
			{path: "iface.go", lang: "go", src: "package hier\n\ntype Runner interface {\n\tRun() error\n}\n", syms: []hierSym{
				{"Runner", "Runner", model.KindInterface, 3, 5},
				{"Runner.Run", "Run", model.KindMethod, 4, 4},
			}},
			{path: "impl.go", lang: "go", src: "package hier\n\ntype A struct{}\n\nfunc (A) Run() error { return nil }\n\ntype B struct{}\n\nfunc (B) Run() error { return nil }\n\nvar _ Runner = A{}\nvar _ Runner = B{}\n", syms: []hierSym{
				{"A.Run", "Run", model.KindMethod, 5, 5},
				{"B.Run", "Run", model.KindMethod, 9, 9},
			}},
		}
		edges := []hierEdge{
			{"A.Run", "Runner.Run", model.ConfidenceExact},
			{"B.Run", "Runner.Run", model.ConfidenceExact},
		}
		p := renamePlanFor(t, root, seedHierarchy(t, root, files, edges),
			map[string]any{"name": "Run", "new_name": "Exec", "path": "impl.go", "line": 5})
		if !hasSite(p, "iface.go", 4) || !hasSite(p, "impl.go", 9) {
			t.Fatalf("plan lacks the interface declaration or the sibling implementation: %+v", p)
		}
		// Apply the plan: the proven sites and the definition.
		sites := append(append([]RenameEdit{}, p.Apply...), *p.Definition)
		for _, e := range sites {
			fp := filepath.Join(root, e.Path)
			b, _ := os.ReadFile(fp)
			lines := strings.Split(string(b), "\n")
			lines[e.Line-1] = strings.Replace(lines[e.Line-1], "Run", "Exec", 1)
			if err := os.WriteFile(fp, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("go", "build", "./...")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the applied plan does not compile: %v\n%s", err, out)
		}
	})

	for _, lang := range []struct{ name, ext, iface, a, b string }{
		{"typescript", "ts", "interface Runner {\n  run(): void;\n}\n", "class A implements Runner {\n  run(): void {}\n}\n", "class B implements Runner {\n  run(): void {}\n}\n"},
		{"java", "java", "interface Runner {\n  void run();\n}\n", "class A implements Runner {\n  public void run() {}\n}\n", "class B implements Runner {\n  public void run() {}\n}\n"},
	} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			ip, ap, bp := "Runner."+lang.ext, "A."+lang.ext, "B."+lang.ext
			files := []hierFile{
				{path: ip, lang: lang.name, src: lang.iface, syms: []hierSym{
					{"Runner", "Runner", model.KindInterface, 1, 3},
					{"Runner.run", "run", model.KindMethod, 2, 2},
				}},
				{path: ap, lang: lang.name, src: lang.a, syms: []hierSym{
					{"A", "A", model.KindClass, 1, 3},
					{"A.run", "run", model.KindMethod, 2, 2},
				}},
				{path: bp, lang: lang.name, src: lang.b, syms: []hierSym{
					{"B", "B", model.KindClass, 1, 3},
					{"B.run", "run", model.KindMethod, 2, 2},
				}},
			}
			// Parser-only languages record the type relationship alone.
			edges := []hierEdge{
				{"A", "Runner", model.ConfidenceHigh},
				{"B", "Runner", model.ConfidenceHigh},
			}
			p := renamePlanFor(t, root, seedHierarchy(t, root, files, edges),
				map[string]any{"name": "run", "new_name": "exec", "path": ap, "line": 2})
			if !hasSite(p, ip, 2) {
				t.Errorf("plan lacks the interface declaration: %s", fmt.Sprint(p))
			}
			if !hasSite(p, bp, 2) {
				t.Errorf("plan lacks the sibling implementation: %s", fmt.Sprint(p))
			}
		})
	}
}
