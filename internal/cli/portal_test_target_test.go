package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The portal browser tests need Node. When none is found, make portal-test
// must fail and say so, never skip silently.
func TestPortalTestTargetFailsLoudlyWithoutNode(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("make and sh are not part of the Windows test setup")
	}
	make, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not installed")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// A PATH holding only the tools the target itself needs, and no node.
	bin := t.TempDir()
	for _, tool := range []string{"sh", "dirname", "ls", "head", "sort", "uname", "cat", "env"} {
		p, lerr := exec.LookPath(tool)
		if lerr != nil {
			continue
		}
		if lerr = os.Symlink(p, filepath.Join(bin, tool)); lerr != nil {
			t.Fatal(lerr)
		}
	}
	home := t.TempDir()
	cmd := exec.Command(make, "-C", root, "portal-test") //nolint:gosec // the repo's own make target
	cmd.Env = []string{
		"PATH=" + bin, "HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"GRAPHLUME_TOOLCHAIN_DIR=" + filepath.Join(home, "none"),
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("make portal-test exited 0 without node:\n%s", out)
	}
	if !strings.Contains(string(out), "portal browser tests not run: no Node") {
		t.Fatalf("make portal-test did not say why:\n%s", out)
	}
}
