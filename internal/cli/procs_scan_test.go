package cli

import (
	"errors"
	"slices"
	"testing"
)

// TestWindowsProcessScan: where there is no pgrep (Windows), clean
// --processes and --everything look for graphlume.exe processes of the
// current user in a process snapshot, not only in the registry, so a process
// that never registered is still found. Another user's, this process and
// processes of other names are never picked.
func TestWindowsProcessScan(t *testing.T) {
	entries := []procEntry{
		{PID: 10, Exe: "graphlume.exe", Owned: true},
		{PID: 11, Exe: "GraphLume.EXE", Owned: true},
		{PID: 12, Exe: "graphlume.exe", Owned: false}, // another user's
		{PID: 13, Exe: "notepad.exe", Owned: true},
		{PID: 14, Exe: "graphlume-helper.exe", Owned: true},
		{PID: 99, Exe: "graphlume.exe", Owned: true}, // this process
		{PID: 0, Exe: "graphlume.exe", Owned: true},
	}
	entries = append(entries, procEntry{PID: 15, Exe: "gl.exe", Owned: true})
	if got := graphlumeSnapshotPIDs(entries, 99, false); !slices.Equal(got, []int{10, 11}) {
		t.Fatalf("graphlumeSnapshotPIDs = %v, want [10 11]: a gl.exe GraphLume did not write is someone else's", got)
	}
	// With install.ps1 -ShortName's copy beside this binary, gl.exe is ours.
	if got := graphlumeSnapshotPIDs(entries, 99, true); !slices.Equal(got, []int{10, 11, 15}) {
		t.Fatalf("graphlumeSnapshotPIDs with the gl.exe copy = %v, want [10 11 15]", got)
	}

	was, wasPgrep, wasList := scanProcessSnapshot, pgrepUsable, projectProcesses
	t.Cleanup(func() { scanProcessSnapshot, pgrepUsable, projectProcesses = was, wasPgrep, wasList })
	pgrepUsable = func() bool { return false }
	scanProcessSnapshot = func() ([]procEntry, error) { return entries, nil }
	pids, registryOnly, err := killGraphlumeProcesses(true)
	if err != nil || registryOnly || len(pids) == 0 {
		t.Fatalf("snapshot scan = %v, registryOnly=%v, err=%v; want pids and a complete search", pids, registryOnly, err)
	}

	// No snapshot available: fall back to the registry and say it is limited.
	scanProcessSnapshot = func() ([]procEntry, error) { return nil, errors.New("unsupported") }
	if _, registryOnly, _ = killGraphlumeProcesses(true); !registryOnly {
		t.Fatal("without a snapshot the search must be reported as registry-only")
	}
}
