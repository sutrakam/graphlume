package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const guardGoTest = `package pay

import "testing"

func TestPack(t *testing.T) {
	got := 42
	if got != 42 {
		t.Fatalf("want 42, got %d", got)
	}
}
`

func guardSkipRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	initGitRepoForGuard(t, root, map[string]string{
		"go.mod":           "module example.com/app\n\ngo 1.24\n",
		"pay/pack_test.go": guardGoTest,
		"lib/app.rb":       "def total\n  1\nend\n",
	})
	if _, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	return root
}

// A changed file guard diff has no queries for passes, and is listed as
// skipped rather than dropped without a word.
func TestGuardDiffSkipsAnUnsupportedFileAndSaysSo(t *testing.T) {
	parallelTest(t)
	root := guardSkipRepo(t)
	if err := os.WriteFile(filepath.Join(root, "lib", "app.rb"), []byte("def total\n  2\nend\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := exitCode(t, root, "guard", "diff", "--base", "HEAD", "--format", "json")
	if code != 0 {
		t.Fatalf("exit %d, want 0: an unsupported file must not fail the run\n%s", code, out)
	}
	var got guardDiffOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.FilesChecked != 0 || len(got.Skipped) != 1 || got.Skipped[0].Path != "lib/app.rb" || got.Skipped[0].Reason != guardSkipUnsupported {
		t.Errorf("files_checked %d, skipped %+v; want 0 and lib/app.rb as %q", got.FilesChecked, got.Skipped, guardSkipUnsupported)
	}
	text, code := exitCode(t, root, "guard", "diff", "--base", "HEAD")
	if code != 0 || !strings.Contains(text, "skipped: unsupported language: lib/app.rb") {
		t.Errorf("text output (exit %d) does not report the skip:\n%s", code, text)
	}
}

// A blocking finding in a supported file still fails the run when an
// unsupported file changed beside it.
func TestGuardDiffStillBlocksBesideASkippedFile(t *testing.T) {
	parallelTest(t)
	root := guardSkipRepo(t)
	if err := os.WriteFile(filepath.Join(root, "lib", "app.rb"), []byte("def total\n  2\nend\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eroded := "package pay\n\nimport \"testing\"\n\nfunc TestPack(t *testing.T) {\n\tt.Skip(\"skip\")\n}\n"
	if err := os.WriteFile(filepath.Join(root, "pay", "pack_test.go"), []byte(eroded), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code := exitCode(t, root, "guard", "diff", "--base", "HEAD", "--format", "json")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	var got guardDiffOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.FilesChecked != 1 || got.BlockCount == 0 || len(got.Skipped) != 1 {
		t.Errorf("files_checked %d, block_count %d, skipped %+v; want 1, >0 and one skip", got.FilesChecked, got.BlockCount, got.Skipped)
	}
}
