package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSetupDryRun(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	g := &Global{Project: dir}
	cmd := newSetupCmd(g)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--dry-run"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("setup --dry-run failed: %v", err)
	}

	dbPath := filepath.Join(dir, IndexDir, IndexFile)
	if _, err := os.Stat(dbPath); err == nil {
		t.Fatalf("dry-run should not create %s", dbPath)
	}
	agentsMD := filepath.Join(dir, "AGENTS.md")
	if _, err := os.Stat(agentsMD); err == nil {
		t.Fatalf("dry-run should not create %s", agentsMD)
	}
	if !bytes.Contains(out.Bytes(), []byte("[dry-run]")) {
		t.Errorf("expected dry-run output to indicate dry-run, got:\n%s", out.String())
	}
}

func TestSetupExecution(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	goFile := filepath.Join(dir, "calc.go")
	if err := os.WriteFile(goFile, []byte("package calc\n\nfunc Add(a, b int) int { return a + b }\n"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	g := &Global{Project: dir}
	cmd := newSetupCmd(g)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("setup failed: %v\nstderr: %s", err, errOut.String())
	}

	dbPath := filepath.Join(dir, IndexDir, IndexFile)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("expected index.db to exist at %s: %v", dbPath, err)
	}

	agentsMD := filepath.Join(dir, "AGENTS.md")
	if _, err := os.Stat(agentsMD); err == nil {
		t.Fatalf("setup created AGENTS.md without --agents-md")
	}
	if !bytes.Contains(out.Bytes(), []byte(agentsMDSkipped)) {
		t.Errorf("setup does not say AGENTS.md was skipped:\n%s", out.String())
	}
}

func TestSetupJSON(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	g := &Global{Project: dir, JSON: true}
	cmd := newSetupCmd(g)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--no-index", "--no-rules"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("setup failed: %v\nstderr: %s", err, errOut.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("expected valid JSON, got: %s\nerr: %v", out.String(), err)
	}
	if payload["index_path"] == "" {
		t.Errorf("expected non-empty index_path in json payload")
	}
}

// TestSetupJSONIsOneDocumentWithIndexAndRules: the CLI audit found setup
// --json printing "guidance already present in AGENTS.md" and the index and
// resolve steps' own JSON documents on stdout before setup's, so stdout did
// not parse. Each run, first and repeated, prints exactly one document.
func TestSetupJSONIsOneDocumentWithIndexAndRules(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calc.go"), []byte("package calc\n\nfunc Add(a, b int) int { return a + b }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{"first", "second"} {
		g := &Global{Project: dir, JSON: true}
		cmd := newSetupCmd(g)
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs([]string{})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s setup: %v\nstderr: %s", run, err, errOut.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("%s run: stdout is not one JSON document: %v\n%s", run, err, out.String())
		}
		if _, ok := payload["index"].(map[string]any); !ok {
			t.Errorf("%s run: the index step's result is not nested: %v", run, payload["index"])
		}
	}
}

func TestSetupSessionHookFlag(t *testing.T) {
	run := func(args ...string) (string, string, error) {
		cmd := newSetupCmd(&Global{Project: t.TempDir()})
		var out, errOut bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&errOut)
		cmd.SetArgs(append([]string{"--dry-run", "--no-index", "--no-rules"}, args...))
		err := cmd.Execute()
		return out.String(), errOut.String(), err
	}
	const want = "Would add a SessionStart hook"

	out, errOut, err := run("--session-hook")
	if err != nil || !bytes.Contains([]byte(out), []byte(want)) {
		t.Fatalf("--session-hook: err=%v out=%s", err, out)
	}
	if bytes.Contains([]byte(errOut), []byte("deprecated")) {
		t.Errorf("--session-hook must not warn, got %q", errOut)
	}

	out, errOut, err = run("--hooks")
	if err != nil || !bytes.Contains([]byte(out), []byte(want)) {
		t.Fatalf("--hooks alias: err=%v out=%s", err, out)
	}
	// cobra prints the deprecation notice on the command's out stream.
	if !bytes.Contains([]byte(out+errOut), []byte("use --session-hook")) {
		t.Errorf("--hooks must warn and name --session-hook, got %q", out+errOut)
	}

	out, _, err = run("--hooks", "--session-hook")
	if err != nil || !bytes.Contains([]byte(out), []byte(want)) {
		t.Fatalf("both flags: err=%v out=%s", err, out)
	}

	if f := newSetupCmd(&Global{}).Flags().Lookup("hooks"); f == nil || !f.Hidden {
		t.Errorf("--hooks must stay as a hidden deprecated alias")
	}
}

func TestSetupSkillsOptIn(t *testing.T) {
	run := func(args ...string) string {
		dir := t.TempDir()
		cmd := newSetupCmd(&Global{Project: dir})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--no-index", "--no-rules", "--local"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("setup %v: %v\n%s", args, err, out.String())
		}
		return dir
	}
	claude := func(dir string) string {
		return filepath.Join(dir, ".claude", "skills", "graphlume-impact", "SKILL.md")
	}
	if _, err := os.Stat(claude(run())); err == nil {
		t.Errorf("skills installed without --skills")
	}
	dir := run("--skills")
	for _, p := range []string{
		claude(dir),
		filepath.Join(dir, ".cursor", "rules", "graphlume-pr-review.mdc"),
		filepath.Join(dir, ".factory", "skills", "graphlume-debug", "SKILL.md"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("--skills: %v", err)
		}
	}
	dry := t.TempDir()
	cmd := newSetupCmd(&Global{Project: dry})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetArgs([]string{"--dry-run", "--no-index", "--no-rules", "--local", "--skills"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(claude(dry)); err == nil {
		t.Errorf("dry run wrote skills")
	}
}

// A project whose .claude/skills is a link to a folder outside it (content a
// repository can carry) had the skill files read and written through the
// link: outside any git repository nothing refused the write, so setup
// --skills put files wherever the link led.
func TestInstallSkillsRefusesALinkLeadingOutOfTheProject(t *testing.T) {
	parallelTest(t)
	root, outside := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".claude", "skills")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if _, err := installSkills(root, false); err == nil {
		t.Error("installSkills followed a link out of the project without an error")
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("files were written outside the project, through the link: %v", entries)
	}
}

func TestSetupSubagentOptIn(t *testing.T) {
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := newSetupCmd(&Global{Project: dir})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--no-index", "--no-rules", "--local"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("setup %v: %v\n%s", args, err, out.String())
		}
	}
	dst := func(dir string) string { return filepath.Join(dir, ".claude", "agents", "graphlume-explorer.md") }

	off := t.TempDir()
	run(off)
	if _, err := os.Stat(dst(off)); err == nil {
		t.Errorf("subagent installed without --subagent")
	}

	dry := t.TempDir()
	run(dry, "--dry-run", "--subagent")
	if _, err := os.Stat(dst(dry)); err == nil {
		t.Errorf("--dry-run wrote the subagent")
	}

	dir := t.TempDir()
	run(dir, "--subagent")
	b, err := os.ReadFile(dst(dir))
	if err != nil || !bytes.Contains(b, []byte("name: graphlume-explorer")) {
		t.Fatalf("--subagent: err=%v body=%q", err, b)
	}
	if err := os.WriteFile(dst(dir), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(dir, "--subagent")
	if b, _ := os.ReadFile(dst(dir)); string(b) != "mine" {
		t.Errorf("setup replaced an existing subagent file")
	}
}

func TestSetupPluginOptIn(t *testing.T) {
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := newSetupCmd(&Global{Project: dir})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--no-index", "--no-rules", "--local"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("setup %v: %v\n%s", args, err, out.String())
		}
	}
	manifest := func(dir string) string {
		return filepath.Join(dir, ".graphlume", "claude-plugin", ".claude-plugin", "plugin.json")
	}
	off := t.TempDir()
	run(off)
	if _, err := os.Stat(manifest(off)); err == nil {
		t.Errorf("plugin written without --plugin")
	}
	dir := t.TempDir()
	run(dir, "--plugin")
	if _, err := os.Stat(manifest(dir)); err != nil {
		t.Errorf("--plugin: %v", err)
	}
}
