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
	if strings.Contains(typeOut, "alias") || strings.Contains(typeOut, "function") {
		return "shadowed", fmt.Sprintf("your shell runs its own gl (%s), not GraphLume; use graphlume, or remove that alias to use gl",
			strings.TrimSpace(typeOut))
	}
	p, err := lookPath(binname.Short)
	if err != nil {
		return "absent", "gl is not installed; graphlume works as always (install.sh adds gl, the short name)"
	}
	if sameExecutable(p, self) {
		return "ok", "gl runs this graphlume (" + p + ")"
	}
	return "other", fmt.Sprintf("gl on PATH is %s, not GraphLume; use graphlume", p)
}

// shortNameCheckFor is the doctor check for a shortNameStatus result.
func shortNameCheckFor(status, detail string) check {
	c := check{Name: "short name gl", Status: "ok", Detail: detail}
	if status == "other" || status == "shadowed" {
		c.Status = "warn"
	}
	return c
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
// alias or function there wins over any file on PATH. It gives up after two
// seconds, and asks no other shell.
func shellTypeGL(ctx context.Context) string {
	sh := os.Getenv("SHELL")
	if base := filepath.Base(sh); base != "zsh" && base != "bash" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, sh, "-ic", "type gl").Output() //nolint:gosec // the user's own login shell, fixed arguments
	if err != nil {
		return ""
	}
	return string(out)
}
