package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

func TestPostToolRecordsFocusAndReads(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	g := &Global{}
	now := time.Unix(1_800_000_000, 0)
	mcp := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"mcp__graphlume__explore",
	  "tool_input":{"name":"Charge"},"tool_response":{"structuredContent":{"items":[{"path":"billing/charge.go","line":120}]}}}`
	postTool(context.Background(), g, strings.NewReader(mcp), now)
	big := filepath.Join(root, "big.go")
	read := `{"session_id":"s1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"Read",
	  "tool_input":{"file_path":"` + big + `","offset":10,"limit":20},"tool_response":"` + strings.Repeat("x", 600) + `"}`
	postTool(context.Background(), g, strings.NewReader(read), now)

	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, ok, err := l.LastFocus(context.Background(), "s1", hookledger.PathKey("billing/charge.go"), now)
	if err != nil || !ok || f.Line != 120 {
		t.Fatalf("focus: %+v %v %v", f, ok, err)
	}
	reads, err := l.ReadsSince(context.Background(), now)
	if err != nil || len(reads) != 1 || !reads[0].Ranged || reads[0].Bytes < 600 || reads[0].Hash != hookledger.Hash(big) {
		t.Fatalf("reads: %+v %v", reads, err)
	}
}

// Outside a project, with bad input or no session, nothing is written and
// nothing fails.
func TestPostToolIsSilentOnAnythingElse(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	for _, in := range []string{``, `{`, `{"tool_name":"Read","cwd":"` + root + `"}`,
		`{"session_id":"s","cwd":"` + root + `","tool_name":"Read","tool_input":{"file_path":"x"}}`} {
		postTool(context.Background(), &Global{}, strings.NewReader(in), time.Unix(1, 0))
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); !os.IsNotExist(err) {
		t.Fatalf("post-tool created %s outside a project: %v", IndexDir, err)
	}
}

// In enrich mode a Read of a partly parsed file gets a PostToolUse note; in
// the default mode, and for a file the index does not know, nothing.
func TestPostToolReadCoverageNoteIsOptIn(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	read := `{"session_id":"s1","cwd":"` + root + `","tool_name":"Read","tool_input":{"file_path":"` + filepath.Join(root, "a.go") + `"},"tool_response":"x"}`
	for _, mode := range []string{"deny", "enrich"} {
		cfg := "hook_mode = \"" + mode + "\"\n"
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(hookrouter.ConfigFile)), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		// No index: nothing is known about the file, so nothing is added.
		if out := postTool(context.Background(), &Global{}, strings.NewReader(read), time.Unix(1, 0)); len(out) != 0 {
			t.Errorf("%s: %s", mode, out)
		}
	}
}
