package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/verify"
)

// precheckOf calls precheck and decodes its structured verdict.
func precheckOf(t *testing.T, fs fullServer, path, content string) (verify.PrecheckResult, string) {
	t.Helper()
	res := callTool(t, fs.sess, "precheck", map[string]any{"file_path": path, "proposed_content": content})
	text := resultText(res)
	if res.IsError {
		t.Fatalf("precheck %s failed:\n%s", path, text)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r Response
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if r.Precheck == nil {
		t.Fatalf("precheck %s: no structured verdict:\n%s", path, raw)
	}
	if !strings.Contains(string(raw), `"passed":`) {
		t.Fatalf("precheck %s: the verdict must carry passed, even when null:\n%s", path, raw)
	}
	return *r.Precheck, text
}

// Over MCP: a Python file is unverified (passed null), never a pass; broken
// Go is a go_syntax failure with its line; parsing Go says it is syntax only.
func TestPrecheckToolIsHonestAboutWhatItChecked(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)

	py, text := precheckOf(t, fs, "app/main.py", "def broken(:\n")
	if py.Passed != nil || py.Reason != verify.ReasonUnverifiedLanguage {
		t.Fatalf("python: %+v, want passed null with reason %s", py, verify.ReasonUnverifiedLanguage)
	}
	if !strings.Contains(text, "unverified") || strings.Contains(strings.ToLower(text), "passed=true") {
		t.Fatalf("python summary must say unverified:\n%s", text)
	}

	bad, _ := precheckOf(t, fs, "pkg/x.go", "package x\nfunc F( {\n")
	if bad.Verifier != verify.VerifierGoSyntax || bad.Passed == nil || *bad.Passed || len(bad.Diagnostics) == 0 {
		t.Fatalf("broken go: %+v, want a go_syntax failure with diagnostics", bad)
	}

	ok, text := precheckOf(t, fs, "pkg/y.go", "package y\nfunc F() { undefined() }\n")
	if ok.Passed == nil || !*ok.Passed || !strings.Contains(text, "syntax only") {
		t.Fatalf("parsing go: %+v, want a pass labelled syntax only:\n%s", ok, text)
	}
}
