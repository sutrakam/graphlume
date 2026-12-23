package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"
)

// runRoot executes the root command with args and returns what it printed.
func runRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	err := root.Execute()
	return buf.String(), err
}

// TestCompletionIsCobrasOwn: cobra's built-in completion command has a
// subcommand per shell, --no-descriptions and the bash V2 script. A
// hand-written replacement lost all three, so the built-in must stay.
func TestCompletionIsCobrasOwn(t *testing.T) {
	parallelTest(t)
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out, err := runRoot(t, "completion", shell, "--no-descriptions")
		if err != nil {
			t.Fatalf("completion %s --no-descriptions: %v", shell, err)
		}
		if !strings.Contains(out, "graphlume") {
			t.Errorf("completion %s printed no script: %.80q", shell, out)
		}
	}
	out, err := runRoot(t, "completion", "bash")
	if err != nil || !strings.Contains(out, "bash completion V2") {
		t.Errorf("completion bash is not the V2 script (err %v): %.80q", err, out)
	}
}

func completeLines(t *testing.T, args ...string) []string {
	t.Helper()
	out, err := runRoot(t, append([]string{"__complete"}, args...)...)
	if err != nil {
		t.Fatalf("__complete %v: %v", args, err)
	}
	var vals []string
	for _, l := range strings.Split(out, "\n") {
		if l != "" && !strings.HasPrefix(l, ":") && !strings.HasPrefix(l, "Completion ended") {
			vals = append(vals, strings.SplitN(l, "\t", 2)[0])
		}
	}
	return vals
}

func hasAll(got []string, want ...string) bool {
	set := map[string]bool{}
	for _, g := range got {
		set[g] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

// TestCompletionProfile: the fixed-value flags complete their values.
func TestCompletionProfile(t *testing.T) {
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"init", "--profile", ""}, []string{"minimal", "standard", "full", "compact"}},
		{[]string{"install", "--profile", ""}, []string{"minimal", "compact"}},
		{[]string{"index", "--accuracy", ""}, []string{"fast", "auto", "exact"}},
		{[]string{"arch", "--min-confidence", ""}, []string{"exact", "high", "medium", "low"}},
		{[]string{"ci", "check", "--format", ""}, []string{"markdown", "sarif", "json"}},
		{[]string{"clean", "--only", ""}, []string{"hooks", "index", "registry"}},
		{[]string{"clean", "--keep", ""}, []string{"hooks", "index", "registry"}},
		{[]string{"setup", "--client", ""}, []string{"Claude Code", "Cursor"}},
	}
	for _, c := range cases {
		if got := completeLines(t, c.args...); !hasAll(got, c.want...) {
			t.Errorf("%v completed %q, want it to include %q", c.args, got, c.want)
		}
	}
}

// TestCompletionRegistryIDs: ui attach and clean's --target flag complete the
// registered projects' ids; logs completes the log names.
func TestCompletionRegistryIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	reg := &multirepo.GlobalRegistry{
		SchemaVersion: multirepo.GlobalRegistryCurrentVersion,
		Projects: []multirepo.ProjectEntry{
			{ID: "alpha-1111", Name: "alpha", RootPath: filepath.Join(home, "a")},
			{ID: "beta-2222", Name: "beta", RootPath: filepath.Join(home, "b")},
		},
	}
	if err := multirepo.SaveGlobalRegistry(home, reg); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"ui", "attach", ""},
		{"clean", "--target", ""},
	} {
		if got := completeLines(t, args...); !hasAll(got, "alpha-1111", "beta-2222") {
			t.Errorf("%v completed %q, want both registry ids", args, got)
		}
	}
	if got := completeLines(t, "logs", ""); !hasAll(got, "enrich", "auto-index") {
		t.Errorf("logs completed %q, want enrich and auto-index", got)
	}
}
