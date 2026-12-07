package lsp

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// TestTypeScriptServerFilesOpenUnderTheirOwnLanguageID: one server serves
// .ts, .tsx, .js and .jsx, and every file was opened as "typescript", so a
// .tsx file's JSX was a syntax error to it and a .js file was type-checked.
func TestTypeScriptServerFilesOpenUnderTheirOwnLanguageID(t *testing.T) {
	ts := ServerSpec{Language: indexer.LangTypeScript, LanguageID: "typescript"}
	for path, want := range map[string]string{
		"src/a.ts":    "typescript",
		"src/a.d.ts":  "typescript",
		"src/A.tsx":   "typescriptreact",
		"src/a.js":    "javascript",
		"src/a.mjs":   "javascript",
		"src/a.cjs":   "javascript",
		"src/A.jsx":   "javascriptreact",
		"src/A.TSX":   "typescriptreact",
		"src/noext":   "typescript",
		"src/a.ts.js": "javascript",
	} {
		if got := languageIDFor(ts, path); got != want {
			t.Errorf("languageIDFor(%s) = %q, want %q", path, got, want)
		}
	}
	// Other servers' ids are untouched, whatever the extension.
	py := ServerSpec{Language: indexer.LangPython, LanguageID: "python"}
	if got := languageIDFor(py, "tools/gen.js"); got != "python" {
		t.Errorf("a python server's file opened as %q", got)
	}
}

// TestLSPBridgeQueriesEachLanguagesOwnUnresolvedReferences: the unresolved
// references were read run-wide in path order and cut at MaxQueries before
// being filtered to the session's files, so a language whose files sort after
// another's got none of the budget. Here a Python reference sorts first and
// the limit is one: the C++ session must still query its own reference.
func TestLSPBridgeQueriesEachLanguagesOwnUnresolvedReferences(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	installServers(t, map[string]string{"clangd": ""})
	fx := cppFixture(false, true)
	fx.files = append(fx.files, fxFile{"a/early.py", "python", "helper()\n"})
	fx.otherRefs = []fxRef{{"a/early.py", "helper", 1, 0}}
	reg, runID, root, ids := fx.build(t)
	answer(t, root, "src/lib.cpp", 2, 4, 2, 11)
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true, MaxQueries: 1})
	if s := stepFor(t, out, "cpp"); s.Queried != 1 || s.Resolved != 1 {
		t.Fatalf("cpp step %+v, want its own reference queried and resolved", s)
	}
	edgeBetween(t, reg, runID, ids["main"], ids["compute"])
}

// TestLSPBridgeMatchesAnUnresolvedReferenceByTheAnswersName: the second pass
// matched the server's answer against the reference's own name, which under
// an alias is not the definition's. With two definitions on the answered
// line, the name the answer spans is the only thing that tells them apart.
func TestLSPBridgeMatchesAnUnresolvedReferenceByTheAnswersName(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	installServers(t, map[string]string{"clangd": ""})
	fx := bridgeFixture{
		files: []fxFile{
			{"src/main.cpp", "cpp", "int main() {\n  int x = 0;\n  calc();\n  return x;\n}\n"},
			{"src/lib.cpp", "cpp", "int other() { return 0; } int compute() { return 1; }\n"},
		},
		syms: []fxSym{
			{"src/main.cpp", "main", 1, 0, 5, 1},
			{"src/lib.cpp", "other", 1, 0, 1, 25},
			{"src/lib.cpp", "compute", 1, 26, 1, 54},
		},
		otherRefs: []fxRef{{"src/main.cpp", "calc", 3, 2}},
	}
	reg, runID, root, ids := fx.build(t)
	answer(t, root, "src/lib.cpp", 0, 30, 0, 37) // "compute"
	out := RunLSPBridge(context.Background(), reg, runID, BridgeOptions{Root: root, AllowRepoBuild: true})
	if s := stepFor(t, out, "cpp"); s.Resolved != 1 {
		t.Fatalf("step %+v, want the aliased call resolved", s)
	}
	edgeBetween(t, reg, runID, ids["main"], ids["compute"])
}
