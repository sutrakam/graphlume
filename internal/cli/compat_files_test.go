package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestGitContractFilesSkipsOversizeBlobAndReportsIt(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	run := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "small.sql"), []byte("CREATE TABLE a (id int);"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.proto"), []byte(strings.Repeat("x", compatFileMaxBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "x")
	sha := run("rev-parse", "HEAD")

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	files, skipped, err := gitContractFiles(cmd, dir, sha)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["small.sql"]; !ok || len(files) != 1 {
		t.Fatalf("files = %v, want only small.sql", files)
	}
	if len(skipped) != 1 || skipped[0] != "big.proto" {
		t.Fatalf("skipped = %v, want [big.proto]", skipped)
	}
}
