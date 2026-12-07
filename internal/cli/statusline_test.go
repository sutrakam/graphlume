package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

func statusline(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	root := NewRoot()
	var out strings.Builder
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"statusline"}, args...))
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

// The status line reads nothing but its input: it works, and leaves nothing,
// in a project whose configuration every other command refuses.
func TestStatuslineTouchesNothing(t *testing.T) {
	home, dir := isolateHome(t), t.TempDir()
	t.Chdir(dir)
	t.Setenv("NO_COLOR", "1")
	if err := os.WriteFile(filepath.Join(dir, ".graphlume.yml"), []byte("{ not yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := statusline(t, `{"context_window":{"used_percentage":8}}`); got != "TTL -- | Ctx 8%\n" {
		t.Errorf("%q", got)
	}
	for _, bad := range []string{"", "{", "[]", "\x00"} {
		if got := statusline(t, bad); got != "GraphLume: no status data\n" {
			t.Errorf("%q: %q", bad, got)
		}
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(statusline(t, "{}", "--json")), &st); err != nil || st["schema_version"] != 1.0 || st["status"] != "ok" {
		t.Errorf("--json: %v %v", st, err)
	}
	for _, d := range []string{home, dir} {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if e.Name() != ".graphlume.yml" {
				t.Errorf("statusline left %s", filepath.Join(d, e.Name()))
			}
		}
	}
}

func TestStatuslineInstallAndRemove(t *testing.T) {
	home := isolateHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	doc := "{\n  \"hooks\": {},\n  \"b\": 1\n}\n"
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	statusline(t, "", "install")
	if got := readText(t, path); !strings.Contains(got, `"command": "graphlume statusline"`) || !strings.Contains(got, `"hooks": {}`) {
		t.Errorf("installed: %s", got)
	}
	if got := statusline(t, "", "install"); !strings.Contains(got, "Already") {
		t.Errorf("second install: %s", got)
	}
	statusline(t, "", "remove")
	if got := readText(t, path); got != doc {
		t.Errorf("after remove: %q, want %q", got, doc)
	}
	root := NewRoot()
	root.SetArgs([]string{"statusline", "install", "--scope", "project"})
	if err := root.Execute(); !errors.Is(err, errInvalidArgument) {
		t.Errorf("unknown scope: %v", err)
	}
}

func TestDoctorClaude(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	g := &Global{Project: root, Quiet: true}
	g.cfg.RepoRoot = root
	onPath := func(string) (string, error) { return "/bin/graphlume", nil }
	status := func(name string) string {
		for _, c := range claudeChecks(context.Background(), g, home, onPath) {
			if c.Name == name {
				return c.Status + ": " + c.Detail
			}
		}
		return "none"
	}
	write := func(rel, text string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name, prefix string) {
		t.Helper()
		if got := status(name); !strings.HasPrefix(got, prefix) {
			t.Errorf("%s = %q, want %s...", name, got, prefix)
		}
	}
	expect("status line", "warn: not set up")
	expect("MCP registration", "warn")
	// The project configures no profile, so the list is the default one's.
	minimal, _ := devmcp.ProfileTools()
	expect("tool list", fmt.Sprintf("ok: %d tools, %s profile", len(minimal), config.DefaultProfile))
	expect("cache plugins", "none")

	write(".claude/settings.json", `{"statusLine":{"command":"graphlume statusline"},"enabledPlugins":{"cache-maxxer@m":true}}`)
	expect("status line", "warn: set in")
	expect("cache plugins", "none")
	write(".claude/plugins/installed_plugins.json", `{"version":2,"plugins":{"cache-maxxer@m":[{}],"other@m":[{}]}}`)
	expect("cache plugins", "warn: enabled: cache-maxxer@m")
	write(".claude/settings.json", `{"statusLine":{"command":"graphlume statusline","refreshInterval":10},"enabledPlugins":{"cache-maxxer@m":false}}`)
	expect("status line", "ok: set in")
	expect("cache plugins", "none")
	write(".claude.json", `{"projects":{"`+root+`":{"mcpServers":{"graphlume":{}}}}}`)
	expect("MCP registration", "ok")
	onPath = func(string) (string, error) { return "", os.ErrNotExist }
	expect("status line", "warn: set in")
	write(".claude/settings.json", `{"statusLine":{"command":"mine.sh"}}`)
	expect("status line", "ok: another")
	write(".claude/settings.json", `{`)
	expect("status line", "warn")
	expect("cache plugins", "warn: not checked")
}

func TestDoctorClaudeFindsMCPEntriesForDeletedFolders(t *testing.T) {
	home, root := isolateHome(t), isolate(t)
	g := &Global{Project: root, Quiet: true}
	g.cfg.RepoRoot = root
	gone := filepath.Join(t.TempDir(), "TestSetupJSON1745312646") // never created
	cfg := fmt.Sprintf(`{"mcpServers":{
		"repocortex":{"command":"repocortex","args":["serve","--project",%q]},
		"graphlume":{"command":"graphlume","args":["serve","--project=%s"]}}}`, gone, root)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath := func(string) (string, error) { return "/bin/graphlume", nil }
	var got check
	for _, c := range claudeChecks(context.Background(), g, home, onPath) {
		if c.Name == "stale MCP entries" {
			got = c
		}
	}
	if got.Status != "warn" || !strings.Contains(got.Detail, "repocortex") ||
		strings.Contains(got.Detail, "graphlume (") || !strings.Contains(got.Remedy, "claude mcp remove") {
		t.Fatalf("%+v", got)
	}
}
