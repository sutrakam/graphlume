package mcp

import (
	"github.com/sutrakam/graphlume/internal/config"
	"strings"
	"testing"
)

// A symbol tool takes the symbol as name or as symbol, whichever the caller
// reaches for; both give the same answer.
func TestNameSymbolAliases(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedWideService)
	for _, tool := range []string{"callers", "impact"} {
		want := map[string]string{"callers": "name", "impact": "symbol"}[tool]
		other := map[string]string{"name": "symbol", "symbol": "name"}[want]
		native := callTool(t, fs.sess, tool, map[string]any{want: "Service"})
		alias := callTool(t, fs.sess, tool, map[string]any{other: "Service"})
		if native.IsError || alias.IsError {
			t.Fatalf("%s: native isError=%t alias isError=%t\n%s", tool, native.IsError, alias.IsError, resultText(alias))
		}
		if len(resultText(native)) == 0 || len(structured(t, alias.StructuredContent).Items) != len(structured(t, native.StructuredContent).Items) {
			t.Errorf("%s: %s and %s answered differently", tool, want, other)
		}
	}
	// Both given and different: the tool's own name wins, nothing is dropped silently into an error.
	both := callTool(t, fs.sess, "callers", map[string]any{"name": "Service", "symbol": "Nope"})
	if both.IsError {
		t.Errorf("name beside symbol was refused:\n%s", resultText(both))
	}
}

// The SDK's schema complaint is rewritten as an invalid_argument that names
// the arguments the tool expects.
func TestSchemaErrorRewritten(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedWideService)
	res := callTool(t, fs.sess, "callers", map[string]any{"name": 5})
	text := resultText(res)
	if !res.IsError || !strings.Contains(text, "error_code: invalid_argument\n") {
		t.Fatalf("a wrong-typed argument was not rewritten:\n%s", text)
	}
	for _, want := range []string{"takes these arguments:", "name", "limit", "cursor"} {
		if !strings.Contains(text, want) {
			t.Errorf("the refusal does not name %q:\n%s", want, text)
		}
	}
	if strings.Contains(strings.SplitN(text, "=== SOURCE EVIDENCE", 2)[0], "validating") {
		t.Errorf("the SDK's raw text is in the metadata, not under evidence:\n%s", text)
	}
}

// skeleton is the old name of outline: it answers the same for one release,
// through the tool and through the front door, and its description says so.
func TestSkeletonAliasesOutline(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root))
	a := callTool(t, fs.sess, "outline", map[string]any{"path": "pkg/ok.go"})
	b := callTool(t, fs.sess, "skeleton", map[string]any{"path": "pkg/ok.go"})
	if a.IsError || b.IsError {
		t.Fatalf("outline: %s\nskeleton: %s", resultText(a), resultText(b))
	}
	if withoutStanding(resultText(a)) != withoutStanding(resultText(b)) {
		t.Errorf("alias answers differently:\n%s\n---\n%s", resultText(a), resultText(b))
	}
	if d := toolDescriptions()["skeleton"]; !strings.Contains(d, "Alias of outline") {
		t.Errorf("the skeleton description does not name outline: %q", d)
	}
	door := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	fd := callTool(t, door.sess, "graphlume", map[string]any{"action": "skeleton", "path": "pkg/ok.go"})
	od := callTool(t, door.sess, "graphlume", map[string]any{"action": "outline", "path": "pkg/ok.go"})
	if fd.IsError || withoutStanding(resultText(fd)) != withoutStanding(resultText(od)) {
		t.Errorf("front door skeleton differs from outline:\n%s\n---\n%s", resultText(fd), resultText(od))
	}
}
