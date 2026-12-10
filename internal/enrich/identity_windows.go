//go:build windows

package enrich

import (
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/proc"
)

// tasklist reports the image name for pid, or "" when there is no such process.
var tasklist = func(pid int) string {
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output() //nolint:gosec // G204: a fixed program with a numeric argument
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if !strings.HasPrefix(line, `"`) {
		return ""
	}
	return strings.Trim(strings.SplitN(line, ",", 2)[0], `"`)
}

// Alive reports whether pid may still run, by the one rule every package
// that judges a recorded pid uses (proc.Alive).
func Alive(pid int) bool { return proc.Alive(pid) }

// Owned reports whether pid is a GraphLume process. Windows offers no cheap
// command-line read without extra APIs, so the image name is the check.
func Owned(pid int) bool { return OwnedCommand(pid, "enrich") }

// OwnedCommand reports whether pid is a GraphLume process; sub cannot be
// checked on Windows (see Owned).
func OwnedCommand(pid int, _ string) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	image := strings.ToLower(tasklist(pid))
	return image != "" && (strings.HasPrefix(image, "graphlume") || image == strings.ToLower(selfName()))
}

// Terminate ends pid. Windows has no SIGTERM to hand to a console process
// started detached, so the enricher is killed; its open transaction rolls
// back and the next run finds its state interrupted.
func Terminate(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
