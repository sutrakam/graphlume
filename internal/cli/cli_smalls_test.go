package cli

import (
	"strings"
	"testing"
)

// TestHooksStatusOutsideGitSaysSo: in a folder that is not a Git repository,
// hooks status says so instead of suggesting hooks install, which would fail.
func TestHooksStatusOutsideGitSaysSo(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	out, err := run(t, root, "hooks", "status")
	if err != nil {
		t.Fatalf("hooks status: %v\n%s", err, out)
	}
	if strings.Contains(out, "hooks install") || !strings.Contains(out, "not a Git repository") {
		t.Errorf("hooks status outside Git:\n%s", out)
	}
}

// TestCompletionRejectsUnknownShell: an unknown shell is an error, not the
// help text with exit 0.
func TestCompletionRejectsUnknownShell(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	out, err := run(t, root, "completion", "bogus")
	if err == nil {
		t.Errorf("completion bogus succeeded:\n%s", out)
	}
	if out, err := run(t, root, "completion", "bash"); err != nil || !strings.Contains(out, "bash") {
		t.Errorf("completion bash: %v", err)
	}
}

// TestIndexersFixSafeWithNothingToFixSaysSo: --safe on a project that needs
// nothing prints "Nothing to fix." as the listing does, not nothing at all.
func TestIndexersFixSafeWithNothingToFixSaysSo(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "indexers", "fix")
	if err != nil {
		t.Fatalf("indexers fix: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Nothing to fix.") {
		t.Skipf("this machine has fixes to list for an empty folder:\n%s", out)
	}
	out, err = run(t, root, "indexers", "fix", "--safe")
	if err != nil {
		t.Fatalf("indexers fix --safe: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Nothing to fix.") {
		t.Errorf("indexers fix --safe with nothing to fix printed %q", out)
	}
}
