package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
		"shadowed": {found(gl), "Loaded 12 aliases\ngl is an alias for git pull\n", "shadowed", "gl is an alias for git pull"},
		"bash":     {found(gl), "gl is aliased to `git pull'\n", "shadowed", "aliased"},
		"function": {found(gl), "gl is a shell function from /x/.zshrc", "shadowed", "function"},
		"noise":    {found(gl), "Loaded 12 aliases, 3 functions\ngl is " + gl + "\n", "ok", "gl runs this graphlume"},
		"path":     {found(gl), "gl is /home/x/functions/bin/gl\n", "ok", "gl runs this graphlume"},
		"noalias":  {missing, "gl is an alias for git pull", "absent", "graphlume"},
	} {
		status, detail := shortNameStatus(self, tc.look, tc.typeOut)
		if status != tc.status || !strings.Contains(detail, tc.detailHas) {
			t.Errorf("%s: got %q %q, want %q containing %q", name, status, detail, tc.status, tc.detailHas)
		}
	}
}

// doctor reports gl as a check, whatever gl runs.
func TestDoctorShortNameCheck(t *testing.T) {
	parallelTest(t)
	// Never warn: gl is a convenience, and doctor --strict must not fail
	// because a shell has its own gl.
	for status, want := range map[string]string{"ok": "ok", "absent": "ok", "other": "ok", "shadowed": "ok"} {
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

// The rc output of an interactive shell never reaches the detail: only the
// shell's own answer line about gl does.
func TestDoctorShortNameDetailIsOneLine(t *testing.T) {
	parallelTest(t)
	_, detail := shortNameStatus("/x/graphlume", func(string) (string, error) { return "/x/gl", nil },
		"Welcome, secret-token-123\ngl is an alias for git pull\n")
	if strings.Contains(detail, "secret-token-123") || strings.Contains(detail, "Welcome") {
		t.Errorf("detail carries rc output: %q", detail)
	}
}

// The shell is asked only at a terminal and never in CI.
func TestShellProbeAllowed(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		tty  bool
		ci   string
		want bool
	}{{true, "", true}, {false, "", false}, {true, "true", false}, {false, "1", false}} {
		if got := shellProbeAllowed(tc.tty, tc.ci); got != tc.want {
			t.Errorf("shellProbeAllowed(%v, %q) = %v, want %v", tc.tty, tc.ci, got, tc.want)
		}
	}
}

// A shell whose rc file leaves a background job holding stdout does not hold
// doctor past the probe's timeout.
func TestShellTypeGLDoesNotHang(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX shell stand-in on Windows")
	}
	dir := t.TempDir()
	sh := filepath.Join(dir, "bash")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\n( sleep 8 ) &\nsleep 5\necho 'gl is an alias for git pull'\n"), 0o755); err != nil { //nolint:gosec // a test stand-in that must run
		t.Fatal(err)
	}
	start := time.Now()
	_ = shellTypeGLWith(context.Background(), sh)
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("probe took %v, want it cut off near its 2s timeout", d)
	}
}
