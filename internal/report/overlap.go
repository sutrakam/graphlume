package report

import (
	"fmt"
	"strings"
)

// Overlap kinds: what another pull request's change has to do with this one.
const (
	// OverlapSameSymbol: both pull requests change the symbol.
	OverlapSameSymbol = "same_symbol"
	// OverlapChangesCaller: the other pull request changes a direct caller of
	// a symbol this one changes.
	OverlapChangesCaller = "changes_caller"
	// OverlapChangesCallee: the other pull request changes a symbol that a
	// symbol this one changes calls directly.
	OverlapChangesCallee = "changes_callee"
)

// OverlapReport is `graphlume --json overlap`: the symbols this pull request
// changes that other pull requests change too, or call, or are called by.
// It is computed from evidence files alone.
type OverlapReport struct {
	// This is the evidence file of the pull request the report is for.
	This string `json:"this"`
	// Compared counts the other pull requests whose evidence was read;
	// skipped ones are not counted.
	Compared int           `json:"compared"`
	Overlaps []Overlap     `json:"overlaps"`
	Skipped  []OverlapSkip `json:"skipped"`
}

// OverlapSymbol is one changed symbol, as its evidence file locates it.
type OverlapSymbol struct {
	Symbol string `json:"symbol"`
	FQN    string `json:"fqn"`
	File   string `json:"file"`
	Line   int    `json:"line"`
}

// Overlap is one point where another pull request meets this one.
type Overlap struct {
	// Other labels the other pull request ("#123 (alice)", or its file).
	Other string `json:"other"`
	// Kind is same_symbol, changes_caller or changes_callee.
	Kind   string        `json:"kind"`
	Ours   OverlapSymbol `json:"ours"`
	Theirs OverlapSymbol `json:"theirs"`
	// Confidence is the tier of the edge joining the two symbols (exact or
	// high); empty for same_symbol.
	Confidence string `json:"confidence,omitempty"`
}

// OverlapSkip is another pull request's evidence that was not compared.
type OverlapSkip struct {
	Other  string `json:"other"`
	Reason string `json:"reason"`
}

// Phrase says the overlap in a few words, with each name passed through esc.
func (o Overlap) Phrase(esc func(string) string) string {
	switch o.Kind {
	case OverlapSameSymbol:
		return esc(o.Ours.Symbol) + " changed in both"
	case OverlapChangesCaller:
		return "changes " + esc(o.Theirs.Symbol) + ", a caller of " + esc(o.Ours.Symbol)
	case OverlapChangesCallee:
		return "changes " + esc(o.Theirs.Symbol) + ", called by " + esc(o.Ours.Symbol)
	}
	return esc(o.Kind)
}

// OverlapGroup is the overlaps with one other pull request, in report order.
type OverlapGroup struct {
	Other    string
	Overlaps []Overlap
}

// Groups collects the overlaps by pull request, in the order they first
// appear.
func (r *OverlapReport) Groups() []OverlapGroup {
	var out []OverlapGroup
	at := map[string]int{}
	for _, o := range r.Overlaps {
		i, ok := at[o.Other]
		if !ok {
			i = len(out)
			at[o.Other] = i
			out = append(out, OverlapGroup{Other: o.Other})
		}
		out[i].Overlaps = append(out[i].Overlaps, o)
	}
	return out
}

// overlapsPerPR bounds the overlaps named on one pull request's line.
const overlapsPerPR = 3

// writeOverlap adds the overlap section: one line per other pull request,
// at most rows of them, each naming at most three overlaps. Nothing is
// written when there is no overlap.
func writeOverlap(b *strings.Builder, r *OverlapReport, rows int) {
	if r == nil || len(r.Overlaps) == 0 {
		return
	}
	groups := r.Groups()
	fmt.Fprintf(b, "\n#### Overlapping pull requests\n\n")
	for i, g := range groups {
		if i == rows {
			fmt.Fprintf(b, "\n...and %d more pull request(s)\n", len(groups)-rows)
			break
		}
		var parts []string
		for j, o := range g.Overlaps {
			if j == overlapsPerPR {
				parts = append(parts, fmt.Sprintf("and %d more", len(g.Overlaps)-overlapsPerPR))
				break
			}
			parts = append(parts, o.Phrase(inline))
		}
		fmt.Fprintf(b, "- Overlaps with %s: %s\n", inline(g.Other), strings.Join(parts, "; "))
	}
}
