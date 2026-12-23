package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// hookProject is an indexed project with one long file.
func hookProject(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	writeHookProject(t, root)
	var big strings.Builder
	big.WriteString("package billing\n\nfunc Settle() error {\n")
	for i := range 300 {
		fmt.Fprintf(&big, "\t_ = %d\n", i)
	}
	big.WriteString("\treturn ChargeCard(1)\n}\n")
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "billing/settle.go": big.String()})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func preToolEvent(t *testing.T, cwd, tool string, input map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"session_id": "sess-1", "cwd": cwd, "hook_event_name": "PreToolUse",
		"permission_mode": "default", "tool_name": tool, "tool_input": input})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type hookAnswer struct {
	Hook struct {
		Event    string         `json:"hookEventName"`
		Decision string         `json:"permissionDecision"`
		Reason   string         `json:"permissionDecisionReason"`
		Input    map[string]any `json:"updatedInput"`
		Context  string         `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// hookUntimed is a context that lifts the pre-tool hook's bounds, for tests
// about what it answers, not how fast: under -race on a loaded machine a
// decision outlasts hookDecide and the hook fails open, which says nothing
// about the answer. TestPreToolFailsOpenQuicklyUnderWriteLock keeps the
// bounds.
func hookUntimed() context.Context {
	return context.WithValue(context.Background(), hookTimesKey{},
		hookTimes{input: time.Minute, wall: 2 * time.Minute, decide: time.Minute, record: time.Minute})
}

// preToolUse runs the hook, without its time bounds; ok is false for a
// passthrough.
func preToolUse(t *testing.T, root, tool string, input map[string]any) (a hookAnswer, ok bool) {
	t.Helper()
	out, errOut, err := runHookContext(t, hookUntimed(), root, strings.NewReader(preToolEvent(t, root, tool, input)), "hook", "pre-tool")
	if err != nil || errOut != "" {
		t.Fatalf("%v %q", err, errOut)
	}
	if out == "" {
		return a, false
	}
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return a, true
}

func TestPreToolEndToEnd(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	a, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go test ./...", "timeout": 5})
	if !ok || !strings.HasSuffix(a.Hook.Input["command"].(string), " hook wrap -- go test ./...") || a.Hook.Decision != "" || a.Hook.Input["timeout"] != float64(5) {
		t.Errorf("Bash: %+v", a)
	}
	if _, ok := preToolUse(t, root, "Bash", map[string]any{"command": "ls"}); ok {
		t.Error("ls was answered")
	}
	big := filepath.Join(root, "billing", "settle.go")
	a, ok = preToolUse(t, root, "Read", map[string]any{"file_path": big})
	if !ok || a.Hook.Decision != "" || a.Hook.Input["offset"] != float64(1) || a.Hook.Input["limit"] != float64(2) ||
		!strings.Contains(a.Hook.Context, "3-305  function  func Settle() error") {
		t.Errorf("Read: %+v", a)
	}
	if _, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big, "offset": 3, "limit": 20}); ok {
		t.Error("a targeted Read was denied")
	}
	if _, ok := preToolUse(t, root, "Read", map[string]any{"file_path": filepath.Join(root, "billing", "charge.go")}); ok {
		t.Error("a short file's Read was denied")
	}
	a, ok = preToolUse(t, root, "Grep", map[string]any{"pattern": "ChargeCard"})
	if !ok || a.Hook.Decision != "" || a.Hook.Input != nil || !strings.Contains(a.Hook.Context, "billing/charge.go:4") ||
		!strings.Contains(a.Hook.Context, "called at billing/refund.go:3 by RefundCard") {
		t.Errorf("Grep: %+v", a)
	}
	if _, ok := preToolUse(t, root, "Grep", map[string]any{"pattern": "ChargeC.*"}); ok {
		t.Error("a regex was answered from the index")
	}

	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(context.Background(), time.Unix(0, 0))
	if err != nil || len(rows) != 7 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	var routes []string
	for _, r := range rows {
		routes = append(routes, r.Route)
		if r.Session != "sess-1" || r.ExitCode != nil {
			t.Errorf("%+v", r)
		}
	}
	if got := strings.Join(routes, " "); got != "wrap_compress passthrough read_guard passthrough passthrough grep_guard passthrough" {
		t.Errorf("routes: %s", got)
	}
	if rows[0].Hash != hookledger.Hash("go test ./...") || rows[2].Raw == 0 || rows[2].Compressed == 0 || rows[2].Compressed >= rows[2].Raw {
		t.Errorf("%+v %+v", rows[0], rows[2])
	}
}

// Line numbers from an index the file has moved on from would send the agent
// to the wrong code.
func TestPreToolDoesNotAnswerForAFileThatChanged(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	big := filepath.Join(root, "billing", "settle.go")
	src, err := os.ReadFile(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, append([]byte("// moved\n"), src...), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big}); ok {
		t.Errorf("%+v", a)
	}
	if a, ok := preToolUse(t, root, "Grep", map[string]any{"pattern": "Settle"}); ok {
		t.Errorf("%+v", a)
	}
	// The same bytes with another time are the same file.
	if err := os.WriteFile(big, src, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(big, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big}); !ok {
		t.Error("an unchanged file was not answered for")
	}
}

// A caller whose line has moved is as wrong as a definition that has.
func TestGrepIsNotAnsweredWhenACallerChanged(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	writeFiles(t, root, map[string]string{"billing/refund.go": "package billing\n\n// moved\n\n\nfunc RefundCard(amount int) error { return ChargeCard(-amount) }\n"})
	if a, ok := preToolUse(t, root, "Grep", map[string]any{"pattern": "ChargeCard"}); ok {
		t.Errorf("%+v", a)
	}
}

func TestPreToolHonoursTheProjectsDenyRules(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	writeFiles(t, root, map[string]string{".claude/settings.json": `{"permissions":{"deny":["Bash(go test:*)"]}}`})
	if a, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go test ./..."}); ok {
		t.Errorf("rewritten past a deny rule: %+v", a)
	}
	if _, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go vet ./..."}); !ok {
		t.Error("a command no rule names was not wrapped")
	}
}

// Claude Code's project can be another folder than GraphLume's, and its
// configuration directory another than ~/.claude; a deny rule in either counts.
func TestPreToolReadsTheRulesWhereverClaudeDoes(t *testing.T) {
	const deny = `{"permissions":{"deny":["Bash(go test:*)"]}}`
	root := hookProject(t)
	for _, env := range []string{"CLAUDE_PROJECT_DIR", "CLAUDE_CONFIG_DIR"} {
		t.Run(env, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{".claude/settings.json": deny, "settings.json": deny})
			t.Setenv(env, dir)
			if a, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go test ./..."}); ok {
				t.Errorf("rewritten past a deny rule: %+v", a)
			}
		})
	}
}

func TestPreToolPassesWhateverItCannotRead(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	for _, in := range []string{"", "{", "[]", `{"tool_name":"Bash"}`, `{"tool_name":"Read","tool_input":{"file_path":"\u0000"}}`,
		`{"tool_name":"Read","tool_input":{"file_path":"/dev/stdin"}}`, strings.Repeat("[", 100000)} {
		out, errOut, err := runHook(t, root, strings.NewReader(in), "hook", "pre-tool")
		if err != nil || out != "" || errOut != "" {
			t.Errorf("%.40q: %v %q %q", in, err, out, errOut)
		}
	}
	// A broken pipeline.toml wraps nothing.
	writeFiles(t, root, map[string]string{".graphlume/pipeline.toml": "nonsense"})
	if _, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go test"}); ok {
		t.Error("acted on a configuration that could not be read")
	}
}

func TestPreToolOutsideAProjectDoesNothing(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	root := NewRoot()
	var out bytes.Buffer
	root.SetIn(strings.NewReader(preToolEvent(t, dir, "Bash", map[string]any{"command": "go test"})))
	root.SetOut(&out)
	root.SetArgs([]string{"hook", "pre-tool"})
	if err := root.ExecuteContext(context.Background()); err != nil || out.Len() != 0 {
		t.Errorf("%v %q", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, IndexDir)); err == nil {
		t.Error("a .graphlume directory was created in a folder that is not a project")
	}
}

// The index and ledger opened as the hook opens them, with everything but the
// process's own start.
func BenchmarkHookPreTool(b *testing.B) {
	if _, err := exec.LookPath("git"); err != nil {
		b.Skip()
	}
	b.Setenv("GRAPHLUME_CONFIG_HOME", b.TempDir())
	root := b.TempDir()
	var big strings.Builder
	big.WriteString("package m\n\nfunc Settle() {\n" + strings.Repeat("\t_ = 1\n", 300) + "}\n")
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(big.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(b, root, args...); err != nil {
			b.Fatal(err, out)
		}
	}
	for tool, in := range map[string]string{"Bash": `{"command":"go test"}`, "Read": `{"file_path":"a.go"}`, "Grep": `{"pattern":"Settle"}`} {
		b.Run(tool, func(b *testing.B) {
			for b.Loop() {
				_, done := preTool(context.Background(), &Global{Project: root},
					strings.NewReader(`{"cwd":"`+root+`","tool_name":"`+tool+`","tool_input":`+in+`}`))
				done()
			}
		})
	}
}

// The bounds a call runs under come from its context, so a decision past
// its bound fails open: the Read of a long indexed file is let through.
func TestPreToolDecisionBoundFailsOpen(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	big := filepath.Join(root, "billing", "settle.go")
	ctx := context.WithValue(context.Background(), hookTimesKey{},
		hookTimes{input: time.Minute, wall: time.Minute, decide: time.Nanosecond, record: time.Minute})
	out, errOut, err := runHookContext(t, ctx, root, strings.NewReader(preToolEvent(t, root, "Read", map[string]any{"file_path": big})), "hook", "pre-tool")
	if err != nil || errOut != "" || out != "" {
		t.Fatalf("a decision past its bound was not let through: out=%q errOut=%q err=%v", out, errOut, err)
	}
	if _, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big}); !ok {
		t.Fatal("without the bound the same Read was not answered")
	}
}

func TestPreToolFailsOpenQuicklyUnderWriteLock(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	db, err := openWritable(context.Background(), &Global{}, filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	// Hold an exclusive lock on index.db to simulate a contending writer.
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), `BEGIN EXCLUSIVE`); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		_ = conn.Close()
	}()

	start := time.Now()
	big := filepath.Join(root, "billing", "settle.go")
	out, errOut, err := runHook(t, root, strings.NewReader(preToolEvent(t, root, "Read", map[string]any{"file_path": big})), "hook", "pre-tool")
	elapsed := time.Since(start)
	if err != nil || errOut != "" {
		t.Fatalf("unexpected error under lock: err=%v errOut=%q out=%q", err, errOut, out)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("pre-tool took %s under exclusive lock; must fail open well within Claude's 5s timeout", elapsed)
	}
}
