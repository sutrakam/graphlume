package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStatusFailIfStale(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "one")
	for _, a := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, a...); err != nil {
			t.Fatalf("%v: %v\n%s", a, err, out)
		}
	}
	codeOf := func(args ...string) int {
		t.Helper()
		_, err := run(t, root, append([]string{"status"}, args...)...)
		var ec *ExitCodeError
		if errors.As(err, &ec) {
			return ec.Code
		}
		if err != nil {
			t.Fatalf("status %v: %v", args, err)
		}
		return 0
	}
	if c := codeOf("--fail-if-stale"); c != 0 {
		t.Errorf("current index: exit %d, want 0", c)
	}
	if c := codeOf("--fail-if-stale=24h"); c != 0 {
		t.Errorf("fresh index within 24h: exit %d, want 0", c)
	}
	if c := codeOf("--fail-if-stale=1ns"); c != 1 {
		t.Errorf("index older than 1ns: exit %d, want 1", c)
	}
	if c := codeOf("--fail-if-stale=soon"); c != 2 {
		t.Errorf("bad duration: exit %d, want 2", c)
	}
	if c := codeOf(); c != 0 {
		t.Errorf("without the flag: exit %d, want 0", c)
	}
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "two")
	if c := codeOf("--fail-if-stale"); c != 1 {
		t.Errorf("index behind HEAD: exit %d, want 1", c)
	}
	if c := codeOf(); c != 0 {
		t.Errorf("without the flag, behind HEAD: exit %d, want 0", c)
	}
}
