package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
