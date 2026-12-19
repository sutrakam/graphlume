package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var testSpec = agentServerSpec{Name: "graphlume", Command: "graphlume", Args: []string{"--project", "/repo", "serve"}}

// isolateHome points every environment variable the client paths read at a
// temporary home, so a test never touches the real one.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("KIMI_CODE_HOME", filepath.Join(home, ".kimi-code"))
	return home
}

func TestMergeJSONKeyUsesEachClientsKeyAndKeepsTheRest(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		key   string
		entry func(agentServerSpec) map[string]any
		check func(t *testing.T, e map[string]any)
	}{
		{"mcpServers", stdioEntry, func(t *testing.T, e map[string]any) {
			if e["command"] != "graphlume" {
				t.Errorf("command = %v", e["command"])
			}
		}},
		{"servers", typedStdioEntry, func(t *testing.T, e map[string]any) {
			if e["type"] != "stdio" {
				t.Errorf("VS Code entry needs type stdio, got %v", e["type"])
			}
		}},
		{"context_servers", stdioEntry, nil},
		{"amp.mcpServers", stdioEntry, nil},
		{"mcp", kiloEntry, func(t *testing.T, e map[string]any) {
			cmd, _ := e["command"].([]any)
			if len(cmd) != 4 || cmd[0] != "graphlume" || cmd[3] != "serve" {
				t.Errorf("Kilo command must be one array of command and args, got %v", e["command"])
			}
		}},
		{"mcpServers", copilotCLIEntry, func(t *testing.T, e map[string]any) {
			if e["type"] != "local" || e["tools"] == nil {
				t.Errorf("Copilot CLI entry needs type local and tools, got %v", e)
			}
		}},
	}
	for _, c := range cases {
		existing := []byte(`{"theme":"dark","` + c.key + `":{"other":{"command":"x"}}}`)
		out, err := mergeJSONKey(existing, c.key, "graphlume", c.entry(testSpec))
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("%s: output is not JSON: %v", c.key, err)
		}
		if doc["theme"] != "dark" {
			t.Errorf("%s: an unrelated setting was dropped", c.key)
		}
		servers := doc[c.key].(map[string]any)
		if _, ok := servers["other"]; !ok {
			t.Errorf("%s: another server was dropped", c.key)
		}
		entry, ok := servers["graphlume"].(map[string]any)
		if !ok {
			t.Fatalf("%s: graphlume entry missing: %s", c.key, out)
		}
		if c.check != nil {
			c.check(t, entry)
		}
		again, err := mergeJSONKey(out, c.key, "graphlume", c.entry(testSpec))
		if err != nil || !bytes.Equal(again, out) {
			t.Errorf("%s: a second run changed the file", c.key)
		}
	}
}

func TestMergeJSONKeyRefusesJSONWithComments(t *testing.T) {
	parallelTest(t)
	jsonc := []byte("{\n  // my servers\n  \"context_servers\": {}\n}\n")
	if _, err := mergeJSONKey(jsonc, "context_servers", "graphlume", stdioEntry(testSpec)); err == nil {
		t.Fatal("a file with comments was accepted; it would be rewritten without them")
	}
	if _, err := mergeJSONKey([]byte(`{"mcpServers":[]}`), "mcpServers", "graphlume", stdioEntry(testSpec)); err == nil {
		t.Fatal("a non-object mcpServers was accepted")
	}
}

func TestMergeCodexTOMLAppendsAndReplacesOnlyItsTable(t *testing.T) {
	parallelTest(t)
	existing := []byte("model = \"gpt-5\"\n\n[mcp_servers.other]\ncommand = \"other\"\n")
	out := string(mergeCodexTOML(existing, testSpec))
	if !strings.HasPrefix(out, "model = \"gpt-5\"\n\n[mcp_servers.other]\ncommand = \"other\"\n") {
		t.Fatalf("existing settings changed:\n%s", out)
	}
	want := "[mcp_servers.graphlume]\ncommand = \"graphlume\"\nargs = [\"--project\", \"/repo\", \"serve\"]\n"
	if !strings.Contains(out, want) {
		t.Fatalf("graphlume table missing:\n%s", out)
	}

	// A second run with a new path replaces the table, keeping what follows it.
	withTail := out + "\n[profiles.fast]\nmodel = \"x\"\n"
	moved := testSpec
	moved.Args = []string{"--project", "/elsewhere", "serve"}
	out2 := string(mergeCodexTOML([]byte(withTail), moved))
	if strings.Count(out2, "[mcp_servers.graphlume]") != 1 || !strings.Contains(out2, "/elsewhere") || strings.Contains(out2, "\"/repo\"") {
		t.Fatalf("the graphlume table was not replaced in place:\n%s", out2)
	}
	if !strings.Contains(out2, "[profiles.fast]\nmodel = \"x\"") || !strings.Contains(out2, "[mcp_servers.other]") {
		t.Fatalf("a table after or before graphlume was lost:\n%s", out2)
	}
	if string(mergeCodexTOML([]byte(out2), moved)) != out2 {
		t.Error("a second identical run changed the file")
	}
}

func TestMergeGooseYAMLKeepsOtherExtensionsAndComments(t *testing.T) {
	parallelTest(t)
	existing := []byte("# my goose\nGOOSE_PROVIDER: openai\nextensions:\n  developer:\n    enabled: true\n    type: builtin\n")
	out, err := mergeGooseYAML(existing, testSpec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "# my goose") {
		t.Errorf("a comment was dropped:\n%s", out)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["GOOSE_PROVIDER"] != "openai" {
		t.Errorf("an unrelated key was dropped:\n%s", out)
	}
	ext := doc["extensions"].(map[string]any)
	if _, ok := ext["developer"]; !ok {
		t.Errorf("another extension was dropped:\n%s", out)
	}
	c := ext["graphlume"].(map[string]any)
	if c["cmd"] != "graphlume" || c["type"] != "stdio" || c["enabled"] != true {
		t.Errorf("graphlume extension is wrong: %v", c)
	}
	again, err := mergeGooseYAML(out, testSpec)
	if err != nil || !bytes.Equal(again, out) {
		t.Errorf("a second run changed the file:\n%s\n---\n%s", out, again)
	}
	if _, err := mergeGooseYAML([]byte("- a list\n"), testSpec); err == nil {
		t.Error("a config that is not a mapping was accepted")
	}
}

func TestContinueYAMLIsAStandaloneV1File(t *testing.T) {
	parallelTest(t)
	out, err := continueYAML(testSpec)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["schema"] != "v1" || doc["name"] == nil || doc["version"] == nil {
		t.Errorf("a standalone Continue file needs name, version and schema v1: %s", out)
	}
	servers := doc["mcpServers"].([]any)
	if s := servers[0].(map[string]any); s["command"] != "graphlume" || s["type"] != "stdio" {
		t.Errorf("server entry is wrong: %v", s)
	}
}

func TestInstallClientsWritesEveryClientAndIsIdempotent(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()

	results, err := installClients(home, root, testSpec, true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	for _, r := range results {
		if r.Action == "manual" {
			t.Errorf("%s needed a manual step on a clean home: %s", r.Client, r.Note)
		}
		if r.Action == "created" {
			created++
			if _, err := os.Stat(r.Path); err != nil {
				t.Errorf("%s reported created but %s does not exist", r.Client, r.Path)
			}
			if !strings.HasPrefix(r.Path, home) && !strings.HasPrefix(r.Path, root) {
				t.Errorf("%s wrote outside the test home: %s", r.Client, r.Path)
			}
		}
	}
	if created < 25 {
		t.Errorf("created %d client configs, want every supported client (25 or more)", created)
	}

	again, err := installClients(home, root, testSpec, true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range again {
		if r.Action != "unchanged" {
			t.Errorf("second run: %s was %s, want unchanged", r.Client, r.Action)
		}
	}
}

func TestInstallClientsSkipsUndetectedAndSurvivesABadFile(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()

	// Cursor is installed with a normal config; Zed has comments GraphLume
	// must not rewrite.
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	zed := filepath.Join(home, ".config", "zed", "settings.json")
	if err := os.MkdirAll(filepath.Dir(zed), 0o755); err != nil {
		t.Fatal(err)
	}
	jsonc := "{\n  // theme\n  \"theme\": \"One Dark\"\n}\n"
	if err := os.WriteFile(zed, []byte(jsonc), 0o600); err != nil {
		t.Fatal(err)
	}

	results, err := installClients(home, root, testSpec, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]installResult{}
	for _, r := range results {
		byName[r.Client] = r
	}
	if byName["Cursor"].Action != "created" {
		t.Errorf("Cursor = %+v, want created", byName["Cursor"])
	}
	if z, ok := byName["Zed"]; ok {
		if z.Action != "manual" {
			t.Errorf("Zed with comments = %+v, want a manual step", z)
		}
		got, _ := os.ReadFile(zed)
		if string(got) != jsonc {
			t.Error("Zed's commented settings were rewritten")
		}
	}
	if byName["Goose"].Action != "skipped" {
		t.Errorf("an undetected client was written: %+v", byName["Goose"])
	}
}

func TestInstallDryRunWritesNothing(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	if _, err := installClients(home, root, testSpec, true, true, false, nil); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("a dry run wrote into the home directory: %v", entries)
	}
}

func TestInstallClientsLocalOnlyWritesOnlyProjectFiles(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()

	results, err := installClients(home, root, testSpec, true, false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one project-scoped client")
	}
	for _, r := range results {
		if !strings.HasPrefix(r.Path, root) {
			t.Errorf("local-only install targeted non-root file: %s (%s)", r.Path, r.Client)
		}
	}
	// Verify home directory remained completely pristine
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("local-only install wrote into the home directory: %v", entries)
	}
}

func TestEverySupportedClientHasDocs(t *testing.T) {
	parallelTest(t)
	for _, c := range mcpClients("/h", "/r") {
		if c.Docs == "" || c.Path == "" {
			t.Errorf("%s needs a documented path and a docs link", c.Name)
		}
		if c.Format == fmtJSONMap && (c.Key == "" || c.Entry == nil) {
			t.Errorf("%s is a JSON client without a key or entry shape", c.Name)
		}
	}
	for _, m := range manualClients() {
		if m.Docs == "" || m.Step(testSpec) == "" {
			t.Errorf("%s needs a docs link and a manual step", m.Name)
		}
	}
}

func TestRulesUpdateExistingAgentFilesAndWriteCLIGuidanceForAider(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	for _, name := range []string{"CLAUDE.md", "GEMINI.md", "CONVENTIONS.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("# notes\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := injectAgentGuidance(cmd, root, false, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "GEMINI.md"} {
		b, _ := os.ReadFile(filepath.Join(root, name))
		if !strings.Contains(string(b), agentGuidanceOpen) {
			t.Errorf("%s has no guidance", name)
		}
	}
	conv, _ := os.ReadFile(filepath.Join(root, "CONVENTIONS.md"))
	if !strings.Contains(string(conv), cliGuidanceOpen) || !strings.HasPrefix(string(conv), "# notes\n") {
		t.Errorf("CONVENTIONS.md should keep its content and gain the command-line block:\n%s", conv)
	}
}

func TestShellWordRoundTripsThroughAShell(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell quoting")
	}
	for _, in := range []string{"plain", "/a b/c", "it's", `{"x":["--project","/o'k"]}`, "", "$HOME `x`"} {
		out, err := exec.Command("sh", "-c", "printf %s "+shellWord(in)).Output()
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if string(out) != in {
			t.Errorf("shellWord(%q) came back as %q", in, out)
		}
	}
	if got := shellWord("/usr/bin/graphlume"); got != "/usr/bin/graphlume" {
		t.Errorf("a safe word should stay unquoted, got %s", got)
	}
}

func TestManualStepsQuoteAProjectPathWithSpaces(t *testing.T) {
	parallelTest(t)
	spec := agentServerSpec{Name: "graphlume", Command: "graphlume", Args: []string{"--project", "/My Repos/it's here", "serve"}}
	for _, m := range manualClients() {
		step := m.Step(spec)
		if strings.Contains(step, " /My Repos/") {
			t.Errorf("%s: path with spaces is not quoted: %s", m.Name, step)
		}
	}
}

// A project's own MCP config is committed by teams, so it carries no path of
// this machine: no --project, and the audit log relative to the project.
func TestProjectConfigCarriesNoLocalPath(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "install", "--local", "--create", "--no-rules"); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(root, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(root)
	if strings.Contains(string(b), root) || (real != "" && strings.Contains(string(b), real)) {
		t.Fatalf(".mcp.json names this machine's project path:\n%s", b)
	}
	if !strings.Contains(string(b), ".graphlume/audit.jsonl") || strings.Contains(string(b), "--project") {
		t.Fatalf(".mcp.json should name the audit log relative to the project and no --project:\n%s", b)
	}
	// The user-level spec still drops the project, and the relative audit
	// path resolves against the project root when serve opens it.
	if got := projectLevelSpec(agentServerSpec{Args: []string{"--project", root, "serve", "--audit-log", filepath.Join(root, ".graphlume", "audit.jsonl")}}, root); strings.Join(got.Args, " ") != "serve --audit-log .graphlume/audit.jsonl" {
		t.Fatalf("projectLevelSpec = %v", got.Args)
	}
}

// A desktop client does not start from a shell, so a bare `graphlume` in its
// user-level entry is not found when its PATH lacks the folder of the binary.
func TestGUIClientEntryUsesAbsolutePath(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	shim := "/opt/homebrew/bin/graphlume"
	old := ownExecutable
	ownExecutable = func() (string, error) { return shim, nil }
	t.Cleanup(func() { ownExecutable = old })

	results, err := installClients(home, root, testSpec, true, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	gui := map[string]bool{"Claude Desktop": true, "Antigravity": true, "LM Studio": true, "Goose": true, "Junie (JetBrains)": true}
	seen := 0
	for _, r := range results {
		b, err := os.ReadFile(r.Path)
		if err != nil || r.Action == "manual" || r.Action == "skipped" {
			continue
		}
		text := string(b)
		switch {
		case gui[r.Client]:
			seen++
			if !strings.Contains(text, shim) {
				t.Errorf("%s: entry does not name %s:\n%s", r.Client, shim, text)
			}
		case r.Client == "Cursor":
			if strings.Contains(text, shim) || !strings.Contains(text, `"graphlume"`) {
				t.Errorf("Cursor (a terminal-started client) must keep the bare name:\n%s", text)
			}
		}
	}
	if seen != len(gui) {
		t.Errorf("checked %d GUI clients, want %d", seen, len(gui))
	}
}

// Cursor takes at most 40 tools from all its servers, so its entry names the
// standard profile when install was not given one; a profile the user chose
// is kept.
func TestCursorDefaultsToStandard(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	if _, err := installClients(home, root, testSpec, true, false, false, []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(home, ".cursor", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"--profile"`) || !strings.Contains(string(b), `"standard"`) {
		t.Fatalf("Cursor's entry does not name the standard profile:\n%s", b)
	}

	home2 := isolateHome(t)
	spec := testSpec
	spec.Args = append(append([]string{}, testSpec.Args...), "--profile", "minimal")
	if _, err := installClients(home2, root, spec, true, false, false, []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(home2, ".cursor", "mcp.json"))
	if strings.Contains(string(b), "standard") || !strings.Contains(string(b), "minimal") {
		t.Fatalf("an explicit profile must win:\n%s", b)
	}
}

func TestProfileOverLimitWarns(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	spec := testSpec
	spec.Args = append(append([]string{}, testSpec.Args...), "--profile", "full")
	results, err := installClients(home, root, spec, true, false, false, []string{"cursor"})
	if err != nil {
		t.Fatal(err)
	}
	var note string
	for _, r := range results {
		if r.Client == "Cursor" {
			note = r.Note
		}
	}
	if !strings.Contains(note, "limit of 40") {
		t.Fatalf("no tool-limit warning for the full profile on Cursor: %q", note)
	}
	var sb strings.Builder
	printInstallResults(&sb, results, false)
	if !strings.Contains(sb.String(), "warning: ") {
		t.Fatalf("the warning is not printed:\n%s", sb.String())
	}
	if w := toolLimitWarning(mcpClient{ToolLimit: 40}, "standard"); w != "" {
		t.Fatalf("standard fits in 40: %q", w)
	}
	if got := clientToolLimitChecks(root, 60, "full"); len(got) == 0 {
		t.Log("no Cursor detected in the temp home: nothing to warn about")
	}
	writeFiles(t, home, map[string]string{".cursor/mcp.json": `{}`})
	if got := clientToolLimitChecks(root, 60, "full"); len(got) != 1 || got[0].Status != "warn" {
		t.Fatalf("doctor check = %+v", got)
	}
}

// Clients whose documented hook input and output are Claude Code's get the
// read and search interception, written into their own settings file beside
// what is already there.
func TestHookInstalledForSupportedClients(t *testing.T) {
	fixtures := map[string]struct {
		client, file, existing string
	}{
		"Factory Droid": {"droid", ".factory/settings.json", `{"model": "x", "hooks": {"PostToolUse": []}, "big": 12345678901234567890}`},
	}
	for name, fx := range fixtures {
		t.Run(name, func(t *testing.T) {
			home := isolateHome(t)
			writeFiles(t, home, map[string]string{fx.file: fx.existing})
			results, err := installClients(home, t.TempDir(), testSpec, true, false, false, []string{fx.client})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(home, fx.file))
			s := string(b)
			if !strings.Contains(s, "graphlume hook pre-tool") || !strings.Contains(s, "Read|Grep") || !strings.Contains(s, "12345678901234567890") || !strings.Contains(s, `"model": "x"`) {
				t.Fatalf("hook not registered, or the file was reformatted:\n%s", s)
			}
			hooked := false
			for _, r := range results {
				hooked = hooked || (r.Client == name && r.Hook != "")
			}
			if !hooked {
				t.Fatalf("result does not report the hook: %+v", results)
			}
			// Again: nothing is added twice.
			if _, err := installClients(home, t.TempDir(), testSpec, true, false, false, []string{fx.client}); err != nil {
				t.Fatal(err)
			}
			b2, _ := os.ReadFile(filepath.Join(home, fx.file))
			if string(b2) != s {
				t.Fatalf("second install changed the file:\n%s", b2)
			}
			// clean takes it out.
			if _, err := cleanAgentConfigs(home, t.TempDir(), false); err != nil {
				t.Fatal(err)
			}
			b3, _ := os.ReadFile(filepath.Join(home, fx.file))
			if strings.Contains(string(b3), "graphlume") {
				t.Fatalf("clean left the hook:\n%s", b3)
			}
		})
	}
}

func TestInstallListShowsHookSupport(t *testing.T) {
	home := isolateHome(t)
	var sb strings.Builder
	printClientList(&sb, home, t.TempDir(), testSpec)
	out := sb.String()
	if !strings.Contains(out, "hooks: none (client has no hook API)") {
		t.Fatalf("no client reported without hooks:\n%s", out)
	}
	if !strings.Contains(out, "hooks: pre-tool on Read|Grep") {
		t.Fatalf("Factory Droid's hook is not listed:\n%s", out)
	}
}

func TestInstallListShowsShortNames(t *testing.T) {
	home := isolateHome(t)
	var sb strings.Builder
	printClientList(&sb, home, t.TempDir(), testSpec)
	out := sb.String()
	if !strings.Contains(out, "claude-code") {
		t.Fatalf("the list does not show the short name claude-code:\n%s", out)
	}
	for _, c := range mcpClients(home, t.TempDir()) {
		if c.OnlyIfExists {
			continue
		}
		short := clientShortName(c.Name)
		if !strings.Contains(out, short) || !matchClient(c.Name, []string{short}) {
			t.Errorf("%q: short name %q is not listed or not accepted by --client", c.Name, short)
		}
	}

	root := NewRoot()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetErr(&strings.Builder{})
	root.SetArgs([]string{"--json", "--project", t.TempDir(), "install", "--list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Clients []struct {
			Name     string `json:"name"`
			Client   string `json:"client"`
			Detected *bool  `json:"detected"`
			Path     string `json:"path"`
		} `json:"clients"`
		Manual []map[string]any `json:"manual"`
	}
	if err := json.Unmarshal([]byte(buf.String()), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, buf.String())
	}
	found := false
	for _, c := range doc.Clients {
		if c.Name == "claude-code" && c.Detected != nil && c.Path != "" {
			found = true
		}
	}
	if !found || len(doc.Manual) == 0 {
		t.Fatalf("json list incomplete: %s", buf.String())
	}
}

// CLI end-to-end C2: a config 'install --create' made was left behind as
// "{}" by clean --agents. A file with nothing else in it goes; one with
// other content keeps it.
func TestCleanAgentsRemovesTheFileInstallCreated(t *testing.T) {
	home, root := isolateHome(t), t.TempDir()
	if _, err := installClients(home, root, testSpec, true, false, true, []string{"claude-code"}); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(root, ".mcp.json")
	if _, err := os.Stat(created); err != nil {
		t.Fatalf("install --create made no %s: %v", created, err)
	}
	other := filepath.Join(root, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installClients(home, root, testSpec, false, false, true, []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(created); err == nil {
		t.Errorf("clean left %s behind: %q", created, b)
	}
	b, err := os.ReadFile(other)
	if err != nil || !strings.Contains(string(b), `"other"`) || strings.Contains(string(b), "graphlume") {
		t.Errorf("the config with other servers was not kept as it was: %v\n%s", err, b)
	}
}

// Re-measurement regression of C2: removing an emptied config deleted an
// empty ~/.gemini/settings.json the user made before install, since after
// install it holds what a created one holds. Only a file install created is
// removed; the user's own stays, without GraphLume's entry.
func TestCleanAgentsKeepsTheUsersEmptyConfig(t *testing.T) {
	home, root := isolateHome(t), t.TempDir()
	mine := filepath.Join(home, ".gemini", "settings.json")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// install --create: the Gemini file is the user's, Windsurf's is new.
	if _, err := installClients(home, root, testSpec, true, false, false, []string{"gemini", "windsurf"}); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(home, ".codeium", "windsurf", "mcp_config.json")
	for _, p := range []string{mine, created} {
		if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), "graphlume") {
			t.Fatalf("install did not register in %s: %v %q", p, err, b)
		}
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(mine)
	if err != nil {
		t.Fatalf("clean --agents deleted the user's own %s: %v", mine, err)
	}
	if strings.Contains(string(b), "graphlume") {
		t.Errorf("GraphLume's entry is still in %s: %q", mine, b)
	}
	if b, err := os.ReadFile(created); err == nil {
		t.Errorf("clean left the file install created behind: %s %q", created, b)
	}
}
