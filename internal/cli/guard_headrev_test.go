package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestCollectGuardFindingsReadsTheHeadRevisionNotTheCheckout pins the GitHub
// App path: the pull request lives in a fetched ref, the clone has something
// else checked out, and guard must describe the pull request.
func TestCollectGuardFindingsReadsTheHeadRevisionNotTheCheckout(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	clean := "package pay\n\nimport \"testing\"\n\nfunc TestPack(t *testing.T) {\n\tif 42 != 42 {\n\t\tt.Fatal(\"x\")\n\t}\n}\n"
	initGitRepoForGuard(t, root, map[string]string{"go.mod": "module example.com/app\n\ngo 1.24\n", "pay/pack_test.go": clean})
	gitc := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitc("tag", "base")
	gitc("checkout", "-q", "-b", "pr")
	if err := os.WriteFile(filepath.Join(root, "pay", "pack_test.go"), []byte("package pay\n\nimport \"testing\"\n\nfunc TestPack(t *testing.T) {\n\tt.Skip(\"skip\")\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitc("commit", "-qam", "pr")
	gitc("tag", "tip")
	gitc("checkout", "-q", "base")

	g := &Global{cfg: config.Config{RepoRoot: root}}
	g.dbOverride = filepath.Join(t.TempDir(), "none.db")
	ctx := context.Background()
	wt, _, err := collectGuardFindings(ctx, g, "base", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(wt) != 0 {
		t.Fatalf("working tree at base: %d findings, want 0", len(wt))
	}
	at, n, err := collectGuardFindings(ctx, g, "base", "tip", 5)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(at) == 0 {
		t.Fatalf("head revision: checked %d file(s), %d finding(s); want the pull request's skip found", n, len(at))
	}
}
