package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookledger"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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

// postToolEdit runs the post-tool hook on an edit event for file under ctx.
func postToolEdit(t *testing.T, ctx context.Context, root, tool, file string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"session_id": "sess-1", "cwd": root, "hook_event_name": "PostToolUse",
		"tool_name": tool, "tool_input": map[string]any{"file_path": file}, "tool_response": map[string]any{"success": true}})
	if err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runHookContext(t, ctx, root, bytes.NewReader(b), "hook", "post-tool")
	if err != nil || errOut != "" {
		t.Fatalf("post-tool: %v %q", err, errOut)
	}
	return out
}

// After an edit the post-tool hook names the callers a changed signature may
// have broken, and says nothing for a body-only edit, an unindexed file, or
// past its bound.
func TestPostToolEditNamesBrokenCallers(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	charge := filepath.Join(root, "billing", "charge.go")
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// A body-only edit changes nothing a caller binds to.
	write(charge, "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int) error {\n\tif amount == 0 {\n\t\treturn nil\n\t}\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n")
	if out := postToolEdit(t, hookUntimed(), root, "Edit", charge); out != "" {
		t.Errorf("body-only edit: %s", out)
	}

	// A file the index does not hold.
	fresh := filepath.Join(root, "billing", "fresh.go")
	write(fresh, "package billing\n\nfunc Fresh(a, b int) int { return a + b }\n")
	if out := postToolEdit(t, hookUntimed(), root, "Write", fresh); out != "" {
		t.Errorf("unindexed file: %s", out)
	}

	// ChargeCard gains a parameter: both its callers, in other files, may break.
	write(charge, "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int, currency string) error {\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n")

	// Past the decide bound: nothing, and the hook still exits 0.
	timed := context.WithValue(context.Background(), hookTimesKey{},
		hookTimes{input: time.Minute, wall: time.Minute, decide: time.Nanosecond, record: time.Minute})
	if out := postToolEdit(t, timed, root, "Edit", charge); out != "" {
		t.Errorf("past the bound: %s", out)
	}

	for _, tool := range []string{"Edit", "MultiEdit", "Write"} {
		out := postToolEdit(t, hookUntimed(), root, tool, charge)
		var a struct {
			Hook struct {
				Event   string `json:"hookEventName"`
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(out), &a); err != nil {
			t.Fatalf("%s: %v: %q", tool, err, out)
		}
		c := a.Hook.Context
		if a.Hook.Event != "PostToolUse" || !strings.Contains(c, "2 callers of ChargeCard may now be broken") ||
			!strings.Contains(c, "parameter count changed from 1 to 2") ||
			!strings.Contains(c, "billing/refund.go:3") || !strings.Contains(c, "billing/settle.go:304") {
			t.Errorf("%s: %s", tool, out)
		}
	}

	// The edit's own file is not one an edit event records anything for.
	if _, err := os.Stat(filepath.Join(root, IndexDir, "hooks.db")); err == nil {
		l, err := hookledger.OpenReadOnly(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		reads, err := l.ReadsSince(context.Background(), time.Unix(0, 0))
		if err != nil || len(reads) != 0 {
			t.Errorf("an edit recorded reads: %+v %v", reads, err)
		}
	}
}

// Removing or renaming a called function names its callers.
func TestPostToolEditNamesCallersOfARemovedFunction(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	charge := filepath.Join(root, "billing", "charge.go")
	if err := os.WriteFile(charge, []byte("package billing\n\nfunc ChargeCardOnce(amount int) error {\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := postToolEdit(t, hookUntimed(), root, "Edit", charge)
	if !strings.Contains(out, "2 callers of ChargeCard may now be broken (it was removed or renamed)") {
		t.Errorf("removed: %s", out)
	}
}

// The note names at most 10 call sites per definition and counts the rest.
func TestPostToolEditNoteCapsCallSites(t *testing.T) {
	parallelTest(t)
	var broken []verify.BrokenCaller
	for i := range 13 {
		broken = append(broken, verify.BrokenCaller{Callee: "Save", Reason: "parameter count changed from 1 to 2",
			Caller: verify.Caller{Name: "c", Path: "a.go", Line: i + 1, Confidence: model.ConfidenceExact}})
	}
	broken = append(broken, verify.BrokenCaller{Callee: "Drop", Removed: true, Reason: "removed",
		Caller: verify.Caller{Name: "d", Path: "b\n.go", Line: 7, Confidence: model.ConfidenceHigh}})
	got := brokenCallersText(broken)
	want := "GraphLume: 13 callers of Save may now be broken (parameter count changed from 1 to 2): " +
		"a.go:1, a.go:2, a.go:3, a.go:4, a.go:5, a.go:6, a.go:7, a.go:8, a.go:9, a.go:10 and 3 more\n" +
		"GraphLume: 1 caller of Drop may now be broken (it was removed or renamed): b .go:7"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
