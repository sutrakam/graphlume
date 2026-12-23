package mcp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

type failingReports struct{ msg string }

func (f failingReports) Run(context.Context, ...string) (ReportOutput, error) {
	return ReportOutput{}, errors.New(f.msg)
}

// A report command's error names the index by its absolute path; the answer
// names it relative to the repository, so it does not disclose where the
// repository, and the user's home, is (E2E D18).
func TestAReportErrorDoesNotDiscloseTheRepositoryPath(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	db := filepath.Join(root, ".graphlume", "index.db")
	fs := serverFor(t, func(b *indexBuilder) { b.fileText("p.go", "go", "package p\n") }, withRepoRoot(root),
		func(d *Deps) {
			d.Reports = failingReports{msg: `no indexed run matches "999": nothing in ` + db + ` was indexed at that ref.`}
		})
	text := resultText(callTool(t, fs.sess, "rundiff", map[string]any{"from": "999"}))
	if strings.Contains(text, root) {
		t.Fatalf("the answer discloses the repository path %s:\n%s", root, text)
	}
	if !strings.Contains(text, "nothing in .graphlume/index.db was indexed") {
		t.Errorf("the index is not named relative to the repository:\n%s", text)
	}
}
