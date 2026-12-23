package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The zero-egress claim is a gate, not a script someone may run: CI and the
// release run it with every connect() traced, and the negative control
// proves the trace catches a connection the program swallows.
func TestZeroEgressIsAGateThatCanFail(t *testing.T) {
	parallelTest(t)
	s := repoFile(t, "scripts/verify-zero-egress.sh")
	for _, want := range []string{"--strace", "--negative-control", "strace -f -qq -e trace=connect,sendto,sendmsg",
		"--cap-add SYS_PTRACE", "connect to a non-loopback address", "/dev/tcp/192.0.2.1/443"} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-zero-egress.sh lacks %q", want)
		}
	}
	for _, wf := range []string{".github/workflows/ci.yml", ".github/workflows/release.yml"} {
		y := repoFile(t, wf)
		if !strings.Contains(y, "scripts/verify-zero-egress.sh --model-asset") || !strings.Contains(y, "--strace") {
			t.Errorf("%s does not run the zero-egress gate with --strace", wf)
		}
		if !strings.Contains(y, "--negative-control") {
			t.Errorf("%s does not prove the gate can fail (--negative-control)", wf)
		}
	}
}

// The full image's claim is proof with no network: the gate runs it with
// --network none on a mixed Go + TypeScript + Python repository and fails
// unless every one of the three languages has compiler-proven files.
func TestZeroEgressChecksTheFullImage(t *testing.T) {
	parallelTest(t)
	s := repoFile(t, "scripts/verify-zero-egress.sh")
	for _, want := range []string{"--full-image", "ZERO_EGRESS_FULL", "--user 65532:65532", "the full image is checked as its own user", "--entrypoint bash",
		"resolve --accuracy exact", "indexers list --strict", "for lang in go typescript python",
		"has no compiler-proven files", "tsconfig.json", "pyproject.toml"} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-zero-egress.sh lacks %q", want)
		}
	}
}

// A container that never ran the check is a failure, not a pass: with a
// docker that "succeeds" without running anything, the gate must exit
// non-zero. This is how macOS's bash 3.2 once turned an empty array under
// set -u into a check that ran nothing and exited 0.
func TestZeroEgressFailsWhenTheContainerNeverRanTheCheck(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	bin := t.TempDir()
	fake := "#!/bin/sh\ncase \"$1\" in info) [ \"$2\" = --format ] && echo aarch64; exit 0;; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fake), 0o755); err != nil { //nolint:gosec // G306: a test stub that must run
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "verify-zero-egress.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, "--full-image", "graphlume-full:test") //nolint:gosec // G204: the repository's own script
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMPDIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the gate passed though the container ran nothing:\n%s", out)
	}
	if !strings.Contains(string(out), "did not run to its PASS line") {
		t.Errorf("output does not say why:\n%s", out)
	}
}
