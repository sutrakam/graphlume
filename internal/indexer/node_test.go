package indexer

import "testing"

func TestParseNodeMajor(t *testing.T) {
	for in, want := range map[string]int{"v24.22.3": 24, "v18.0.0\n": 18, "26.14.0": 26} {
		if got, ok := ParseNodeMajor(in); !ok || got != want {
			t.Errorf("ParseNodeMajor(%q) = %d,%v want %d", in, got, ok, want)
		}
	}
	if _, ok := ParseNodeMajor("node: command not found"); ok {
		t.Error("garbage parsed")
	}
}

func TestNodePreflight(t *testing.T) {
	cases := []struct {
		banner          string
		blocked, advise bool
	}{
		{"v16.20.2", true, false},
		{"v18.20.0", false, true},
		{"v20.20.2", false, false},
		{"v24.22.3", false, false},
		{"v27.0.0", false, true},
		{"", false, false}, // probe skipped: say nothing
	}
	for _, c := range cases {
		block, adv := nodePreflight(c.banner)
		if (block != "") != c.blocked || (adv != "") != c.advise {
			t.Errorf("%q: block=%q advisory=%q", c.banner, block, adv)
		}
	}
}

func TestPlanStepBlocksAnOldNode(t *testing.T) {
	plan := &Plan{Runner: RunnerNative, Toolchain: Toolchain{Tools: map[Tool]ToolStatus{
		ToolNode: {Tool: ToolNode, Present: true, Version: "v16.20.2"},
	}}}
	step := Step{Project: Project{Language: LangTypeScript}}
	applyNodePreflight(plan, &step)
	if !step.Blocked || step.Reason == "" {
		t.Fatalf("step = %+v", step)
	}
}
