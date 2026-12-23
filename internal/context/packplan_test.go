package context

import (
	"fmt"
	"strings"
	"testing"
)

func manySections() []PackSection {
	var s []PackSection
	for _, p := range PackParts {
		for i := 0; i < 6; i++ {
			s = append(s, PackSection{Part: p, Label: fmt.Sprintf("%s #%d", p, i),
				Body: strings.Repeat("line of content here\n", 40), Rank: i})
		}
	}
	return s
}

func TestPackStaysWithinBudget(t *testing.T) {
	for _, b := range []int{500, 1000, 4000, 12000, 20000} {
		res := PlanPack(manySections(), b)
		if got := res.Tokens(); got > b {
			t.Errorf("budget %d: pack is %d tokens", b, got)
		}
		if res.Cut == 0 && b < 12000 {
			t.Errorf("budget %d: nothing cut from a pack far over it", b)
		}
	}
}

func TestPackPrefersExactEdges(t *testing.T) {
	secs := []PackSection{
		{Part: PackPartRelations, Label: "medium edge", Body: strings.Repeat("m", 200), Rank: 2},
		{Part: PackPartRelations, Label: "exact edge", Body: strings.Repeat("e", 200), Rank: 4},
		{Part: PackPartRelations, Label: "high edge", Body: strings.Repeat("h", 200), Rank: 3},
	}
	res := PlanPack(secs, 200)
	if len(res.Sections) < 2 || res.Sections[0].Label != "exact edge" || res.Sections[1].Label != "high edge" {
		t.Fatalf("sections not in confidence order: %+v", res.Sections)
	}
}

func TestPackKeepsUncertainHeaderWhenCut(t *testing.T) {
	secs := []PackSection{{Part: PackPartRelations, Label: "callers of Run",
		Header: "UNKNOWN: the call graph is not resolved", Body: strings.Repeat("caller line\n", 200)}}
	res := PlanPack(secs, 300)
	if len(res.Sections) != 1 || !res.Sections[0].Shortened {
		t.Fatalf("want one shortened section, got %+v", res.Sections)
	}
	lines := strings.Split(res.Sections[0].Text, "\n")
	if lines[1] != "UNKNOWN: the call graph is not resolved" {
		t.Errorf("header is not first after the label: %q", lines[:2])
	}
}

func TestPackMarksIncompleteWhenCut(t *testing.T) {
	small := PlanPack([]PackSection{{Part: PackPartCited, Label: "a", Body: "x"}}, 4000)
	if small.Cut != 0 || strings.Contains(small.Render(), "INCOMPLETE") {
		t.Errorf("nothing cut must not say INCOMPLETE:\n%s", small.Render())
	}
	big := PlanPack(manySections(), 500)
	out := big.Render()
	if big.Cut == 0 || !strings.HasSuffix(strings.Split(out, "\n")[len(strings.Split(out, "\n"))-1], "ask with a larger budget or for the part itself.") {
		t.Errorf("a cut pack must end with INCOMPLETE:\n%s", out)
	}
	if !strings.Contains(out, "PARTS (included / cut)") {
		t.Errorf("parts table missing")
	}
}
