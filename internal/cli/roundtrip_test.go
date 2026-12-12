package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
)

// crlf turns every LF of s into CRLF.
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// bareLF reports whether b has an LF not preceded by CR.
func bareLF(b []byte) bool {
	for i, c := range b {
		if c == '\n' && (i == 0 || b[i-1] != '\r') {
			return true
		}
	}
	return false
}

// roundTrip checks one installer edit: applied twice the second changes
// nothing, undone it gives back the original bytes exactly, and a CRLF file
// stays CRLF throughout.
func roundTrip(t *testing.T, name string, orig []byte, add func([]byte) ([]byte, error), remove func([]byte) ([]byte, error)) {
	t.Helper()
	once, err := add(orig)
	if err != nil {
		t.Errorf("%s: install: %v", name, err)
		return
	}
	if bytes.Equal(once, orig) {
		t.Errorf("%s: install changed nothing", name)
	}
	twice, err := add(once)
	if err != nil {
		t.Errorf("%s: second install: %v", name, err)
		return
	}
	if !bytes.Equal(twice, once) {
		t.Errorf("%s: the second install changed the file:\nfirst:\n%s\nsecond:\n%s", name, once, twice)
	}
	if bytes.Contains(orig, []byte("\r\n")) && bareLF(once) {
		t.Errorf("%s: a CRLF file gained bare LF line ends:\n%q", name, once)
	}
	back, err := remove(twice)
	if err != nil {
		t.Errorf("%s: uninstall: %v", name, err)
		return
	}
	if !bytes.Equal(back, orig) {
		t.Errorf("%s: uninstall did not give back the original bytes:\nwant %q\ngot  %q", name, orig, back)
	}
}

// clientFixtures are files a user already has, per format, LF and CRLF.
func clientFixtures(c mcpClient) map[string]string {
	switch c.Format {
	case fmtJSONMap:
		pretty := "{\n  \"theme\": \"dark\",\n  \"" + c.Key + "\": {\n    \"other\": {\"command\": \"other\", \"args\": [\"-x\"]}\n  },\n  \"n\": 1.50\n}\n"
		noKey := "{\n    \"theme\": \"dark\",\n    \"n\": 1e3\n}"
		return map[string]string{
			"pretty": pretty, "pretty-crlf": crlf(pretty),
			"no-key": noKey, "no-key-crlf": crlf(noKey),
			"one-line": `{"theme":"dark","` + c.Key + `":{"other":{"command":"other"}}}`,
		}
	case fmtCodexTOML:
		toml := "# my settings\nmodel = \"o3\"\n\n[mcp_servers.other]\ncommand = \"other\" # keep\nargs = [\"-x\"]\n\n[profiles.fast]\nmodel = \"mini\"\n"
		return map[string]string{"toml": toml, "toml-crlf": crlf(toml), "toml-no-newline": strings.TrimSuffix(toml, "\n")}
	case fmtGooseYAML:
		yml := "# goose\nGOOSE_PROVIDER: openai   # mine\nextensions:\n    other:\n        cmd: other\n        args: ['-x']\n        enabled: true\n\nGOOSE_MODEL: \"gpt\"\n"
		return map[string]string{"yaml": yml, "yaml-crlf": crlf(yml)}
	}
	return nil
}

// TestInstallerRoundTripIsBytePreservingForEveryClientFormat (audit 12): for
// every client file `install` writes, an existing file survives install,
// install again and uninstall byte for byte.
func TestInstallerRoundTripIsBytePreservingForEveryClientFormat(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	spec := agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: []string{"serve", "--root", root}}
	for _, c := range mcpClients(home, root) {
		for fixture, content := range clientFixtures(c) {
			roundTrip(t, c.Name+"/"+fixture, []byte(content),
				func(b []byte) ([]byte, error) { return mergeClientConfig(c, b, spec) },
				func(b []byte) ([]byte, error) {
					out, removed, err := unmergeClientConfig(c, b, agentMCPName)
					if err == nil && !removed {
						t.Errorf("%s/%s: uninstall found nothing to remove", c.Name, fixture)
					}
					return out, err
				})
		}
	}
}

// TestInstallerRefusesJSONWithCommentsAndLeavesItAlone: a JSON file with
// comments (Zed's settings.json usually has them) is not rewritten at all;
// install reports the manual step instead.
func TestInstallerRefusesJSONWithCommentsAndLeavesItAlone(t *testing.T) {
	home := isolateHome(t)
	root := t.TempDir()
	jsonc := "// Zed settings\n{\n  \"theme\": \"One Dark\", // mine\n  /* block */\n  \"context_servers\": {}\n}\n"
	var zed *mcpClient
	for _, c := range mcpClients(home, root) {
		if c.Name == "Zed" {
			zed = &c
		}
	}
	if zed == nil {
		t.Skip("no Zed target on this system")
	}
	writeFiles(t, filepath.Dir(zed.Path), map[string]string{filepath.Base(zed.Path): jsonc})
	spec := agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: []string{"serve"}}
	results, err := installClients(home, root, spec, true, false, false, []string{"zed"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Action != "manual" {
		t.Errorf("results: %+v", results)
	}
	if got := readText(t, zed.Path); got != jsonc {
		t.Errorf("the file changed:\n%s", got)
	}
}

// instructionFixtures are CLAUDE.md / AGENTS.md files a user already has.
var instructionFixtures = map[string]string{
	"lf":          "# Project\n\nUse tabs.\n",
	"crlf":        "# Project\r\n\r\nUse tabs.\r\n",
	"no-newline":  "# Project\n\nUse tabs.",
	"crlf-no-nl":  "# Project\r\n\r\nUse tabs.",
	"trailing-ws": "# Project\n\nUse tabs.\n\n\n",
}

// TestGuidanceRoundTripIsBytePreserving (audit 12): the guidance block in
// CLAUDE.md and AGENTS.md: added twice is added once, removed gives back the
// original bytes, CRLF stays CRLF.
func TestGuidanceRoundTripIsBytePreserving(t *testing.T) {
	parallelTest(t)
	for name, content := range instructionFixtures {
		roundTrip(t, name, []byte(content),
			func(b []byte) ([]byte, error) { next, _ := planGuidance(b, guidanceBlock); return next, nil },
			func(b []byte) ([]byte, error) { out, _, _ := stripGuidance(b); return out, nil })
	}
}

// settingsFixtures are .claude/settings.json files a user already has.
var settingsFixtures = map[string]string{
	"empty-object": "{}\n",
	"permissions":  "{\n  \"permissions\": {\"allow\": [\"Bash(ls:*)\"]},\n  \"model\": \"opus\"\n}\n",
	"own-hooks": "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Write\", \"hooks\": [{\"type\": \"command\", \"command\": \"mine.sh\"}]}\n    ],\n" +
		"    \"Stop\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"done.sh\"}]}]\n  }\n}\n",
}

// TestClaudeSettingsRoundTripIsBytePreserving (audit 12): the hooks
// `init --claude` registers in .claude/settings.json.
func TestClaudeSettingsRoundTripIsBytePreserving(t *testing.T) {
	parallelTest(t)
	for name, content := range settingsFixtures {
		for _, eol := range []string{"lf", "crlf"} {
			c := content
			if eol == "crlf" {
				c = crlf(c)
			}
			roundTrip(t, name+"/"+eol, []byte(c), claudeconfig.SetHooks, claudeconfig.RemoveHook)
		}
	}
}

// TestInstallInitAndUninstallKeepTheUsersFiles (audit 12) runs the commands:
// `install --create --agents-md` and `init --claude`, each twice, then what
// uninstall does in a project. CLAUDE.md (CRLF), AGENTS.md and
// .claude/settings.json come back byte for byte, and nothing is written to
// $HOME/AGENTS.md.
func TestInstallInitAndUninstallKeepTheUsersFiles(t *testing.T) {
	home := isolateHome(t)
	root := isolate(t)
	orig := map[string]string{
		"CLAUDE.md":             instructionFixtures["crlf"],
		"AGENTS.md":             instructionFixtures["lf"],
		".claude/settings.json": crlf(settingsFixtures["own-hooks"]),
	}
	writeFiles(t, root, orig)
	snapshot := func() map[string]string {
		m := map[string]string{}
		for f := range orig {
			m[f] = readText(t, filepath.Join(root, f))
		}
		return m
	}
	var first map[string]string
	for i := 0; i < 2; i++ {
		if out, err := run(t, root, "install", "--create", "--agents-md"); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		if out, err := run(t, root, "init", "--claude"); err != nil {
			t.Fatalf("init --claude: %v\n%s", err, out)
		}
		now := snapshot()
		if i == 0 {
			first = now
			for f, was := range orig {
				if now[f] == was {
					t.Errorf("%s was not changed by install", f)
				}
			}
			continue
		}
		for f, was := range first {
			if now[f] != was {
				t.Errorf("%s changed on the second run:\n%q\n%q", f, was, now[f])
			}
		}
	}
	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatal(err)
	}
	for f, was := range orig {
		if got := readText(t, filepath.Join(root, f)); got != was {
			t.Errorf("%s after uninstall:\nwant %q\ngot  %q", f, was, got)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "AGENTS.md")); err == nil {
		t.Error("$HOME/AGENTS.md was written")
	}
}

// TestNothingIsWrittenToHomeAGENTSmd (audit 12): run from the home directory,
// install and init refuse it as a project, so $HOME/AGENTS.md is never made.
func TestNothingIsWrittenToHomeAGENTSmd(t *testing.T) {
	home := isolateHome(t)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	for _, args := range [][]string{{"install", "--create", "--agents-md"}, {"init", "--agents-md"}, {"init", "--claude"}} {
		if _, err := run(t, home, args...); err == nil {
			t.Errorf("%v ran in the home directory", args)
		}
	}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md", ".claude/settings.json"} {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Errorf("$HOME/%s was written", f)
		}
	}
}
