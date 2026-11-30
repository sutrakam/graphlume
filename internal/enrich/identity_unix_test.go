//go:build !windows

package enrich

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOwnedCommandTrustsOnlyGraphLumeRunningThatCommand(t *testing.T) {
	was := commandLine
	t.Cleanup(func() { commandLine = was })
	live := os.Getppid() // a process that exists and is not this one

	for _, tc := range []struct {
		cmd, sub string
		want     bool
	}{
		{"/usr/local/bin/graphlume enrich --project /r", "enrich", true},
		{"/opt/tools/graphlume-dev watch", "watch", true},
		{filepath.Join("/x", selfName()) + " enrich", "enrich", true}, // a renamed GraphLume is this binary
		{"/usr/local/bin/graphlume watch", "enrich", false},           // GraphLume, another command
		{"/usr/bin/vim enrich", "enrich", false},                      // the word, another program
		{"graphlume", "enrich", false},                                // no command at all
		{"", "enrich", false},
	} {
		commandLine = func(int) (string, error) { return tc.cmd, nil }
		if got := OwnedCommand(live, tc.sub); got != tc.want {
			t.Errorf("OwnedCommand(%q, %q) = %v, want %v", tc.cmd, tc.sub, got, tc.want)
		}
	}

	commandLine = func(int) (string, error) { return "graphlume enrich", errors.New("ps failed") }
	if OwnedCommand(live, "enrich") {
		t.Error("a command line that could not be read was trusted")
	}
	commandLine = func(int) (string, error) { return "graphlume enrich", nil }
	if OwnedCommand(os.Getpid(), "enrich") || OwnedCommand(0, "enrich") || OwnedCommand(-1, "enrich") {
		t.Error("this process, pid 0 or a negative pid was owned")
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	if OwnedCommand(gone.Process.Pid, "enrich") {
		t.Error("a process that has exited was owned")
	}
}

func TestTerminateSendsSIGTERM(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := Terminate(cmd.Process.Pid); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("sleep exited with %v; want a signal", err)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("sleep ended by %v; want SIGTERM", exit)
	}
	if Alive(cmd.Process.Pid) {
		t.Error("the terminated process is still alive")
	}
}
