package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDoctorShortName(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges on Windows")
	}
	dir := t.TempDir()
	self := filepath.Join(dir, "graphlume")
	if err := os.WriteFile(self, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	gl := filepath.Join(dir, "gl")
	if err := os.Symlink("graphlume", gl); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other-gl")
	if err := os.WriteFile(other, []byte("y"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := func(p string) func(string) (string, error) {
		return func(string) (string, error) { return p, nil }
	}
	missing := func(string) (string, error) { return "", os.ErrNotExist }

	for name, tc := range map[string]struct {
		look      func(string) (string, error)
		typeOut   string
		status    string
		detailHas string
	}{
		"ours":     {found(gl), "gl is " + gl, "ok", "gl runs this graphlume"},
		"absent":   {missing, "", "absent", "graphlume"},
		"other":    {found(other), "gl is " + other, "other", other},
		"shadowed": {found(gl), "gl is an alias for git pull", "shadowed", "git pull"},
		"function": {found(gl), "gl is a shell function from /x/.zshrc", "shadowed", "function"},
	} {
		status, detail := shortNameStatus(self, tc.look, tc.typeOut)
		if status != tc.status || !strings.Contains(detail, tc.detailHas) {
			t.Errorf("%s: got %q %q, want %q containing %q", name, status, detail, tc.status, tc.detailHas)
		}
	}
}

// doctor reports gl as a check: ok when it runs this binary or is simply not
// installed, warn when gl runs something else.
func TestDoctorShortNameCheck(t *testing.T) {
	parallelTest(t)
	for status, want := range map[string]string{"ok": "ok", "absent": "ok", "other": "warn", "shadowed": "warn"} {
		if c := shortNameCheckFor(status, "d"); c.Status != want || c.Name != "short name gl" {
			t.Errorf("%s: check %+v, want status %s", status, c, want)
		}
	}
}

// Completions follow the name the binary ran as, so gl completes as gl.
func TestCompletionUsesInvokedName(t *testing.T) {
	parallelTest(t)
	cmd := NewRootNamed("gl")
	cmd.SetArgs([]string{"completion", "bash"})
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "__start_gl") || !strings.Contains(out.String(), "-F __start_gl gl") {
		t.Errorf("bash completion is not for gl:\n%.400s", out.String())
	}
}
