package mcp

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const patternSrc = "package a\n\nimport \"os\"\n\nfunc f(p string) error {\n\tos.Remove(p)\n\terr := os.Remove(p)\n\treturn err\n}\n"

// patternServer indexes a.go (Go) and b.py (Python) in a temp root and serves
// the front door over a real transport.
func patternServer(t *testing.T, allowEdits bool) (*sdk.ClientSession, string) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	for name, src := range map[string]string{"a.go": patternSrc, "b.py": "import os\nos.remove(p)\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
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
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []model.File{
		{Path: "a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"},
		{Path: "b.py", Language: "python", ContentHash: "h2", ParseStatus: "ok"},
	} {
		if _, err := w.AddFile(ctx, &f); err != nil {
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
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.RepoRoot = root
	cfg.AllowEdits = allowEdits
	cfg.MCPProfile = config.MCPCompact
	srv, err := New(Deps{Registry: reg, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess, root
}

func callPattern(t *testing.T, sess *sdk.ClientSession, args map[string]any) (string, bool) {
	t.Helper()
	args["action"] = "pattern"
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "graphlume", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return resultText(res), res.IsError
}

var tokenRE = regexp.MustCompile(`plan_token=([0-9a-f]+\.[0-9a-f]+)`)

func TestPatternActionSearchesIndexedFiles(t *testing.T) {
	parallelTest(t)
	sess, _ := patternServer(t, false)
	text, isErr := callPattern(t, sess, map[string]any{"query": "os.Remove($P);", "lang": "go"})
	if isErr {
		t.Fatalf("pattern search failed: %s", text)
	}
	if !strings.Contains(text, "a.go:6") || strings.Contains(text, "a.go:7") {
		t.Fatalf("want the ignored call at a.go:6 only, got:\n%s", text)
	}
	if !strings.Contains(text, "SOURCE EVIDENCE") {
		t.Fatalf("matched text must sit under SOURCE EVIDENCE:\n%s", text)
	}
	text, isErr = callPattern(t, sess, map[string]any{"query": "os.Remove(", "lang": "go"})
	if !isErr || !strings.Contains(text, "invalid_argument") {
		t.Fatalf("a snippet that does not parse must be refused, got:\n%s", text)
	}
}

// A rewrite answers with a plan and writes nothing; only the plan_token,
// passed back, writes, and exactly the planned content.
func TestPatternRewriteIsPlanOnly(t *testing.T) {
	parallelTest(t)
	sess, root := patternServer(t, true)
	text, isErr := callPattern(t, sess, map[string]any{"query": "os.Remove($P);", "lang": "go", "content": "_ = os.Remove($P)"})
	if isErr {
		t.Fatalf("rewrite plan failed: %s", text)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != patternSrc {
		t.Fatalf("planning a rewrite wrote a.go:\n%s", b)
	}
	if !strings.Contains(text, "nothing written") || !strings.Contains(text, "+\t_ = os.Remove(p)") {
		t.Fatalf("want a plan with the diff, got:\n%s", text)
	}
	m := tokenRE.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("an applyable plan with editing on gave no plan_token:\n%s", text)
	}
	text, isErr = callPattern(t, sess, map[string]any{"plan_token": m[1]})
	if isErr {
		t.Fatalf("apply failed: %s", text)
	}
	want := strings.Replace(patternSrc, "\tos.Remove(p)\n", "\t_ = os.Remove(p)\n", 1)
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != want {
		t.Fatalf("applied content:\n%s\nwant:\n%s", b, want)
	}
	if text, isErr = callPattern(t, sess, map[string]any{"plan_token": m[1]}); !isErr {
		t.Fatalf("a spent token applied again: %s", text)
	}
}

// A rewrite that would not parse is refused: the plan says so and carries no
// token, and nothing is written.
func TestPatternRewriteRefusesParseError(t *testing.T) {
	parallelTest(t)
	sess, root := patternServer(t, true)
	text, isErr := callPattern(t, sess, map[string]any{"query": "os.Remove($P)", "lang": "go", "content": "os.Remove($P"})
	if isErr {
		t.Fatalf("rewrite plan failed: %s", text)
	}
	if !strings.Contains(text, "rewrite_refused") || tokenRE.MatchString(text) {
		t.Fatalf("want a refused file and no token, got:\n%s", text)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != patternSrc {
		t.Fatal("a refused rewrite wrote a.go")
	}
}

// A read-only server plans but gives no token, and a pattern token is not a
// rename token.
func TestPatternRewriteReadOnlyHasNoToken(t *testing.T) {
	parallelTest(t)
	sess, _ := patternServer(t, false)
	text, _ := callPattern(t, sess, map[string]any{"query": "os.Remove($P);", "lang": "go", "content": "_ = os.Remove($P)"})
	if tokenRE.MatchString(text) || !strings.Contains(text, "Read-only") {
		t.Fatalf("a read-only server must plan without a token:\n%s", text)
	}
}
