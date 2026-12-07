package cli

import (
	stdctx "context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// stubHubProcesses makes ui stop see entries and record the pids it would
// signal; kill decides whether each signal succeeds.
func stubHubProcesses(t *testing.T, entries []procreg.Entry, listErr error, kill func(int) error) *[]int {
	t.Helper()
	var signalled []int
	wasList, wasStop := hubProcesses, killHubProcess
	hubProcesses = func() ([]procreg.Entry, error) { return entries, listErr }
	killHubProcess = func(pid int) error {
		signalled = append(signalled, pid)
		return kill(pid)
	}
	t.Cleanup(func() { hubProcesses, killHubProcess = wasList, wasStop })
	return &signalled
}

func TestUIStopStopsEveryOtherHubAndSaysWhatItServed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := multirepo.MutateHubState(stdctx.Background(), home, func(s *multirepo.HubState) error {
		s.Attach("alpha")
		s.Attach("beta")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	signalled := stubHubProcesses(t, []procreg.Entry{
		{PID: 101, Command: "ui"}, {PID: 102, Command: "ui"}, {PID: 103, Command: "watch"},
		{PID: os.Getpid(), Command: "ui"}, {PID: 0, Command: "ui"},
	}, nil, func(pid int) error {
		if pid == 102 {
			return errors.New("operation not permitted")
		}
		return nil
	})

	out, err := runUICommand(t, t.TempDir(), "stop")
	if err != nil {
		t.Fatalf("ui stop: %v\n%s", err, out)
	}
	if !slices.Equal(*signalled, []int{101, 102}) {
		t.Errorf("signalled %v; want the two other hubs, never a watcher, itself or pid 0", *signalled)
	}
	if !strings.Contains(out, "Stopped 1 GraphLume portal process(es).") {
		t.Errorf("a kill that failed was counted as a stop:\n%s", out)
	}
	if !strings.Contains(out, "It was serving: alpha, beta.") {
		t.Errorf("ui stop does not say which projects stay attached:\n%s", out)
	}
}

func TestUIStopWithNoHubSaysSoAndSignalsNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	signalled := stubHubProcesses(t, []procreg.Entry{{PID: 7, Command: "serve"}}, nil, func(int) error { return nil })
	out, err := runUICommand(t, t.TempDir(), "stop")
	if err != nil || !strings.Contains(out, "No GraphLume portal hub is running.") || len(*signalled) != 0 {
		t.Errorf("err=%v signalled=%v\n%s", err, *signalled, out)
	}
}

// A stop that failed for every hub left it running and used to exit 0, so a
// script took it for done.
func TestUIStopFailsWhenNoHubCouldBeStopped(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubHubProcesses(t, []procreg.Entry{{PID: 101, Command: "ui"}}, nil, func(int) error {
		return errors.New("operation not permitted")
	})
	for _, args := range [][]string{{"stop"}, {"--json", "stop"}} {
		out, err := runUICommand(t, t.TempDir(), args...)
		var ec *ExitCodeError
		if !errors.As(err, &ec) || ec.Code == 0 {
			t.Errorf("%v: err = %v; want a non-zero exit when the only hub could not be stopped\n%s", args, err, out)
		}
		if !strings.Contains(out, "101") {
			t.Errorf("%v: the report does not name the hub it could not stop:\n%s", args, out)
		}
	}
}

func TestUIStopReportsAProcessListItCannotRead(t *testing.T) {
	stubHubProcesses(t, nil, errors.New("permission denied"), func(int) error { return nil })
	if _, err := runUICommand(t, t.TempDir(), "stop"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("err = %v; want the registry's error", err)
	}
}
