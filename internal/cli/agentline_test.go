package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// indexedFiles writes files into a fresh project and indexes it.
func indexedFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := isolate(t)
	for path, body := range files {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	return root
}

// TestTheCallersCommandSaysWhatTheAgentToolSays: a function passed by name has
// no caller in the graph. The agent tool leads INCOMPLETE and says so; the
// command printed a table and "No callers found".
func TestTheCallersCommandSaysWhatTheAgentToolSays(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{
		"lib/app.js": `function respond(ctx) {
  return ctx.body
}
const handleResponse = () => respond(1)
function callback(p) {
  return p.then(handleResponse)
}
`,
	})

	tool, err := run(t, root, "tool", "call", "callers", "name=handleResponse")
	if err != nil {
		t.Fatalf("tool call: %v\n%s", err, tool)
	}
	toolLine := strings.SplitN(tool, "\n", 3)[1]
	if !strings.Contains(toolLine, "its name appears in 1 other place(s) that are not recorded as calls: it may be passed as a value") {
		t.Fatalf("the agent tool no longer says it, so this test proves nothing: %q", toolLine)
	}

	out, err := run(t, root, "callers", "handleResponse")
	if err != nil {
		t.Fatalf("callers: %v\n%s", err, out)
	}
	if !strings.HasPrefix(out, toolLine+"\n") {
		t.Errorf("the command does not open with the agent tool's first line:\nwant %q\ngot:\n%s", toolLine, out)
	}
}

// TestTheImplementationsCommandListsTheTypesThatReachTheTarget: the command
// printed the types that name the target, under a count of zero more.
func TestTheImplementationsCommandListsTheTypesThatReachTheTarget(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{
		"a/Base.java": "package a;\npublic interface Base {\n  void run();\n}\n",
		"a/Mid.java":  "package a;\npublic class Mid implements Base {\n  public void run() {}\n}\n",
		"a/Leaf.java": "package a;\npublic class Leaf extends Mid {\n  public void run() {}\n}\n",
	})

	out, err := run(t, root, "implementations", "Base")
	if err != nil {
		t.Fatalf("implementations: %v\n%s", err, out)
	}
	for _, want := range []string{
		"2 implementing or extending it (1 directly, 1 through other types",
		"Implemented or extended by (2)",
		"depth 2, via Mid",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("implementations output is missing %q:\n%s", want, out)
		}
	}

	direct, err := run(t, root, "implementations", "Base", "--direct-only")
	if err != nil {
		t.Fatalf("implementations --direct-only: %v\n%s", err, direct)
	}
	if !strings.Contains(direct, "Implemented or extended by (1)") || strings.Contains(direct, "depth 2") {
		t.Errorf("--direct-only listed the deeper type:\n%s", direct)
	}
}

// TestTheTestsJSONCountsWhatTheToolCounts: audit C-1. tests --json said 603
// where the tool said 535: the JSON counted helpers in test files.
func TestTheTestsJSONCountsWhatTheToolCounts(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{
		"store.py": "def save():\n    return 1\n",
		"tests/test_store.py": "from store import save\n\n\ndef _make():\n    return save()\n\n\n" +
			"def test_save_writes():\n    assert _make() == 1\n",
	})
	raw, err := run(t, root, "--json", "tests", "save")
	if err != nil {
		t.Fatalf("tests --json: %v\n%s", err, raw)
	}
	var got struct {
		Tests    []json.RawMessage `json:"tests"`
		Runnable int               `json:"runnable"`
		Helpers  int               `json:"helpers"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
	if len(got.Tests) != 2 {
		t.Fatalf("fixture: want test_save_writes and the helper _make, got %d rows:\n%s", len(got.Tests), raw)
	}
	if got.Runnable != 1 || got.Helpers != 1 {
		t.Errorf("runnable=%d helpers=%d, want 1 and 1", got.Runnable, got.Helpers)
	}
	tool, err := run(t, root, "tool", "call", "tests", "symbol=save")
	if err != nil || !strings.Contains(tool, ": 1 test(s)") {
		t.Errorf("the tool does not count 1 test: %v\n%s", err, tool)
	}
}

// TestTheCallersCommandCountsTheRowsItPrints: audit W-1. On the private corpus the first
// line said "rows 1-87 of 2385 are shown" above a table of 100 rows: the tool
// behind the line was held to the agent's 24 KB, and the table is not.
func TestTheCallersCommandCountsTheRowsItPrints(t *testing.T) {
	parallelTest(t)
	var b strings.Builder
	b.WriteString("function target() {\n  return 1\n}\n")
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "function %sCaller%03d() {\n  return target()\n}\n", strings.Repeat("Wide", 30), i)
	}
	dir := "lib/a_rather_long_directory_name_for_paging/another_long_directory_name/and_one_more"
	root := indexedFiles(t, map[string]string{dir + "/callers.js": b.String()})

	tool, err := run(t, root, "tool", "call", "callers", "name=target", "limit=100")
	if err != nil || strings.Contains(strings.ToLower(tool), "rows 1-100 of 150") {
		t.Fatalf("fixture: the agent tool must be cut below 100 rows by its byte limit: %v\n%s", err, firstLinesCLI(tool, 3))
	}
	out, err := run(t, root, "callers", "target")
	if err != nil {
		t.Fatalf("callers: %v\n%s", err, out)
	}
	if !strings.Contains(out, "\n100 caller(s).\n") {
		t.Fatalf("fixture: the table must hold 100 rows:\n%s", out)
	}
	if first := strings.SplitN(out, "\n", 2)[0]; !strings.HasPrefix(first, "Rows 1-100 of 150 are shown. ") {
		t.Errorf("the first line does not count the table under it: %q", first)
	}
}

func firstLinesCLI(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	return strings.Join(lines[:min(n, len(lines))], "\n")
}
