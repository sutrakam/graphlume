package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

func TestPsListsThisProjectsProcesses(t *testing.T) {
	root := isolate(t)
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	done := registerProcess(g, "serve", "127.0.0.1:7788", "tokens file")
	defer done()

	out, err := run(t, root, "--json", "ps")
	if err != nil {
		t.Fatalf("ps: %v\n%s", err, out)
	}
	var doc struct {
		Processes []struct {
			PID     int    `json:"pid"`
			Command string `json:"command"`
			Addr    string `json:"addr"`
		} `json:"processes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(doc.Processes) != 1 || doc.Processes[0].PID != os.Getpid() || doc.Processes[0].Addr != "127.0.0.1:7788" {
		t.Fatalf("ps listed %+v", doc.Processes)
	}

	other := t.TempDir()
	if out, err := run(t, other, "ps"); err != nil || !bytes.Contains([]byte(out), []byte("No GraphLume")) {
		t.Errorf("another project's ps: %v\n%s", err, out)
	}
	if out, err := run(t, other, "--json", "ps", "--all"); err != nil || !bytes.Contains([]byte(out), []byte("7788")) {
		t.Errorf("ps --all: %v\n%s", err, out)
	}
}

func TestPprofWritesAProfile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	for _, kind := range []string{"cpu", "heap", "block", "mutex"} {
		path := filepath.Join(t.TempDir(), kind+".pprof")
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"--project", root, "--quiet", "--pprof", kind, "--pprof-out", path, "version"})
		if code := executeRoot(context.Background(), cmd, &out, &out); code != 0 {
			t.Fatalf("%s: exit %d\n%s", kind, code, out.String())
		}
		if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
			t.Errorf("%s: no profile at %s (%v)", kind, path, err)
		}
	}
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--project", root, "--pprof", "wall", "version"})
	if code := executeRoot(context.Background(), cmd, &out, &out); code == 0 {
		t.Error("--pprof wall was accepted")
	}
}

func TestPsStopOwnProcess(t *testing.T) {
	root := isolate(t)
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	done := registerProcess(g, "watch", "", "")
	defer done()

	var signalled []int
	old := terminateProcess
	terminateProcess = func(pid int) error { signalled = append(signalled, pid); return nil }
	defer func() { terminateProcess = old }()

	// The caller's own process is never stopped: it is skipped, so the
	// command reports that nothing matched.
	if out, err := run(t, root, "ps", "stop", strconv.Itoa(os.Getpid())); err == nil {
		t.Errorf("stopping itself succeeded:\n%s", out)
	}
	if out, err := run(t, root, "watch", "stop"); err == nil {
		t.Errorf("watch stop found only itself:\n%s", out)
	}
	// A pid that is not in this user's registry is refused, never signalled.
	if out, err := run(t, root, "ps", "stop", "999999"); err == nil || !strings.Contains(err.Error(), "no GraphLume process") {
		t.Errorf("unregistered pid: %v\n%s", err, out)
	}
	if len(signalled) != 0 {
		t.Fatalf("signalled %v", signalled)
	}

	// Entries of other processes: stopped by pid, by repo and by watch stop,
	// and only the matching ones.
	oldList := listProcesses
	listProcesses = func() ([]procreg.Entry, error) {
		return []procreg.Entry{
			{PID: 41001, Command: "watch", Project: root},
			{PID: 41002, Command: "serve", Project: root},
			{PID: 41003, Command: "watch", Project: "/elsewhere"},
		}, nil
	}
	defer func() { listProcesses = oldList }()

	for _, tc := range []struct {
		args []string
		want []int
	}{
		{[]string{"ps", "stop", "41002"}, []int{41002}},
		{[]string{"ps", "stop", root}, []int{41001, 41002}},
		{[]string{"watch", "stop"}, []int{41001}},
		{[]string{"watch", "stop", "/elsewhere"}, []int{41003}},
	} {
		signalled = nil
		if out, err := run(t, root, tc.args...); err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		if fmt.Sprint(signalled) != fmt.Sprint(tc.want) {
			t.Errorf("%v signalled %v, want %v", tc.args, signalled, tc.want)
		}
	}
}
