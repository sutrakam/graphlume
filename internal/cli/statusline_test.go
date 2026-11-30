package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
