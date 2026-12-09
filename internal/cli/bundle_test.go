package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// bundleFor runs `bundle --out` on root and returns the file's bytes.
func bundleFor(t *testing.T, root string) []byte {
	t.Helper()
	file := filepath.Join(t.TempDir(), "bundle.json")
	if out, err := run(t, root, "bundle", "--out", file); err != nil {
		t.Fatalf("bundle: %v\n%s", err, out)
	}
	data, err := os.ReadFile(file) //nolint:gosec // G304: the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The bundle carries every check doctor runs on the same project, so a bug
// report shows what doctor would have said.
func TestBundleHasAllDoctorChecks(t *testing.T) {
	root := isolate(t)
	isolateHome(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}

	out, _ := run(t, root, "--json", "doctor")
	var doc struct {
		Checks []check `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, out)
	}
	if len(doc.Checks) == 0 {
		t.Fatal("doctor ran no checks")
	}

	var b IssueBundle
	if err := json.Unmarshal(bundleFor(t, root), &b); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, c := range b.Checks {
		have[c.Name] = true
	}
	for _, c := range doc.Checks {
		if !have[c.Name] {
			t.Errorf("doctor runs %q and the bundle does not", c.Name)
		}
	}
}

// The bundle names no path on the reporter's machine and not the project:
// the home folder reads ~, the repository <repo>, and the project name is a
// hash. It still carries the logs and the machine's state.
func TestBundleAnonymised(t *testing.T) {
	tmpRoot := filepath.Dir(t.TempDir())
	root := isolate(t)
	home := isolateHome(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	logs := filepath.Join(root, IndexDir, "logs")
	if err := os.MkdirAll(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for i := 0; i < 250; i++ {
		lines = append(lines, "line "+root+" "+home)
	}
	lines = append(lines, "last line token=ghp_abcdefghijklmnopqrstuvwxyz0123456789")
	if err := os.WriteFile(filepath.Join(logs, "enrich.log"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hubDir := filepath.Join(home, multirepo.GlobalRegistryDir)
	if err := os.MkdirAll(hubDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hubDir, "hub.log"), []byte("hub started in "+home+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	data := bundleFor(t, root)
	text := string(data)
	for _, p := range []string{tmpRoot, root, home} {
		forms := []string{p}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			forms = append(forms, r)
		}
		for _, f := range forms {
			esc, _ := json.Marshal(f)
			if strings.Contains(text, strings.Trim(string(esc), `"`)) {
				t.Errorf("the bundle names %s:\n%s", f, text)
			}
		}
	}
	if strings.Contains(text, "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Error("the bundle carries a token from a log")
	}

	var b IssueBundle
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	name := mustConfig(t, root).ProjectName
	if b.Project == "" || b.Project == name {
		t.Errorf("project = %q, want a hash of %q", b.Project, name)
	}
	if pn, _ := b.Config["project_name"].(string); pn == name && name != "" {
		t.Errorf("the config names the project %q", pn)
	}
	enrich := b.Logs["<repo>/.graphlume/logs/enrich.log"]
	if len(enrich) != bundleLogLines {
		t.Errorf("enrich.log has %d lines in the bundle, want the last %d", len(enrich), bundleLogLines)
	}
	if len(enrich) > 0 && !strings.HasPrefix(enrich[0], "line <repo> ~") {
		t.Errorf("enrich.log's first line = %q, want <repo> and ~ in place of the paths", enrich[0])
	}
	if hub := b.Logs["~/.graphlume/hub.log"]; len(hub) != 1 {
		t.Errorf("hub.log = %v, want its one line", hub)
	}
	if b.Processes == nil || b.Indexers == nil || b.Hooks == nil || b.Config == nil {
		t.Errorf("ps, indexers, hooks or config is missing: %+v", b)
	}
	if b.Machine.FileSystem == "" {
		t.Error("the file system type is missing")
	}
}

func TestBundleConfigKeysAreSnakeCase(t *testing.T) {
	for in, want := range map[string]string{
		"MCPProfile": "mcp_profile", "IndexerContainerCPUs": "indexer_container_cpus",
		"ProjectName": "project_name", "IndexerNodeHeapMB": "indexer_node_heap_mb", "OSPolicy": "os_policy",
	} {
		if got := camelToSnakeKey(in); got != want {
			t.Errorf("camelToSnakeKey(%q) = %q, want %q", in, got, want)
		}
	}
}
