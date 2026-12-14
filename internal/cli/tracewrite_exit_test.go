package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestTraceAndProfileWriteFailureExitsNonZero: a --trace-file or --pprof-out
// that cannot be written fails the run, so a script that asked for the file
// does not go on as if it had one.
func TestTraceAndProfileWriteFailureExitsNonZero(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	missing := filepath.Join(t.TempDir(), "no-such-dir", "out")
	for name, args := range map[string][]string{
		"trace": {"--project", root, "--quiet", "--trace-file", missing, "version"},
		"heap":  {"--project", root, "--quiet", "--pprof", "heap", "--pprof-out", missing, "version"},
	} {
		cmd := NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
		if code := executeRoot(context.Background(), cmd, &out, &out); code == 0 {
			t.Errorf("%s: a failed write exited 0\n%s", name, out.String())
		}
		if !strings.Contains(out.String(), "write the") {
			t.Errorf("%s: no error line for the failed write\n%s", name, out.String())
		}
	}
	// An earlier command error keeps its own exit code.
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--project", root, "--quiet", "--trace-file", missing, "verify", "--no-such-flag"})
	if code := executeRoot(context.Background(), cmd, &out, &out); code != 2 {
		t.Errorf("command error with a failed trace write: exit %d, want 2 (usage)\n%s", code, out.String())
	}
}
