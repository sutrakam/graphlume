package mcp

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The compact and minimal profiles send an answer's text and no structured
// copy of it (textonly.go), so their text may not send the reader to one: not
// by name, and not by a field only the copy has.

// structuredPointer matches words that send a reader to the structured copy:
// its name, or a path into a field of Response that is an object.
var structuredPointer = func() *regexp.Regexp {
	var fields []string
	rt := reflect.TypeFor[Response]()
	for i := range rt.NumField() {
		f := rt.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		for f.Type.Kind() == reflect.Pointer || f.Type.Kind() == reflect.Slice {
			f.Type = f.Type.Elem()
		}
		if name != "" && name != "-" && f.Type.Kind() == reflect.Struct {
			fields = append(fields, name)
		}
	}
	return regexp.MustCompile(`(?i)structured (answer|result|copy|content|report)|structuredContent|\b(read|see|under) (` +
		strings.Join(fields, "|") + `)\b|\b(` + strings.Join(fields, "|") + `)(\[\d*\]|\.[a-z_]+\b)`)
}()

func TestStructuredPointerMatches(t *testing.T) {
	for s, want := range map[string]bool{
		"the whole command is test_plan.commands[0]":      true,
		"read rename_plan for the full list":              true,
		"3 more in the structured answer":                 true,
		"rules.deny_list in this answer":                  true,
		"Full document: resource graphlume://deny-list.":  false,
		"compress a diff into a structured, compact form": false,
	} {
		if got := structuredPointer.MatchString(s); got != want {
			t.Errorf("%q: %v, want %v", s, got, want)
		}
	}
}

// Every front-door action, asked for more than an answer holds, answers a
// client of a text-only profile with nothing that points at the copy.
func TestTextOnlyAnswersPointAtNothingUnsent(t *testing.T) {
	parallelTest(t)
	sess := contractServer(t, indexSeeded, config.MCPCompact, func(c *config.Config) { c.MCPStructuredContent = false })
	check := func(what string, args map[string]any) {
		t.Helper()
		res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "graphlume", Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if res.StructuredContent != nil {
			t.Fatalf("%s: the answer has a structured copy, so this shows nothing", what)
		}
		if m := structuredPointer.FindString(resultText(res)); m != "" {
			t.Errorf("%s: the text points at %q, which is not sent:\n%s", what, m, clipRunes(resultText(res), 3000))
		}
	}
	cases := contractActionCases()
	for _, a := range frontdoorActions {
		check(a, cases[a].args)
		check("describe "+a, map[string]any{"action": "describe", "name": a})
	}
	check("describe", map[string]any{"action": "describe"})
	resources, err := sess.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range resources.Resources {
		if m := structuredPointer.FindString(r.Description); m != "" {
			t.Errorf("resource %s is described by %q, which is not sent", r.URI, m)
		}
	}
	for _, p := range []config.MCPProfile{config.MCPCompact, config.MCPMinimal} {
		for name, tool := range listedTools(t, contractServer(t, indexSeeded, p, func(c *config.Config) { c.MCPStructuredContent = false })) {
			if m := structuredPointer.FindString(tool.Description); m != "" {
				t.Errorf("%s: tool %s is described by %q, which is not sent", p, name, m)
			}
		}
	}
}

// pointsAtTheCopy are the functions whose text may name the structured copy,
// with why no client of a text-only profile reads it.
var pointsAtTheCopy = map[string]string{
	"runNotes":          "only where the copy is sent (textOnly)",
	"ruleNotes":         "only where the copy is sent (textOnly)",
	"registerResources": "through describedFor, which leaves the sentence out where the copy is not sent",
	"toolDescriptions":  "a text-only profile is given them through describedFor, and lists no tool that has one",
	"describedFor":      "what it looks for",
	"untrustedFields":   "the trust block, which is in the copy alone",
	"capStructure":      fullProfileOnly,
	"renderStructure":   fullProfileOnly,
	"rollupAnswer":      fullProfileOnly,
	"reportAnswer":      fullProfileOnly,
	"frameEvidence":     fullProfileOnly,
	"reportLicenses":    fullProfileOnly,
	"reportSBOM":        fullProfileOnly,
	"reportEvents":      fullProfileOnly,
	"getSessionStats":   fullProfileOnly,
}

const fullProfileOnly = "the tool is on the full profile alone, which sends the copy"

// A string that names the structured copy is written where a text-only profile
// may read it, unless the function it is in is known not to be. The answers
// above cannot reach every branch, so the source is read too.
func TestNoTextPointsAtTheStructuredCopy(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name) //nolint:gosec // this package's own source
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			owner := ""
			if fd, ok := d.(*ast.FuncDecl); ok {
				owner = fd.Name.Name
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if _, ok := n.(*ast.Field); ok && owner == "" {
					return false // a struct field: its tag is a schema, not text
				}
				var text string
				switch e := n.(type) {
				case *ast.BinaryExpr:
					text = joinedStrings(e) // a sentence written over several lines
				case *ast.BasicLit:
					text = joinedStrings(e)
				}
				if m := structuredPointer.FindString(text); m != "" && (owner != "" || strings.Contains(text, " ")) {
					// Outside a function, a path alone is a key.
					if pointsAtTheCopy[owner] == "" {
						t.Errorf("%s: %q in %q points at the structured copy, which the compact and minimal profiles do not send. "+
							"Say it so that the text alone is enough (see runNotes), or say in pointsAtTheCopy why they never read it.",
							fset.Position(n.Pos()), m, owner)
					}
					used[owner] = true
					return false
				}
				return true
			})
		}
	}
	for owner := range pointsAtTheCopy {
		if !used[owner] {
			t.Errorf("pointsAtTheCopy names %s, which has no such text", owner)
		}
	}
	for _, p := range []config.MCPProfile{config.MCPCompact, config.MCPMinimal} {
		if !p.TextOnly() {
			t.Errorf("%s is no longer text-only: this test guards nothing for it", p)
		}
	}
	minimal, _ := ProfileTools()
	descs := toolDescriptions()
	for _, tool := range []string{"structure", "licenses", "sbom", "events", "stats"} {
		if descs[tool] == "" {
			t.Errorf("there is no tool %s", tool)
		}
		if slices.Contains(minimal, tool) || slices.Contains(frontdoorActions, tool) {
			t.Errorf("%s can now be read on a text-only profile, and its text points at the structured copy", tool)
		}
	}
}

// joinedStrings is the text of a string literal or a sum of them, "" where
// something else is added.
func joinedStrings(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, _ := strconv.Unquote(e.Value)
			return s
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return joinedStrings(e.X) + joinedStrings(e.Y)
		}
	case *ast.ParenExpr:
		return joinedStrings(e.X)
	}
	return ""
}

// A run command too long for its note is one the agent can run all the same,
// whatever the profile sends.
func TestALongRunCommandIsStillRunnable(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := newFullServer(t, seedManyTestedSave(40), withRepoRoot(root), withProfile(config.MCPCompact), textOnlyWire)
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "tests", "name": "Save"}))
	const want = "Run: go test -race ./store (this also runs other tests beside them: a command for these alone takes "
	if !strings.Contains(text, want) || !strings.Contains(text, "bytes, and the rows name each) (40 test(s), found by graph, confidence high)") {
		t.Errorf("the text has no command to run:\n%s", clipRunes(text, 3000))
	}
}

// seedRubyTests is Save with n tests calling it in n files no run command is
// written for.
func seedRubyTests(n int) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		add := func(path, name string) int64 {
			f := model.File{Path: path, Language: "ruby", ContentHash: path, ParseStatus: "ok"}
			fid, _ := w.AddFile(ctx, &f)
			s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + ":" + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			id, _ := w.AddSymbol(ctx, &s)
			return id
		}
		save := add("lib/store.rb", "save")
		var edges []model.Edge
		for i := range n {
			path := fmt.Sprintf("test/store_%02d_test.rb", i)
			edges = append(edges, model.Edge{SrcID: add(path, fmt.Sprintf("test_save_%02d", i)), DstID: save, Kind: model.EdgeCalls,
				Confidence: model.ConfidenceHigh, Evidence: model.Evidence{FilePath: path,
					Range: model.Range{Start: model.Position{Line: 4}}, Source: model.SourceSourceCode, Detail: "same package"}})
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		_, _ = reg.AddResolvedEdges(ctx, runID, edges)
	}
}

// Tests with no command are named by file past the notes' limit.
func TestTestsRunByHandAreNamed(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedRubyTests(14), withRepoRoot(t.TempDir()), withProfile(config.MCPCompact), textOnlyWire)
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "tests", "name": "save"}))
	const want = "4 more test(s) have no command and are run by hand; they are in test/store_10_test.rb, test/store_11_test.rb, test/store_12_test.rb, test/store_13_test.rb."
	if !strings.Contains(text, want) {
		t.Errorf("the text lacks %q:\n%s", want, clipRunes(text, 3000))
	}
}
