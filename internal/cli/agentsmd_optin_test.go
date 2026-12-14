package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runInitIn runs `init` with args on dir and returns its stdout.
func runInitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := newInitCmd(&Global{Project: dir})
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	if err := cmd.Execute(); err != nil {
		t.Fatalf("init %v: %v\nstderr: %s", args, err, errOut.String())
	}
	return out.String()
}

// staleAgentsMD is an AGENTS.md whose GraphLume block an older version wrote.
const staleAgentsMD = "# Team notes\n\n" + agentGuidanceOpen + "\nold GraphLume text\n" + agentGuidanceClose + "\n"

func TestInitWithoutAgentsMDCreatesNoAGENTSFile(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	out := runInitIn(t, dir, "--rules")
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("init --rules created AGENTS.md without --agents-md (stat: %v)", err)
	}
	if strings.Count(out, agentsMDSkipped) != 1 {
		t.Errorf("init does not say once that AGENTS.md was skipped and how to opt in:\n%s", out)
	}
}

func TestInitAgentsMDWritesTheBlock(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	out := runInitIn(t, dir, "--agents-md")
	got := readFileT(t, filepath.Join(dir, "AGENTS.md"))
	if !strings.Contains(got, agentGuidanceOpen) || !strings.Contains(got, agentGuidanceClose) {
		t.Fatalf("init --agents-md wrote no GraphLume block:\n%s", got)
	}
	if strings.Contains(out, agentsMDSkipped) {
		t.Errorf("init --agents-md still says AGENTS.md was skipped:\n%s", out)
	}
}

func TestAnExistingAGENTSBlockIsLeftAloneWithoutTheFlag(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	putFile(t, path, staleAgentsMD)
	runInitIn(t, dir, "--rules")
	if got := readFileT(t, path); got != staleAgentsMD {
		t.Errorf("init --rules changed AGENTS.md without --agents-md:\n%s", got)
	}
}

func TestAnExistingAGENTSBlockIsUpdatedWithTheFlag(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	putFile(t, path, staleAgentsMD)
	runInitIn(t, dir, "--agents-md")
	got := readFileT(t, path)
	if strings.Contains(got, "old GraphLume text") || !strings.Contains(got, agentGuidance) {
		t.Errorf("init --agents-md did not bring the block up to date:\n%s", got)
	}
	if !strings.HasPrefix(got, "# Team notes\n") {
		t.Errorf("the user's own text was lost:\n%s", got)
	}
}

func TestNoSkipNoteWhenAGENTSBlockIsCurrent(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	if err := injectAgentGuidanceTo(&bytes.Buffer{}, dir, false, true); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := injectAgentGuidanceTo(&out, dir, false, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), agentsMDSkipped) {
		t.Errorf("the skip note is printed though nothing would have been written:\n%s", out.String())
	}
}

func TestCleanStillRemovesTheAGENTSBlock(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	putFile(t, path, "# Team notes\n")
	runInitIn(t, dir, "--agents-md")
	if !strings.Contains(readFileT(t, path), agentGuidanceOpen) {
		t.Fatal("init --agents-md wrote no block to clean")
	}
	if _, err := cleanProjectGuidance(dir, false); err != nil {
		t.Fatalf("clean: %v", err)
	}
	if got := readFileT(t, path); strings.Contains(got, agentGuidanceOpen) || !strings.Contains(got, "# Team notes") {
		t.Errorf("clean did not remove only the GraphLume block:\n%s", got)
	}
}

func TestSetupAgentsMDDryRunPlansTheFile(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	cmd := newSetupCmd(&Global{Project: dir})
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--dry-run", "--no-index", "--agents-md"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("setup --agents-md --dry-run: %v\n%s", err, errOut.String())
	}
	if !strings.Contains(out.String(), "would create AGENTS.md") || strings.Contains(out.String(), agentsMDSkipped) {
		t.Errorf("setup --agents-md does not plan AGENTS.md:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); err == nil {
		t.Error("a dry run wrote AGENTS.md")
	}
}

func TestSetupAgentsMDWithNoRulesIsRefused(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	cmd := newSetupCmd(&Global{Project: dir})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--dry-run", "--no-index", "--no-rules", "--agents-md"})
	if err := cmd.Execute(); !errors.Is(err, errInvalidArgument) {
		t.Errorf("setup --agents-md --no-rules: err = %v, want an invalid-argument error", err)
	}
}
