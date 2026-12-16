package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/binname"
)

// shortNameStatus says what typing gl runs: "ok" (this binary), "absent" (no
// gl on PATH), "other" (some other program) or "shadowed" (the user's shell
// has a gl alias or function, as oh-my-zsh's git plugin does). typeOut is the
// shell's `type gl` answer, "" when it could not be asked.
func shortNameStatus(self string, lookPath func(string) (string, error), typeOut string) (string, string) {
	p, err := lookPath(binname.Short)
	if err != nil {
		return "absent", "gl is not installed; graphlume works as always (install.sh adds gl, the short name)"
	}
	if line := typeGLLine(typeOut); line != "" {
		return "shadowed", fmt.Sprintf("your shell runs its own gl (%s), not GraphLume; use graphlume, or remove that alias to use gl", line)
	}
	if sameExecutable(p, self) {
		return "ok", "gl runs this graphlume (" + p + ")"
	}
	return "other", fmt.Sprintf("gl on PATH is %s, not GraphLume; use graphlume", p)
}

// typeGLLine is the line of a zsh or bash `type gl` answer that says gl is
// an alias or a function, "" when it says neither. Every other line an
// interactive shell printed (its rc files' output) is ignored.
func typeGLLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		for _, p := range []string{"gl is an alias for", "gl is aliased to", "gl is a shell function", "gl is a function"} {
			if strings.HasPrefix(line, p) {
				return line
			}
		}
	}
	return ""
}

// shortNameCheckFor is the doctor check for a shortNameStatus result.
func shortNameCheckFor(status, detail string) check {
	// Never a warning: gl is a convenience, and a shell or program of the
	// user's own that answers to gl is no GraphLume fault for doctor --strict
	// to fail on. The detail says what gl runs.
	_ = status
	return check{Name: "short name gl", Status: "ok", Detail: detail}
}

// shortNameCheck is doctor's report on gl for the binary running now.
func shortNameCheck(ctx context.Context) check {
	self, err := os.Executable()
	if err != nil {
		return shortNameCheckFor("absent", "could not tell which binary is running: "+err.Error())
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return shortNameCheckFor(shortNameStatus(self, exec.LookPath, shellTypeGL(ctx)))
}

// shellTypeGL asks the user's interactive zsh or bash what gl is, since an
// alias or function there wins over any file on PATH. It asks only at a
// terminal and never in CI: an interactive shell runs the user's rc files.
func shellTypeGL(ctx context.Context) string {
	if !shellProbeAllowed(stdinIsTerminal(), os.Getenv("CI")) {
		return ""
	}
	sh := os.Getenv("SHELL")
	if base := filepath.Base(sh); base != "zsh" && base != "bash" {
		return ""
	}
	return shellTypeGLWith(ctx, sh)
}

// shellProbeAllowed reports whether doctor may start an interactive shell.
func shellProbeAllowed(stdinTTY bool, ci string) bool {
	return stdinTTY && ci == ""
}

// shellTypeGLWith runs `sh -ic 'type gl'` for at most two seconds. WaitDelay
// stops a background job the rc files started, which keeps stdout open, from
// holding doctor after the shell itself is gone.
func shellTypeGLWith(ctx context.Context, sh string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-ic", "type gl") //nolint:gosec // the user's own login shell, fixed arguments
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return ""
	}
	return string(out)
}
