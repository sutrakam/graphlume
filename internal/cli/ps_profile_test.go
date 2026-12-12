package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// The child process: registers itself the way a server does (so it answers
// profile requests) and waits to be killed. "serve" in its arguments is what
// the registry's ownership check looks for.
func TestPsProfileChildHelper(t *testing.T) {
	if os.Getenv("GRAPHLUME_PS_PROFILE_CHILD") == "" {
		t.Skip("helper process for TestPsProfileHeapWritten")
	}
	// TestMain clears the config home; the parent's is handed over here.
	t.Setenv("GRAPHLUME_CONFIG_HOME", os.Getenv("GRAPHLUME_PS_PROFILE_HOME"))
	g := &Global{Project: os.Getenv("GRAPHLUME_PS_PROFILE_CHILD")}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", g.Project, "--quiet", "version"})
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	defer registerProcess(g, "serve", "", "")()
	time.Sleep(60 * time.Second)
}

func TestPsProfileHeapWritten(t *testing.T) {
	root := isolate(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe, "-test.run=^TestPsProfileChildHelper$", "serve") //nolint:gosec // G204: this test binary
	child.Env = append(os.Environ(), "GRAPHLUME_PS_PROFILE_CHILD="+root, "GRAPHLUME_PS_PROFILE_HOME="+os.Getenv("GRAPHLUME_CONFIG_HOME"))
	var childOut bytes.Buffer
	child.Stdout, child.Stderr = &childOut, &childOut
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })

	deadline := time.Now().Add(15 * time.Second)
	for {
		es, _ := procreg.List()
		if len(es) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the child never registered:\n%s", childOut.String())
		}
		time.Sleep(50 * time.Millisecond)
	}

	for _, kind := range []string{"heap", "goroutine"} {
		out, err := run(t, root, "ps", "profile", strconv.Itoa(child.Process.Pid), "--kind", kind)
		if err != nil {
			t.Fatalf("%s: %v\n%s", kind, err, out)
		}
		files, _ := filepath.Glob(filepath.Join(root, ".graphlume", "profiles", kind+"-*.pprof"))
		if len(files) != 1 {
			t.Fatalf("%s: profiles %v\n%s", kind, files, out)
		}
		if fi, err := os.Stat(files[0]); err != nil || fi.Size() == 0 {
			t.Errorf("%s: empty profile (%v)", kind, err)
		}
		if !strings.Contains(out, ".graphlume") {
			t.Errorf("%s: output does not say where the profile went:\n%s", kind, out)
		}
	}
}

func TestPsProfileRefusesOtherUser(t *testing.T) {
	root := isolate(t)
	// An entry for a process that is not this user's GraphLume (pid 1 is
	// root's init, or another user's): it is never asked to profile.
	dir, err := procreg.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.json"), []byte(`{"pid":1,"command":"serve","project":"`+root+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "ps", "profile", "1", "--kind", "heap")
	if err == nil {
		t.Fatalf("profiled pid 1:\n%s", out)
	}
	if !strings.Contains(err.Error(), "not a GraphLume process of this user") {
		t.Errorf("error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "1.ctl")); err == nil {
		t.Error("a control file was written for another user's process")
	}
	if _, err := run(t, root, "ps", "profile", "1", "--kind", "wall"); err == nil {
		t.Error("kind wall accepted")
	}
}
