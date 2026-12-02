package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeManifest(t *testing.T, root, body string) {
	t.Helper()
	dir := filepath.Join(root, ".graphlume")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceManifestRefusesAServicePathOutsideTheRoot(t *testing.T) {
	for _, p := range []string{"../elsewhere", "/etc", "a/../../b"} {
		root := t.TempDir()
		writeManifest(t, root, "services:\n  - name: ok\n    path: services/ok\n  - name: bad\n    path: "+p+"\n")
		_, err := DetectWorkspace(root)
		if err == nil || !strings.Contains(err.Error(), "bad") {
			t.Errorf("path %q: err = %v, want a refusal naming the service", p, err)
		}
	}
}

func TestWorkspaceManifestRefusesAServiceLinkedOutOfTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	writeManifest(t, root, "services:\n  - name: ok\n    path: services/ok\n  - name: bad\n    path: linked/svc\n")
	if _, err := DetectWorkspace(root); err == nil {
		t.Fatal("a service under a link out of the root was accepted")
	}
}

func TestWorkspaceManifestLargerThanOneMiBIsRefused(t *testing.T) {
	root := t.TempDir()
	writeManifest(t, root, "services:\n"+strings.Repeat("# padding padding padding padding\n", 40_000))
	_, err := DetectWorkspace(root)
	if err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("err = %v, want a refusal naming the 1 MiB limit", err)
	}
}

func TestWorkspaceManifestLinkedOutOfTheRootIsRefused(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeManifest(t, outside, "services:\n  - name: a\n    path: a\n  - name: b\n    path: b\n")
	if err := os.Symlink(filepath.Join(outside, ".graphlume"), filepath.Join(root, ".graphlume")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := DetectWorkspace(root); err == nil {
		t.Fatal("a manifest read through a link out of the root was accepted")
	}
}
