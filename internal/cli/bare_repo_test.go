package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// CLI end-to-end IN-D6: index in a bare repository indexed its hook samples,
// HEAD, config and objects as source and created .graphlume inside it.
func TestIndexRefusesABareRepository(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	bare := filepath.Join(isolate(t), "r.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"index"}, {"init"}} {
		out, err := run(t, bare, args...)
		var ec *ExitCodeError
		if !errors.As(err, &ec) || ec.Code != exitCodeRefused {
			t.Errorf("%v in a bare repository: err=%v, want a refusal\n%s", args, err, out)
		}
	}
	if _, err := os.Stat(filepath.Join(bare, IndexDir)); err == nil {
		t.Errorf("%s was created inside the bare repository", IndexDir)
	}
}
