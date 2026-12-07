package cli

import (
	"os"
	"runtime"
	"slices"
	"strconv"
	"testing"
)

// TestStopProcessesLooksOnlyAtThisUsersGraphLume: clean --everything and
// uninstall stop GraphLume processes of the user running them, never another
// user's (which, run with sudo, the signal would reach).
func TestStopProcessesLooksOnlyAtThisUsersGraphLume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no pgrep on Windows")
	}
	args := pgrepGraphlumeArgs()
	i := slices.Index(args, "-u")
	if i < 0 || i+1 >= len(args) || args[i+1] != strconv.Itoa(os.Getuid()) {
		t.Errorf("pgrep %v is not limited to uid %d", args, os.Getuid())
	}
	if !slices.Contains(args, "-x") || args[len(args)-1] != "graphlume" {
		t.Errorf("pgrep %v does not match the exact name graphlume", args)
	}
}
