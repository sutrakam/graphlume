//go:build darwin || linux

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/procreg"
)

// fakeLoginService writes the login service's definition under a temporary
// HOME and replaces the system's service manager. steps gets one line per call
// to it, and one when clean looks for processes to stop.
func fakeLoginService(t *testing.T, tool func(args []string) ([]byte, error)) (path string, steps *[]string) {
	t.Helper()
	isolateHome(t)
	steps = &[]string{}
	wasTool, wasPgrep, wasList := runServiceTool, pgrepUsable, projectProcesses
	t.Cleanup(func() { runServiceTool, pgrepUsable, projectProcesses = wasTool, wasPgrep, wasList })
	runServiceTool = func(name string, args ...string) ([]byte, error) {
		*steps = append(*steps, name+" "+strings.Join(args, " "))
		return tool(args)
	}
	pgrepUsable = func() bool { return false }
	projectProcesses = func() ([]procreg.Entry, error) {
		*steps = append(*steps, "processes")
		return nil, nil
	}
	var out bytes.Buffer
	if err := serviceInstall("/opt/graphlume", &out); err != nil {
		t.Fatal(err)
	}
	if path = serviceInstalled(); path == "" {
		t.Fatal("no login service after serviceInstall")
	}
	*steps = nil
	return path, steps
}

func cleanEverything(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newCleanCmd(&Global{cfg: config.Config{RepoRoot: t.TempDir()}})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--everything", "--yes"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

// TestUninstallRemovesTheLoginService: uninstall left the login service, so
// 'watch --all' came back at the next login, or at once where the service
// manager restarts it.
func TestUninstallRemovesTheLoginService(t *testing.T) {
	path, steps := fakeLoginService(t, func([]string) ([]byte, error) { return nil, nil })

	out, err := cleanEverything(t, "--dry-run")
	if err != nil || !strings.Contains(out, "Would remove the login service") {
		t.Fatalf("dry run = %v\n%s", err, out)
	}
	if _, err := os.Stat(path); err != nil || !slices.Equal(*steps, []string{"processes"}) {
		t.Fatalf("a dry run changed the service: stat %v, steps %q", err, *steps)
	}

	*steps = nil
	out, err = cleanEverything(t)
	if err != nil || !strings.Contains(out, "Removed the login service") {
		t.Fatalf("clean --everything = %v\n%s", err, out)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the service definition is still there: %v", err)
	}
	if n := slices.Index(*steps, "processes"); n < 1 {
		t.Errorf("the service must be stopped before the processes it restarts: %q", *steps)
	}
}

// TestUninstallWithoutALoginServiceRunsNothing: the service manager acts on
// the real login session whatever HOME is, so it is not asked when this HOME
// has no service.
func TestUninstallWithoutALoginServiceRunsNothing(t *testing.T) {
	path, steps := fakeLoginService(t, func([]string) ([]byte, error) { return nil, nil })
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	out, err := cleanEverything(t)
	if err != nil || strings.Contains(out, "login service") || !slices.Equal(*steps, []string{"processes"}) {
		t.Fatalf("clean --everything = %v, steps %q\n%s", err, *steps, out)
	}
}

// TestUninstallSaysWhenTheLoginServiceIsStillRunning: a service that could
// not be stopped is a failed step, not "Removed".
func TestUninstallSaysWhenTheLoginServiceIsStillRunning(t *testing.T) {
	refuse := false
	path, _ := fakeLoginService(t, func(args []string) ([]byte, error) {
		switch {
		case refuse && (slices.Contains(args, "bootout") || slices.Contains(args, "disable")):
			return []byte("not permitted"), errors.New("exit status 1")
		case slices.Contains(args, "is-active"):
			return []byte("active\n"), nil
		}
		return nil, nil
	})
	refuse = true
	out, err := cleanEverything(t)
	if err == nil || !strings.Contains(err.Error(), "login service") || strings.Contains(out, "Removed the login service") {
		t.Fatalf("clean --everything = %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Clean(path)); err != nil {
		t.Errorf("the definition of a service still running was removed: %v", err)
	}
}
