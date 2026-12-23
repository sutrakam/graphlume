package mcp

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/packaging"
)

// skillFile matches the skill files the plugin trees ship: a SKILL.md per
// skill directory for Claude Code and Factory, a rule file for Cursor. The
// plugin's README and its agents/ subagent are not skills.
var skillFile = regexp.MustCompile(`^((claude-plugin|factory)/skills/[^/]+/SKILL\.md|cursor/rules/[^/]+\.mdc)$`)

// TestSkillsReferenceRealActions: every action a shipped skill names exists
// at the front door, and every skill says to stop on an unreliable answer.
func TestSkillsReferenceRealActions(t *testing.T) {
	parallelTest(t)
	re := regexp.MustCompile(`action='([a-z_]+)'`)
	files := 0
	err := fs.WalkDir(packaging.Skills, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !skillFile.MatchString(p) {
			return err
		}
		b, err := fs.ReadFile(packaging.Skills, p)
		if err != nil {
			return err
		}
		files++
		ms := re.FindAllStringSubmatch(string(b), -1)
		if len(ms) == 0 {
			t.Errorf("%s names no action", p)
		}
		for _, m := range ms {
			if !slices.Contains(frontdoorActions, m[1]) {
				t.Errorf("%s names unknown action %q", p, m[1])
			}
		}
		if !strings.Contains(string(b), "UNKNOWN") || !strings.Contains(string(b), "UNRELIABLE") {
			t.Errorf("%s lacks the stop rule", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 15 {
		t.Errorf("want 15 skill files (5 skills x 3 clients), got %d", files)
	}
}

// TestExplorerAgentReferencesRealActions: every action the packaged explorer
// subagent names (in backticks) exists at the front door, it names at least
// one, and it carries the stop rule.
func TestExplorerAgentReferencesRealActions(t *testing.T) {
	parallelTest(t)
	b, err := fs.ReadFile(packaging.Skills, "claude-plugin/agents/graphlume-explorer.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	ms := regexp.MustCompile("`([a-z_]+)`").FindAllStringSubmatch(text, -1)
	if len(ms) == 0 {
		t.Error("the explorer agent names no action")
	}
	for _, m := range ms {
		if !slices.Contains(frontdoorActions, m[1]) {
			t.Errorf("the explorer agent names unknown action %q", m[1])
		}
	}
	if !strings.Contains(text, "UNKNOWN") || !strings.Contains(text, "UNRELIABLE") {
		t.Error("the explorer agent lacks the stop rule")
	}
}
