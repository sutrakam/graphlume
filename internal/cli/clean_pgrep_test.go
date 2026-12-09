package cli

import (
	"bytes"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// TestStopProcessesLooksOnlyAtThisUsersGraphLume: clean --everything and
// uninstall stop GraphLume processes of the user running them, never another
// user's (which, run with sudo, the signal would reach).
func TestStopProcessesLooksOnlyAtThisUsersGraphLume(t *testing.T) {
	parallelTest(t)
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

// TestCleanProcessesWithoutPgrepUsesRegistry: on Windows, or where pgrep is
// missing, clean --processes printed "No running GraphLume processes found"
// without having looked, and --all then removed ~/.graphlume under running
// processes. It now stops the registered processes and says the search was
// limited instead of claiming none run.
func TestCleanProcessesWithoutPgrepUsesRegistry(t *testing.T) {
	wasPgrep, wasList := pgrepUsable, projectProcesses
	t.Cleanup(func() { pgrepUsable, projectProcesses = wasPgrep, wasList })
	pgrepUsable = func() bool { return false }

	projectProcesses = func() ([]procreg.Entry, error) {
		return []procreg.Entry{{PID: 424242, Command: "serve"}, {PID: os.Getpid(), Command: "ui"}}, nil
	}
	pids, registryOnly, err := killGraphlumeProcesses(true)
	if err != nil || !registryOnly || !slices.Equal(pids, []int{424242}) {
		t.Fatalf("killGraphlumeProcesses = %v, %v, %v; want [424242] from the registry", pids, registryOnly, err)
	}

	projectProcesses = func() ([]procreg.Entry, error) { return nil, nil }
	t.Setenv("HOME", t.TempDir())
	g := &Global{cfg: config.Config{RepoRoot: t.TempDir()}}
	cmd := newCleanCmd(g)
	cmd.SetArgs([]string{"--processes", "--dry-run"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "No running GraphLume processes found") {
		t.Errorf("claimed none found without pgrep:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Only registered GraphLume processes") {
		t.Errorf("no warning that discovery was limited:\n%s", out.String())
	}
}
