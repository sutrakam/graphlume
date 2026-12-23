package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkOrFatal creates a symlink. Windows needs Developer Mode or an
// elevated shell for that; the CI runner has both, so failing here is a broken
// environment, not a reason to pass.
func symlinkOrFatal(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s -> %s: %v", link, target, err)
	}
}

func putFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readOnly(t *testing.T, p string) {
	t.Helper()
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
}

func TestGuidanceNeverWritesThroughASymlink(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.md")
	putFile(t, outside, "# victim\n")
	symlinkOrFatal(t, outside, filepath.Join(root, "CLAUDE.md"))
	putFile(t, filepath.Join(root, "GEMINI.md"), "# gemini\n")

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, true); err != nil {
		t.Fatalf("a refused file is not a failure: %v\n%s", err, out.String())
	}
	if got := readFileT(t, outside); got != "# victim\n" {
		t.Errorf("the file outside the project changed:\n%s", got)
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (symlink)") {
		t.Errorf("the skip is not reported:\n%s", out.String())
	}
	if !strings.Contains(readFileT(t, filepath.Join(root, "GEMINI.md")), agentGuidanceOpen) {
		t.Error("the files after the refused one were not updated")
	}
}

func TestCleanLeavesASymlinkedInstructionFileAlone(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim.md")
	before := "# victim\n\n\n" + agentGuidance // what an older version left there
	putFile(t, outside, before)
	link := filepath.Join(root, "CLAUDE.md")
	symlinkOrFatal(t, outside, link)

	if _, err := cleanProjectGuidance(root, false); err != nil {
		t.Fatalf("clean: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("clean replaced the symlink: %v %v", fi, err)
	}
	if got := readFileT(t, outside); got != before {
		t.Errorf("clean reached through the link:\n%s", got)
	}
}

func TestGuidanceLeavesAHardLinkedFileAlone(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "shared-rules")
	putFile(t, outside, "shared rules\n")
	inside := filepath.Join(root, ".cursorrules")
	if err := os.Link(outside, inside); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(inside)

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, false); err != nil {
		t.Fatal(err)
	}
	if got := readFileT(t, outside); got != "shared rules\n" {
		t.Errorf("the other name of the file changed:\n%s", got)
	}
	after, _ := os.Stat(inside)
	if !os.SameFile(before, after) {
		t.Error("the hard link was broken")
	}
	if !strings.Contains(out.String(), "skipped .cursorrules (hard-linked)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestAReadOnlyInstructionFileIsSkippedNotFatal(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	ro := filepath.Join(root, "CLAUDE.md")
	putFile(t, ro, "# mine\n")
	readOnly(t, ro)
	putFile(t, filepath.Join(root, "GEMINI.md"), "# gemini\n")

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, false); err != nil {
		t.Fatalf("a read-only file is a skip: %v\n%s", err, out.String())
	}
	if got := readFileT(t, ro); got != "# mine\n" {
		t.Errorf("a read-only file was written:\n%s", got)
	}
	if !strings.Contains(readFileT(t, filepath.Join(root, "GEMINI.md")), agentGuidanceOpen) {
		t.Error("the files after the read-only one were not updated")
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (read-only)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestCleanLeavesAReadOnlyFileAsItIs(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	ro := filepath.Join(root, "CLAUDE.md")
	before := "# mine\n\n\n" + agentGuidance
	putFile(t, ro, before)
	readOnly(t, ro)
	beforeInfo, _ := os.Stat(ro)

	actions, err := cleanProjectGuidance(root, false)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, _ := os.Stat(ro)
	if got := readFileT(t, ro); got != before || !os.SameFile(beforeInfo, afterInfo) {
		t.Errorf("clean rewrote a read-only file")
	}
	if !strings.Contains(strings.Join(actions, "\n"), "Skipped CLAUDE.md (read-only)") {
		t.Errorf("actions: %v", actions)
	}
}

func TestAnOversizedInstructionFileIsNotAppendedTo(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	big := strings.Repeat("x", 300<<10) + "\n"
	putFile(t, filepath.Join(root, "CLAUDE.md"), big)

	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, root, false, false); err != nil {
		t.Fatal(err)
	}
	if got := readFileT(t, filepath.Join(root, "CLAUDE.md")); got != big {
		t.Error("the block was appended past the size GraphLume reads back")
	}
	if !strings.Contains(out.String(), "skipped CLAUDE.md (oversized)") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestInstallAndCleanPreserveSymlinkedUserMCPConfig(t *testing.T) {
	parallelTest(t)
	home := t.TempDir()
	root := t.TempDir()
	targetDir := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(targetDir, "claude.json")
	if err := os.WriteFile(target, []byte(`{"mcpServers":{"other":{"command":"other"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".claude.json")
	symlinkOrFatal(t, target, link)

	spec := agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: []string{"serve"}}
	if _, err := installClients(home, root, spec, false, false, false, []string{"Claude Code"}); err != nil {
		t.Fatalf("installClients: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("install replaced the symlink at %s: fi=%v err=%v", link, fi, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("install changed target mode to %v (err=%v), want 0640", fi.Mode().Perm(), err)
	}
	if got := readFileT(t, target); !strings.Contains(got, `"graphlume"`) {
		t.Fatalf("install did not update target %s:\n%s", target, got)
	}

	if _, err := cleanAgentConfigs(home, root, false); err != nil {
		t.Fatalf("cleanAgentConfigs: %v", err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("clean replaced the symlink at %s: fi=%v err=%v", link, fi, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("clean changed target mode to %v (err=%v), want 0640", fi.Mode().Perm(), err)
	}
	if got := readFileT(t, target); strings.Contains(got, `"graphlume"`) || !strings.Contains(got, `"other"`) {
		t.Fatalf("clean did not remove graphlume from target %s:\n%s", target, got)
	}
}
