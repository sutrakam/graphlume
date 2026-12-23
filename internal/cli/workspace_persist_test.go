package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceIsRememberedAndAnExplicitFlagWins(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, IndexDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := persistWorkspace(root, "api"); err != nil {
		t.Fatal(err)
	}
	if got := persistedWorkspace(root); got != "api" {
		t.Fatalf("persistedWorkspace = %q, want api", got)
	}
	if err := persistWorkspace(root, ""); err != nil {
		t.Fatal(err)
	}
	if got := persistedWorkspace(root); got != "" {
		t.Fatalf("after clearing: %q", got)
	}
	if err := persistWorkspace(root, "../x\n"); err == nil {
		t.Fatal("a name that is not a workspace name was stored")
	}
}

func TestInitWorkspaceScopesLaterIndexRuns(t *testing.T) {
	parallelTest(t)
	root := goWorkMonorepo(t, nil)
	if out, err := run(t, root, "init", "--force", "--workspace", "services/orders"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if got := persistedWorkspace(root); got != "services/orders" {
		t.Fatalf("persisted = %q", got)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if slices.Contains(indexedGoFiles(t, root), "services/billing/bill.go") {
		t.Fatal("index without --workspace forgot the workspace init chose")
	}
}
