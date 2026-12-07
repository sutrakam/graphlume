package cli

import (
	"strings"
	"testing"
)

// The zero-egress claim is a gate, not a script someone may run: CI and the
// release run it with every connect() traced, and the negative control
// proves the trace catches a connection the program swallows.
func TestZeroEgressIsAGateThatCanFail(t *testing.T) {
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
	s := repoFile(t, "scripts/verify-zero-egress.sh")
	for _, want := range []string{"--full-image", "ZERO_EGRESS_FULL", "--user 65532:65532", "the full image is checked as its own user", "--entrypoint bash",
		"resolve --accuracy exact", "indexers list --strict", "for lang in go typescript python",
		"has no compiler-proven files", "tsconfig.json", "pyproject.toml"} {
		if !strings.Contains(s, want) {
			t.Errorf("verify-zero-egress.sh lacks %q", want)
		}
	}
}
