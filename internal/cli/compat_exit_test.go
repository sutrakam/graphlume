package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// CLI end-to-end CFG-9: compat --fail-on exited 3 for a change at the
// level named, the code of "could not answer" (a missing base index), so CI could
// not tell the two apart. A verdict is exit 1.
func TestCompatFailOnIsAVerdict(t *testing.T) {
	parallelTest(t)
	r := newImpactRepo(t)
	r.write(t, "go.mod", "module example.com/lib\n\ngo 1.22\n")
	r.write(t, "lib.go", "package lib\n\n// Helper is the public entry point.\nfunc Helper(a int) int { return a }\n")
	r.commit(t, "base", "go.mod", "lib.go")
	r.index(t)
	base := filepath.Join(t.TempDir(), "base.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(filepath.Join(r.dir, IndexDir, IndexFile+suffix))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(base+suffix, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.write(t, "lib.go", "package lib\n\n// Helper is the public entry point.\nfunc Helper(a, b int) int { return a + b }\n")
	r.commit(t, "break Helper", "lib.go")
	r.index(t)

	code := func(args ...string) int {
		out, err := run(t, r.root, args...)
		var ec *ExitCodeError
		switch {
		case err == nil:
			return 0
		case errors.As(err, &ec):
			return ec.Code
		default:
			t.Logf("%v: %v\n%s", args, err, out)
			return -1
		}
	}
	if c := code("compat", "--base", "HEAD~1", "--base-index", base); c != 0 {
		t.Fatalf("compat without --fail-on: exit %d, want 0", c)
	}
	// A changed signature is RISKY to compat.
	if c := code("compat", "--base", "HEAD~1", "--base-index", base, "--fail-on", "risky"); c != exitCodeVerdict {
		t.Errorf("compat --fail-on risky on a risky change: exit %d, want %d", c, exitCodeVerdict)
	}
	if c := code("compat", "--base", "HEAD~1", "--fail-on", "nonsense"); c != exitCodeUsage {
		t.Errorf("compat --fail-on nonsense: exit %d, want %d", c, exitCodeUsage)
	}
}
