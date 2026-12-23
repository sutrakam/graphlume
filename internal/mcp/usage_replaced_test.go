package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
)

// newFullDedupFixture is newDedupFixture on the full profile, which is the one
// that exposes stats.
func newFullDedupFixture(t *testing.T) *dedupFixture {
	t.Helper()
	f := newDedupFixture(t)
	cfg := config.Defaults()
	cfg.ProjectName = "dedupproj"
	cfg.MCPProfile = config.MCPFull
	srv, err := New(Deps{Registry: f.reg, Graph: graph.New(f.db), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	f.srv = srv
	return f
}

// TestUsageCountsDedupWithheldBytes: the figure for pointers is the rendered
// delta between serving the lines in full and serving the pointer.
func TestUsageCountsDedupWithheldBytes(t *testing.T) {
	parallelTest(t)
	f := newFullDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)

	first := resultText(callTool(t, sess, "definition", map[string]any{"name": dedupSymbol}))
	second := resultText(callTool(t, sess, "definition", map[string]any{"name": dedupSymbol}))
	if !strings.Contains(second, pointerMark) {
		t.Fatalf("the second call withheld nothing:\n%s", second)
	}
	st, _ := sessionStatsOf(t, sess)
	if st.Replaced == nil {
		t.Fatal("stats carry no replaced figure after a withheld excerpt")
	}
	want := int64(len(first) - len(second))
	if st.Replaced.Pointers != want {
		t.Errorf("pointers = %d, want the rendered delta %d", st.Replaced.Pointers, want)
	}
	if st.Replaced.Skeletons != 0 || st.Replaced.Signatures != 0 {
		t.Errorf("unrelated counters moved: %+v", st.Replaced)
	}
}

func TestUsageCountsSkeletonBytes(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, nil, withRepoRoot(root))
	callTool(t, fs.sess, "skeleton", map[string]any{"path": "pkg/ok.go"})
	st, text := sessionStatsOf(t, fs.sess)
	if st.Replaced == nil || st.Replaced.Skeletons <= 0 {
		t.Fatalf("a pruned skeleton was not counted: %+v", st.Replaced)
	}
	if !strings.Contains(text, "replaced_bytes:") {
		t.Errorf("the text report omits the figure:\n%s", text)
	}
}

func TestUsageNeverSaysSaved(t *testing.T) {
	parallelTest(t)
	f := newFullDedupFixture(t)
	f.index(t, dedupPath, ledgerBody("original", 14), 1, 14, dedupSymbol)
	sess := f.connect(t)
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})
	callTool(t, sess, "definition", map[string]any{"name": dedupSymbol})
	st, text := sessionStatsOf(t, sess)
	lower := strings.ToLower(oneLine(text))
	for _, banned := range []string{"saved", "savings", "reduction", "fewer tokens", "%", "instead of reading"} {
		if strings.Contains(lower, banned) {
			t.Errorf("the report contains %q:\n%s", banned, text)
		}
	}
	raw, _ := json.Marshal(st)
	for _, key := range jsonKeys(t, raw) {
		for _, banned := range []string{"saved", "saving", "ratio", "percent", "baseline", "without"} {
			if key == banned || strings.HasPrefix(key, banned+"_") || strings.HasSuffix(key, "_"+banned) {
				t.Errorf("field %q is a comparison", key)
			}
		}
	}
}

// TestUsageNotPersisted: the counts live in memory for the session; the audit
// log, which is what persists, carries no replaced figure.
func TestUsageNotPersisted(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, nil, withRepoRoot(root), withAudit(NewAuditLog(&buf)))
	callTool(t, fs.sess, "skeleton", map[string]any{"path": "pkg/ok.go"})
	if buf.Len() == 0 {
		t.Fatal("the audit log recorded nothing, so the check proves nothing")
	}
	if strings.Contains(strings.ToLower(buf.String()), "replaced") {
		t.Errorf("the audit log carries a replaced figure:\n%s", buf.String())
	}
}
