package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/discover"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
)

func TestInitClaude(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	settings := `{
  "permissions": {"allow": ["Bash(ls:*)"]},
  "enabledPlugins": {"x@y": true},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Write", "hooks": [{"type": "command", "command": "mine.sh"}]}
    ]
  }
}
`
	writeFiles(t, root, map[string]string{".claude/settings.json": settings, ".gitignore": "node_modules/\r\n*.log"})
	out, err := run(t, root, "init", "--claude")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := readText(t, filepath.Join(root, ".claude", "settings.json"))
	want := strings.Replace(settings, "}]}\n    ]", "}]},\n      "+`{"matcher": "Bash|Read|Grep|Glob|Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]},
      {"matcher": "^mcp__graphlume__.*$", "hooks": [{"type": "command", "command": "graphlume hook caller", "timeout": 5}]}`+"\n    ],\n    \"PostToolUse\": [{\"matcher\": \"^(Bash|Read|Edit|Write|MultiEdit|mcp__graphlume__.*)$\", \"hooks\": [{\"type\": \"command\", \"command\": \"graphlume hook post-tool\", \"timeout\": 5}]}, {\"matcher\": \"^Bash$\", \"hooks\": [{\"type\": \"command\", \"command\": \"graphlume hook freshness\", \"timeout\": 5}]}],\n    \"SessionStart\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"graphlume hook freshness\", \"timeout\": 5}]}]", 1)
	if got != want {
		t.Errorf("settings.json:\n%s", got)
	}
	if got := readText(t, filepath.Join(root, ".gitignore")); got != "node_modules/\r\n*.log\r\n.graphlume/tee/\r\n" {
		t.Errorf(".gitignore: %q", got)
	}
	if got := readText(t, filepath.Join(root, ".claudeignore")); got != ".graphlume/tee/\n" {
		t.Errorf(".claudeignore: %q", got)
	}
	if got := readText(t, filepath.Join(root, ".graphlume", "pipeline.toml")); got != hookrouter.DefaultFile() {
		t.Errorf("pipeline.toml: %s", got)
	}
	if _, err := os.Stat(hookledger.Path(root)); err != nil {
		t.Error("the ledger was not made")
	}

	// Again, with a pipeline.toml of the user's own: nothing changes.
	writeFiles(t, root, map[string]string{".graphlume/pipeline.toml": "max_output_tokens = 300\n"})
	before := map[string]string{}
	for _, f := range []string{".claude/settings.json", ".gitignore", ".claudeignore", ".graphlume/pipeline.toml"} {
		before[f] = readText(t, filepath.Join(root, f))
	}
	out, err = run(t, root, "init", "--claude")
	if err != nil || !strings.Contains(out, "already set up") {
		t.Errorf("%v\n%s", err, out)
	}
	for f, was := range before {
		if now := readText(t, filepath.Join(root, f)); now != was {
			t.Errorf("%s changed: %q", f, now)
		}
	}
}

func TestInitAllDoesNotRegisterTheHook(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatal(err, out)
	}
	for _, f := range []string{".claude/settings.json", ".claudeignore", ".graphlume/pipeline.toml"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			t.Errorf("init without --claude wrote %s", f)
		}
	}
}

func TestInitClaudeJSON(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	out, err := run(t, root, "--json", "init", "--claude")
	var doc struct {
		Hook []string `json:"claude_hook"`
	}
	if err != nil || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Hook) != 4 {
		t.Errorf("%v %s", err, out)
	}
}

// Everything init --claude writes is the repository's, and a checkout can hold
// a link where it goes.
func TestInitClaudeWritesNothingOutsideTheProject(t *testing.T) {
	for _, name := range []string{".claude/settings.json", ".claude", ".gitignore", ".claudeignore", ".graphlume/pipeline.toml", ".graphlume/hooks.db", ".graphlume"} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			root, outside := isolate(t), t.TempDir()
			target := filepath.Join(outside, "settings.json")
			if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			to := target
			if name == ".claude" || name == ".graphlume" {
				to = outside
			}
			if err := os.Symlink(to, link); err != nil {
				t.Skip("no symbolic links")
			}
			did, err := setupClaudeHook(root)
			if got := readText(t, target); got != "{}" {
				t.Errorf("written through the link: %q", got)
			}
			if name != ".graphlume/pipeline.toml" && name != ".graphlume/hooks.db" && (err == nil || len(did) != 0) {
				t.Errorf("%v %v", did, err)
			}
			if e, _ := os.ReadDir(outside); len(e) != 1 {
				t.Errorf("%d files outside", len(e))
			}
		})
	}
}

func TestInitClaudeRefusesSettingsItCannotRead(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{".claude/settings.json": "// mine\n{}\n"})
	if _, err := run(t, root, "init", "--claude"); err == nil {
		t.Error("a settings file with comments was edited")
	}
	if got := readText(t, filepath.Join(root, ".claude", "settings.json")); got != "// mine\n{}\n" {
		t.Errorf("%q", got)
	}
	for _, f := range []string{".gitignore", ".claudeignore", ".graphlume/pipeline.toml", ".graphlume/hooks.db"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			t.Errorf("%s was written for a setup that failed", f)
		}
	}
}

func checkNamed(t *testing.T, checks []check, name string) check {
	t.Helper()
	for _, c := range checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, checks)
	return check{}
}

// The SessionStart hook `setup --session-hook` writes is checked by doctor and
// removed with GraphLume's other hooks; it was neither.
func TestSessionHookIsCheckedAndRemoved(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	ctx := context.Background()
	found := func(string) (string, error) { return "/bin/graphlume", nil }
	path, changed, err := installSessionHook(root, false)
	if err != nil || !changed {
		t.Fatalf("install: %v %v", changed, err)
	}
	if c := checkNamed(t, hookChecks(ctx, home, root, found), "Claude session hook"); c.Status != "ok" || !strings.Contains(c.Detail, path) {
		t.Errorf("%+v", c)
	}
	missing := func(string) (string, error) { return "", errors.New("no") }
	if c := checkNamed(t, hookChecks(ctx, home, root, missing), "Claude session hook"); c.Status != "warn" || !strings.Contains(c.Detail, "not on PATH") {
		t.Errorf("%+v", c)
	}
	if did := cleanClaudeHooksAt([]string{path}, false); len(did) != 1 {
		t.Fatalf("the session hook was not removed: %v", did)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "agent --guidance") {
		t.Fatalf("still there: %s", data)
	}
	for _, c := range hookChecks(ctx, home, root, found) {
		if c.Name == "Claude session hook" {
			t.Errorf("a removed hook is still reported: %+v", c)
		}
	}
}

func TestDoctorHookChecks(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	found := func(string) (string, error) { return "/bin/graphlume", nil }
	ctx := context.Background()
	checks := hookChecks(ctx, home, root, found)
	if len(checks) != 1 || checks[0].Status != "ok" || !strings.Contains(checks[0].Detail, "not registered") {
		t.Errorf("a project without the hook: %+v", checks)
	}
	// Someone else's hook is none of doctor's business until ours is there too.
	writeFiles(t, home, map[string]string{".claude/settings.json": `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/opt/other/rewriter --token=hunter2"}]}]}}`})
	if checks := hookChecks(ctx, home, root, found); len(checks) != 1 || checks[0].Status != "ok" {
		t.Errorf("%+v", checks)
	}
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatal(err, out)
	}
	checks = hookChecks(ctx, home, root, found)
	for _, name := range []string{"Claude hook", "hook ledger", "tee ignore rules"} {
		if c := checkNamed(t, checks, name); c.Status != "ok" {
			t.Errorf("%+v", c)
		}
	}
	if c := checkNamed(t, checks, "hook ledger"); !strings.Contains(c.Detail, "WAL") {
		t.Errorf("%+v", c)
	}
	other := checkNamed(t, checks, "other Bash hooks")
	if other.Status != "warn" || !strings.Contains(other.Detail, "rewriter in "+filepath.Join(home, ".claude", "settings.json")) || strings.Contains(other.Detail, "hunter2") {
		t.Errorf("%+v", other)
	}

	writeFiles(t, home, map[string]string{".claude/settings.json": `{"hooks":{"PreToolUse":[{"matcher":"Write|Edit","hooks":[{"type":"command","command":"fmt.sh"}]}]},"permissions":{"allow":["Bash(graphlume:*)"]}}`})
	checks = hookChecks(ctx, home, root, func(string) (string, error) { return "", errors.New("no") })
	for _, c := range checks {
		if c.Name == "other Bash hooks" {
			t.Errorf("a hook that is not for Bash: %+v", c)
		}
	}
	if c := checkNamed(t, checks, "Claude hook"); c.Status != "warn" || !strings.Contains(c.Detail, "not on PATH") {
		t.Errorf("%+v", c)
	}
	if c := checkNamed(t, checks, "hook permissions"); c.Status != "warn" {
		t.Errorf("%+v", c)
	}

	writeFiles(t, root, map[string]string{".claudeignore": "", ".graphlume/pipeline.toml": "nonsense"})
	if err := os.WriteFile(hookledger.Path(root), []byte("not a database, and long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Remove(hookledger.Path(root) + ext)
	}
	checks = hookChecks(ctx, home, root, found)
	for _, name := range []string{"tee ignore rules", "hook configuration", "hook ledger"} {
		if c := checkNamed(t, checks, name); c.Status != "warn" || c.Remedy == "" {
			t.Errorf("%+v", c)
		}
	}
	writeFiles(t, root, map[string]string{".claude/settings.local.json": "{"})
	if checks := hookChecks(ctx, home, root, found); len(checks) != 1 || checks[0].Status != "warn" {
		t.Errorf("settings that cannot be read: %+v", checks)
	}
	for _, args := range [][]string{{"doctor"}, {"doctor", "--claude"}} {
		if out, _ := run(t, root, args...); !strings.Contains(out, "Claude hook") {
			t.Errorf("%v says nothing of the hook:\n%s", args, out)
		}
	}
}

func TestCleanAgentsTakesOutTheHook(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	path := filepath.Join(root, ".claude", "settings.json")
	mine := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"mine.sh"}]}]}}`
	writeFiles(t, root, map[string]string{".claude/settings.json": mine})
	if _, err := claudeconfig.Edit(path, claudeconfig.SetHook); err != nil {
		t.Fatal(err)
	}
	with := readText(t, path)
	for dryRun, want := range map[bool]string{true: with, false: mine} {
		if dryRun {
			actions, err := cleanAgentConfigs(home, root, true)
			if err != nil || !strings.Contains(strings.Join(actions, "\n"), "Claude Code hook ("+path+")") || readText(t, path) != want {
				t.Errorf("dry run: %v %v", actions, err)
			}
		}
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil || readText(t, path) != mine {
		t.Errorf("%v %s", err, readText(t, path))
	}
}

func TestGainCommand(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	out, err := run(t, root, "gain")
	if err != nil || !strings.Contains(out, "Nothing saved yet") {
		t.Errorf("%v %s", err, out)
	}
	if _, err := os.Stat(hookledger.Path(root)); err == nil {
		t.Error("gain created a ledger")
	}
	ctx, code, now := context.Background(), 0, time.Now()
	for _, r := range []hookledger.Row{
		{Time: now, Tool: "Bash", Hash: hookledger.Hash("a"), Route: hookledger.RouteWrap, Raw: 40000, Compressed: 4000, ExitCode: &code},
		{Time: now, Tool: "Read", Hash: hookledger.Hash("b"), Route: hookledger.RouteRead, Raw: 20000, Compressed: 1000},
		{Time: now.AddDate(0, 0, -20), Tool: "Read", Hash: hookledger.Hash("b"), Route: hookledger.RouteRead, Raw: 99999, Compressed: 1},
	} {
		hookledger.Record(ctx, root, r)
	}
	out, err = run(t, root, "--json", "gain")
	var g discover.Gain
	if err != nil || json.Unmarshal([]byte(out), &g) != nil {
		t.Fatalf("%v %s", err, out)
	}
	// The command's 40,000 bytes count up to what Claude Code would have shown.
	if g.TotalSaved != (hookledger.WrapMaxBytes+15000)/4 || g.Wrap.Events != 1 || g.Read.Raw != 20000 || g.Days != 7 || g.MCP != nil {
		t.Errorf("%+v", g)
	}
	// As a server records it: beside the answer, and written once it closes.
	w := &sparedWriter{root: root}
	w.add(ctx, devmcp.SparedAnswer{Path: "a.go", FileBytes: 8000, FileLines: 200, Shown: 400})
	w.wait()
	must(t, recordSpared(ctx, root, devmcp.SparedAnswer{Kept: true, Shown: 2000}))
	must(t, recordSpared(ctx, root, devmcp.SparedAnswer{Kept: true, OfAnswer: true, Shown: 600}))
	out, err = run(t, root, "--json", "gain")
	if err != nil || json.Unmarshal([]byte(out), &g) != nil {
		t.Fatalf("%v %s", err, out)
	}
	if g.TotalSaved != (hookledger.WrapMaxBytes+13000)/4 || g.ReadBack.Compressed != 2000 || g.Symbols.Events != 1 || g.Symbols.Saved != 7000/4 {
		t.Errorf("with the MCP answers: %+v", g)
	}
	out, err = run(t, root, "gain", "--days", "30")
	if err != nil || !strings.Contains(out, "kept output read back") || !strings.Contains(out, "read_symbol (not added): 1 answers") {
		t.Errorf("%v %s", err, out)
	}
	if err != nil || !strings.Contains(out, "wrapped commands") || !strings.Contains(out, "upper bound") {
		t.Errorf("%v %s", err, out)
	}
	for _, bad := range []string{"0", "-1", "91"} {
		if _, err := run(t, root, "gain", "--days", bad); err == nil {
			t.Errorf("--days %s was accepted", bad)
		}
	}
}

func TestDiscoverCommand(t *testing.T) {
	home := isolateHome(t)
	root := hookProject(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	out, err := run(t, root, "discover")
	if err != nil || !strings.Contains(out, "No Claude Code transcripts") {
		t.Errorf("%v %s", err, out)
	}
	// What the hook recorded in this project is matched to the transcript.
	if _, ok := preToolUse(t, root, "Bash", map[string]any{"command": "go vet ./..."}); !ok {
		t.Fatal("not wrapped")
	}
	big := filepath.Join(root, "billing", "settle.go")
	event := func(id, tool string, input map[string]any, result string) string {
		a, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "timestamp": time.Now(), "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}}}})
		b, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "timestamp": time.Now(), "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}})
		return string(a) + "\n" + string(b) + "\n"
	}
	noise := strings.Repeat("=== RUN   TestA\n--- PASS: TestA (0.00s)\n", 400)
	writeFiles(t, home, map[string]string{".claude/projects/" + discover.Encode(root) + "/sess-1.jsonl": event("1", "Bash", map[string]any{"command": "go vet ./..."}, noise) +
		"{corrupt\n" + event("2", "Bash", map[string]any{"command": "cargo bench"}, noise) +
		event("3", "Read", map[string]any{"file_path": big}, strings.Repeat("line of the file\n", 400)) +
		event("4", "Grep", map[string]any{"pattern": "ChargeCard"}, strings.Repeat("x.go:1: ChargeCard\n", 200)) +
		event("5", "Grep", map[string]any{"pattern": "ChargeCard"}, strings.Repeat("x.go:1: ChargeCard\n", 200))})
	out, err = run(t, root, "discover", "--since", "1d", "--repo", root)
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"1. Already Optimized via GraphLume Hooks\n   1 verified: 1 commands", "2. Missed Shell Compression Opportunities", `add "cargo bench" to wrap_commands`,
		"3. Missed AST Navigation Opportunities", "billing/settle.go", "repeated grep", "ChargeCard", "1 lines could not be read"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "go vet") {
		t.Errorf("a rewritten command was reported as missed:\n%s", out)
	}
	out, err = run(t, root, "--json", "discover")
	var rep discover.Report
	if err != nil || json.Unmarshal([]byte(out), &rep) != nil || rep.Already.Commands != 1 || len(rep.Shell) != 1 || len(rep.Navigation) != 2 {
		t.Errorf("%v %s", err, out)
	}
	for _, args := range [][]string{{"--since", "yesterday"}, {"--repo", filepath.Join(root, "none")}} {
		if _, err := run(t, root, append([]string{"discover"}, args...)...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestDoctorNamesNoSecretOfAHook(t *testing.T) {
	parallelTest(t)
	for cmd, want := range map[string]string{"API_TOKEN=hunter2 ./guard.sh --key=hunter2": "guard.sh", "/opt/x/guard": "guard", "": "a command",
		"A=hunter2": "a command", `"$(echo hunter2)" x`: "a command", "sh -c 'x'": "sh", strings.Repeat("hunter2", 20): "a command"} {
		if got := hookProgram(cmd); got != want {
			t.Errorf("%q is named %q", cmd, got)
		}
	}
}

// TestDiscoverKnowsWhetherTheHookIsRegistered: with nothing recorded yet,
// discover tells a project that registered the hook to restart Claude Code,
// not to register it again.
func TestDiscoverKnowsWhetherTheHookIsRegistered(t *testing.T) {
	home := isolateHome(t)
	root := hookProject(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	use, _ := json.Marshal(map[string]any{"sessionId": "s", "timestamp": time.Now(), "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "id": "1", "name": "Bash", "input": map[string]any{"command": "git diff"}}}}})
	res, _ := json.Marshal(map[string]any{"sessionId": "s", "timestamp": time.Now(), "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "1", "content": strings.Repeat("+ a changed line of code\n", 400)}}}})
	writeFiles(t, home, map[string]string{".claude/projects/" + discover.Encode(root) + "/s.jsonl": string(use) + "\n" + string(res) + "\n"})

	out, err := run(t, root, "discover")
	if err != nil || !strings.Contains(out, "none (register the hook with: graphlume init --claude)") ||
		!strings.Contains(out, "register the hook (graphlume init --claude)") {
		t.Errorf("unregistered: %v\n%s", err, out)
	}
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatal(err, out)
	}
	out, err = run(t, root, "discover")
	if err != nil || strings.Contains(out, "register the hook") || !strings.Contains(out, "restart Claude Code") {
		t.Errorf("registered: %v\n%s", err, out)
	}
	out, err = run(t, root, "--json", "discover")
	var rep discover.Report
	if err != nil || json.Unmarshal([]byte(out), &rep) != nil || !rep.HookRegistered {
		t.Errorf("json: %v %s", err, out)
	}
}

func TestInitClaudeHookMCPInstallsTheMCPForm(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init", "--claude", "--hook=mcp"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := claudeconfig.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	pre, err := claudeconfig.PreToolHooks(data)
	if err != nil || len(pre) != 2 || !pre[0].MCP || !pre[1].OursCaller() {
		t.Fatalf("pre-tool hooks %+v %v", pre, err)
	}
	if !residentHookInstalled(root) {
		t.Error("serve would not offer hook_pre_tool for this project")
	}
	// Back to the command form: never both.
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, _ = claudeconfig.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if pre, _ = claudeconfig.PreToolHooks(data); len(pre) != 2 || pre[0].MCP || pre[1].MCP {
		t.Errorf("after plain --claude: %+v", pre)
	}
	if out, err := run(t, root, "init", "--claude", "--hook=bogus"); err == nil {
		t.Errorf("--hook=bogus accepted:\n%s", out)
	}
}
