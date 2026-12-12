package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const scopedOtherContent = `package other

func Sub(a, b int) int {
	return a - b
}
`

// scopedEditFixture indexes calc.go (Add, Multiply) and other/sub.go (Sub),
// allows edits, and narrows the server to the given path scope. It returns
// the server and the two files on disk.
func scopedEditFixture(t *testing.T, scope []string) (*Server, string, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	calc := filepath.Join(dir, "calc.go")
	other := filepath.Join(dir, "other", "sub.go")
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(calc, []byte(editInitialContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(scopedOtherContent), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, time.Now().Unix); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	type def struct {
		name       string
		start, end int
	}
	for _, f := range []struct {
		path, content string
		defs          []def
	}{
		{"calc.go", editInitialContent, []def{{"Add", 3, 5}, {"Multiply", 7, 9}}},
		{"other/sub.go", scopedOtherContent, []def{{"Sub", 3, 5}}},
	} {
		mf := model.File{Path: f.path, Language: "go", ContentHash: fs.HashBytes([]byte(f.content)), ParseStatus: "ok"}
		fileID, err := w.AddFile(ctx, &mf)
		if err != nil {
			t.Fatalf("add file: %v", err)
		}
		for _, d := range f.defs {
			sym := model.Symbol{FileID: fileID, Name: d.name, Kind: model.KindFunction, FQN: f.path + ":" + d.name,
				Range:      model.Range{Start: model.Position{Line: d.start}, End: model.Position{Line: d.end}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			if _, err := w.AddSymbol(ctx, &sym); err != nil {
				t.Fatalf("add symbol %s: %v", d.name, err)
			}
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatalf("commit run: %v", err)
	}

	cfg := config.Defaults()
	cfg.RepoRoot = dir
	cfg.ProjectName = "calc"
	cfg.MCPProfile = config.MCPStandard
	cfg.AllowEdits = true
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg, PathScope: scope})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	return srv, calc, other
}

// assertNotFoundLike checks that an answer about a symbol outside the path
// scope reads as the answer about a name the index does not hold.
func assertNotFoundLike(t *testing.T, what string, res *sdk.CallToolResult, resp *Response, err error, unknown *sdk.CallToolResult) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	text := resultText(res)
	if resp != nil {
		text += resp.Summary
	}
	if !strings.Contains(text, "No symbol named") {
		t.Errorf("%s: an out-of-scope target did not answer as not found: %s", what, text)
	}
	if strings.Contains(text, "other/sub.go") {
		t.Errorf("%s: the answer named a file outside the path scope: %s", what, text)
	}
	if res != nil && unknown != nil && res.IsError != unknown.IsError {
		t.Errorf("%s: IsError=%v, an unknown name answers IsError=%v", what, res.IsError, unknown.IsError)
	}
}

func TestWriteToolsRespectPathScope(t *testing.T) {
	ctx := context.Background()
	srv, calc, other := scopedEditFixture(t, []string{"calc.go"})

	unknown, _, _ := srv.replaceSymbolBody(ctx, nil, replaceSymbolBodyArgs{Name: "Nope", NewBody: "\treturn 0"})
	res, resp, err := srv.replaceSymbolBody(ctx, nil, replaceSymbolBodyArgs{Name: "Sub", NewBody: "\treturn 0"})
	assertNotFoundLike(t, "replace_symbol_body", res, resp, err, unknown)

	unknown, _, _ = srv.insertAfterSymbol(ctx, nil, insertAfterSymbolArgs{Name: "Nope", Code: "func X() {}"})
	res, resp, err = srv.insertAfterSymbol(ctx, nil, insertAfterSymbolArgs{Name: "Sub", Code: "func X() {}"})
	assertNotFoundLike(t, "insert_after_symbol", res, resp, err, unknown)

	unknown, _, _ = srv.safeDeleteSymbol(ctx, nil, safeDeleteSymbolArgs{Name: "Nope"})
	res, resp, err = srv.safeDeleteSymbol(ctx, nil, safeDeleteSymbolArgs{Name: "Sub", Path: "other/sub.go"})
	assertNotFoundLike(t, "safe_delete_symbol", res, resp, err, unknown)

	unknown, _, _ = srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Nope", Content: "\treturn 0"})
	res, resp, err = srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Sub", Content: "\treturn 0"})
	assertNotFoundLike(t, "edit_symbol", res, resp, err, unknown)

	if got, _ := os.ReadFile(other); string(got) != scopedOtherContent {
		t.Errorf("a write outside the path scope changed the file:\n%s", got)
	}

	// A target inside the scope is still written.
	res, _, err = srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Add", Content: "\treturn b + a"})
	if err != nil || (res != nil && res.IsError) {
		t.Fatalf("edit_symbol in scope: %v %s", err, resultText(res))
	}
	if got, _ := os.ReadFile(calc); !strings.Contains(string(got), "return b + a") {
		t.Errorf("an edit inside the path scope was not written:\n%s", got)
	}
}

func TestBatchEditOutOfScopeRefusedWhole(t *testing.T) {
	ctx := context.Background()
	srv, calc, other := scopedEditFixture(t, []string{"calc.go"})

	res, resp, err := srv.graphlumeEdit(ctx, nil, editArgs{Action: "batch_edit", Edits: []batchEditItem{
		{Name: "Add", Content: "\treturn b + a"},
		{Name: "Sub", Content: "\treturn b - a"},
	}})
	if err != nil {
		t.Fatalf("batch_edit: %v", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("a batch with an out-of-scope edit was accepted: %s", resultText(res))
	}
	assertNotFoundLike(t, "batch_edit", res, resp, err, nil)
	if got, _ := os.ReadFile(calc); string(got) != editInitialContent {
		t.Errorf("a refused batch changed an in-scope file:\n%s", got)
	}
	if got, _ := os.ReadFile(other); string(got) != scopedOtherContent {
		t.Errorf("a refused batch changed an out-of-scope file:\n%s", got)
	}
}

func TestDryRunRespectsPathScope(t *testing.T) {
	ctx := context.Background()
	srv, _, _ := scopedEditFixture(t, []string{"calc.go"})

	for _, tc := range []struct {
		what string
		call func() (*sdk.CallToolResult, *Response, error)
	}{
		{"replace_symbol_body", func() (*sdk.CallToolResult, *Response, error) {
			return srv.replaceSymbolBody(ctx, nil, replaceSymbolBodyArgs{Name: "Sub", NewBody: "\treturn 0", DryRun: true})
		}},
		{"insert_after_symbol", func() (*sdk.CallToolResult, *Response, error) {
			return srv.insertAfterSymbol(ctx, nil, insertAfterSymbolArgs{Name: "Sub", Code: "func X() {}", DryRun: true})
		}},
		{"safe_delete_symbol", func() (*sdk.CallToolResult, *Response, error) {
			return srv.safeDeleteSymbol(ctx, nil, safeDeleteSymbolArgs{Name: "Sub", DryRun: true})
		}},
		{"edit_symbol", func() (*sdk.CallToolResult, *Response, error) {
			return srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Sub", Content: "\treturn 0", DryRun: true})
		}},
		{"batch_edit", func() (*sdk.CallToolResult, *Response, error) {
			return srv.graphlumeEdit(ctx, nil, editArgs{Action: "batch_edit", DryRun: true, Edits: []batchEditItem{
				{Name: "Add", Content: "\treturn b + a"}, {Name: "Sub", Content: "\treturn b - a"},
			}})
		}},
	} {
		res, resp, err := tc.call()
		assertNotFoundLike(t, tc.what+" dry run", res, resp, err, nil)
		if resp != nil && strings.Contains(resp.Summary+resultText(res), "return b - a") {
			t.Errorf("%s dry run previewed an out-of-scope edit", tc.what)
		}
	}
}
