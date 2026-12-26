package cli

import (
	"strings"
	"testing"
)

func TestInstructionChecks(t *testing.T) {
	big, half := strings.Repeat("rule. ", 4000), strings.Repeat("rule. ", 1500)
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"none", map[string]string{"README.md": big}, nil},
		{"an ordinary one", map[string]string{"CLAUDE.md": half}, nil},
		{"a large one", map[string]string{"CLAUDE.md": big}, []string{"CLAUDE.md is 24 KB, about 6000 tokens"}},
		{"large through its imports", map[string]string{"CLAUDE.md": "See @docs/a.md and\n@docs/b.md\n", "docs/a.md": half, "docs/b.md": half + "\n@a.md"},
			[]string{"with the 2 file(s) it imports"}},
		{"an import shown as an example", map[string]string{"CLAUDE.md": "```\n@docs/a.md\n```\n", "docs/a.md": big}, nil},
		{"an import outside the project", map[string]string{"CLAUDE.md": "@../../../../../etc/services\n"}, nil},
		{"CLAUDE.md that is AGENTS.md", map[string]string{"CLAUDE.md": "@AGENTS.md\n", "AGENTS.md": big}, []string{"CLAUDE.md is"}},
		{"AGENTS.md alone", map[string]string{"AGENTS.md": big}, []string{"AGENTS.md is"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeFiles(t, root, c.files)
			got := instructionChecks(root)
			if len(got) != len(c.want) {
				t.Fatalf("%+v", got)
			}
			for i, w := range c.want {
				if got[i].Status != "warn" || !strings.Contains(got[i].Detail, w) {
					t.Errorf("%+v, want %q", got[i], w)
				}
			}
		})
	}
}
