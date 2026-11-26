//go:build !windows

package enrich

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Alive reports whether a process with pid exists (signal 0 delivers
// nothing; EPERM means it exists but belongs to someone else).
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// commandLine returns the command line of pid, as ps prints it.
var commandLine = func(pid int) (string, error) {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // G204: a fixed program with a numeric argument
	return strings.TrimSpace(string(out)), err
}

// Owned reports whether pid is a GraphLume enricher run by this user: the
// same uid, and a command line naming a graphlume executable (or this very
// binary, when it is renamed) with the enrich command as an argument. A pid
// read from a state file is only acted on when this holds. Nothing the state
// file says is trusted as identity: it can be shipped in a repository.
func Owned(pid int) bool { return OwnedCommand(pid, "enrich") }

// OwnedCommand reports whether pid is this user's GraphLume running the
// subcommand sub, by the same checks as Owned.
func OwnedCommand(pid int, sub string) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false // gone, or another user's (EPERM)
	}
	cmd, err := commandLine(pid)
	if err != nil || cmd == "" {
		return false
	}
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return false
	}
	base := filepath.Base(fields[0])
	if !strings.HasPrefix(base, "graphlume") && base != selfName() {
		return false
	}
	for _, f := range fields[1:] {
		if f == sub {
			return true
		}
	}
	return false
}

// Terminate asks pid to stop (SIGTERM). The enricher handles it: it stops
// its indexers, rolls back the batch in flight and records "stopped".
func Terminate(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
