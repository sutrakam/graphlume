package indexer

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The shim runs scip-java's stand-in with empty arrays made safe, on whatever
// bash is installed, and leaves no patched copy behind.
func TestBashShimRunsTheStandInWithAnEmptyArray(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no bash shim on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "bash")
	if err := os.WriteFile(shim, []byte(shimFor(bash, work)), 0o700); err != nil { //nolint:gosec // test shim
		t.Fatal(err)
	}
	standIn := filepath.Join(dir, "scip-java123", "bin", "javac")
	if err := os.MkdirAll(filepath.Dir(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "#!/usr/bin/env bash\nset -eu\nARGS=()\nfor a in \"$@\"; do ARGS+=(\"$a\"); done\nEMPTY=()\necho start \"${EMPTY[@]}\" \"${ARGS[@]}\" end\n"
	if err := os.WriteFile(standIn, []byte(body), 0o700); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	out, err := exec.Command(shim, standIn, "x y").CombinedOutput() //nolint:gosec // test
	if err != nil || strings.TrimSpace(string(out)) != "start x y end" {
		t.Fatalf("shim run: %v\n%s", err, out)
	}
	if left, _ := os.ReadDir(work); len(left) != 0 {
		t.Errorf("patched copies left behind: %v", left)
	}
	// Anything that is not a scip-java stand-in reaches the real bash as is.
	if out, err := exec.Command(shim, "-c", "echo passed").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "passed" { //nolint:gosec // test
		t.Errorf("pass-through: %v\n%s", err, out)
	}
}
