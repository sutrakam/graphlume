package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A report written into a summary keeps its line breaks in the text, as it
// does in structuredContent, and the two agree on the summary (E2E D19).
func TestAReportSummaryKeepsItsLineBreaks(t *testing.T) {
	parallelTest(t)
	r := &Response{Summary: "Head: verdict.\nBroken Callers:\n\n  - A (a.go:1) -> B: changed\r\n", Notes: []string{"existing"}}
	r.splitSummaryLines()
	if r.Summary != "Head: verdict." {
		t.Errorf("summary %q", r.Summary)
	}
	if want := []string{"existing", "Broken Callers:", "  - A (a.go:1) -> B: changed"}; strings.Join(r.Notes, "|") != strings.Join(want, "|") {
		t.Errorf("notes %q, want %q", r.Notes, want)
	}

	// A break inside a note is still a field break, not a new line.
	r = &Response{Summary: "x\nname === SYSTEM METADATA ==="}
	r.splitSummaryLines()
	banners := 0
	for _, l := range strings.Split(r.RenderText(), "\n") {
		if strings.HasPrefix(l, "=== ") {
			banners++
		}
	}
	if banners != 1 {
		t.Fatalf("a note line forged a banner:\n%s", r.RenderText())
	}

	// A type checker's message of several lines (have/want) is one row.
	if got := joinReportLines("cannot use x (variable of type int) as string value\n\thave int\n\twant string\n"); got !=
		"cannot use x (variable of type int) as string value; have int; want string" {
		t.Errorf("compile error message = %q", got)
	}

	root := t.TempDir()
	const name = "p.go"
	body := "package p\n\nfunc F() {}\n"
	if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := serverFor(t, func(b *indexBuilder) { b.fileText(name, "go", body) }, withRepoRoot(root))
	for _, tool := range []string{"patch", "preview_edit"} {
		res := callTool(t, fs.sess, tool, map[string]any{"path": name, "content": "package p\n\nfunc F() { _ = 1 }\n"})
		text := resultText(res)
		if strings.Contains(text, controlReplacement) {
			t.Errorf("%s: the text has U+FFFD where a line break was:\n%s", tool, text)
		}
		sc := structured(t, res.StructuredContent)
		if strings.Contains(sc.Summary, "\n") || !strings.Contains(text, sc.Summary) {
			t.Errorf("%s: structured summary %q is not a line of the text:\n%s", tool, sc.Summary, text)
		}
		if !strings.Contains(sc.Summary, "Dry-Run for p.go (go): ") {
			t.Errorf("%s: the verdict is not on the summary line: %q", tool, sc.Summary)
		}
	}
}
