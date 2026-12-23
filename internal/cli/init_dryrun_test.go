package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// treeHash fingerprints every path, mode and content under dir.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	var paths []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		h.Write([]byte(p + "\n"))
		if b, err := os.ReadFile(p); err == nil {
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestInitDryRunWritesNothing(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git unavailable: %v %s", err, out)
	}
	// A client config dir that exists, so the agent step has something to report.
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	beforeRoot, beforeHome := treeHash(t, root), treeHash(t, home)

	cmd := newInitCmd(&Global{Project: root})
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--all", "--dry-run"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("init --all --dry-run: %v\n%s", err, errOut.String())
	}

	if got := treeHash(t, root); got != beforeRoot {
		t.Errorf("the project changed under --dry-run")
	}
	if got := treeHash(t, home); got != beforeHome {
		t.Errorf("the home directory changed under --dry-run")
	}
	text := out.String()
	for _, want := range []string{
		filepath.Join(root, IndexDir, IndexFile), "AGENTS.md", "post-commit", "post-merge", "post-checkout", "post-rewrite",
		"Nothing was written",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the plan does not mention %q:\n%s", want, text)
		}
	}
}
