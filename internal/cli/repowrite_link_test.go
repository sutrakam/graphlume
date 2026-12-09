//go:build !windows

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// linkedRepo is a repository (it has .git) beside a directory outside it
// that holds victim, a file the user owns.
func linkedRepo(t *testing.T) (root, outside, victim string) {
	t.Helper()
	root, outside = t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	victim = filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, outside, victim
}

// TestWriteFileAtomicRefusesALinkOutOfTheRepository: a repository can commit
// .mcp.json, .claudeignore or any file GraphLume writes as a link to a file
// of the user's (../../.zshrc). writeFileAtomicMode resolved the link and
// rewrote its target.
func TestWriteFileAtomicRefusesALinkOutOfTheRepository(t *testing.T) {
	parallelTest(t)
	root, _, victim := linkedRepo(t)
	link := filepath.Join(root, ".mcp.json")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	err := writeFileAtomic(link, []byte(`{"mcpServers":{}}`))
	if err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("writeFileAtomic through a link out of the repository = %v; want it refused", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "{}\n" {
		t.Fatalf("the link's target was rewritten: %q", b)
	}
}

// TestWriteFileAtomicRefusesALinkedDirectory: the same through a linked
// directory (.cursor -> elsewhere), where the file itself is no link.
func TestWriteFileAtomicRefusesALinkedDirectory(t *testing.T) {
	parallelTest(t)
	root, outside, _ := linkedRepo(t)
	if err := os.Symlink(outside, filepath.Join(root, ".cursor")); err != nil {
		t.Fatal(err)
	}
	err := writeFileAtomic(filepath.Join(root, ".cursor", "mcp.json"), []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("writeFileAtomic into a linked directory = %v; want it refused", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "mcp.json")); err == nil {
		t.Fatal("a file was created outside the repository")
	}
}

// TestWriteFileAtomicFollowsLinksItMay: a link that stays inside the
// repository is followed, and so is a link in a directory that is in no
// repository (a user's dotfiles: ~/.claude/settings.json -> ~/dotfiles/...).
func TestWriteFileAtomicFollowsLinksItMay(t *testing.T) {
	parallelTest(t)
	root, _, _ := linkedRepo(t)
	if err := os.WriteFile(filepath.Join(root, "real.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.json", filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(root, ".mcp.json"), []byte("in")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "real.json")); string(b) != "in" {
		t.Fatalf("real.json = %q", b)
	}

	home, dotfiles := t.TempDir(), t.TempDir()
	target := filepath.Join(dotfiles, "settings.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(home, "settings.json"), []byte("user")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "user" {
		t.Fatalf("the user's own linked config = %q", b)
	}
}

// TestInstallRefusesALinkedProjectConfig: the project-scoped MCP configs
// install writes (.mcp.json and the like) are files of the repository.
func TestInstallRefusesALinkedProjectConfig(t *testing.T) {
	parallelTest(t)
	root, _, victim := linkedRepo(t)
	if err := os.Symlink(victim, filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	results, err := installClients(home, root, agentServerSpec{Command: "graphlume", Args: []string{"serve"}}, true, false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "{}\n" {
		t.Fatalf("install rewrote the link's target: %q (results %+v)", b, results)
	}
	found := false
	for _, r := range results {
		if r.Path == filepath.Join(root, ".mcp.json") {
			found = true
			if r.Action != "manual" || !strings.Contains(r.Note, "outside the repository") {
				t.Errorf("result for the linked .mcp.json = %+v; want a manual step naming the link", r)
			}
		}
	}
	if !found {
		t.Errorf("no result for the linked .mcp.json: %+v", results)
	}
}

// TestClaudeHookSetupRefusesALinkedIgnoreFile: the auditor's case. A
// committed .claudeignore -> ../../.zshrc is refused before anything is
// written (setupClaudeHookMode checks every file with insideProject).
func TestClaudeHookSetupRefusesALinkedIgnoreFile(t *testing.T) {
	parallelTest(t)
	root, _, victim := linkedRepo(t)
	if err := os.Symlink(victim, filepath.Join(root, ".claudeignore")); err != nil {
		t.Fatal(err)
	}
	if _, err := setupClaudeHook(root); err == nil {
		t.Fatal("setupClaudeHook accepted a .claudeignore that links out of the repository")
	}
	if b, _ := os.ReadFile(victim); string(b) != "{}\n" {
		t.Fatalf("the link's target was changed: %q", b)
	}
	if _, err := addLine(filepath.Join(root, ".claudeignore"), teeIgnore); err == nil {
		t.Fatal("addLine appended through a link out of the repository")
	}
	if b, _ := os.ReadFile(victim); string(b) != "{}\n" {
		t.Fatalf("addLine changed the link's target: %q", b)
	}
}
