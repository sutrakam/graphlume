package context

import (
	"fmt"
	"sort"
	"strings"
)

// The budget-planned pack: the `pack` action collects sections from answers
// the server already gives (cited line ranges, declarations, relationships,
// condensed bodies) and this planner only orders them, fits them to a token
// budget and says what it cut. It never reads the index or a file itself, so
// the same sections and budget always give the same bytes.

// Pack parts, in the order they are paid for. A part earlier in the list is
// never starved by a later one.
const (
	PackPartCited        = "cited ranges"
	PackPartDeclarations = "declarations"
	PackPartRelations    = "callers and callees"
	PackPartTests        = "covering tests"
	PackPartBodies       = "condensed bodies"
	// PackPartNotes are agent notes about the symbols above, last: they come
	// after the code they describe and never displace it.
	PackPartNotes = "agent notes"
)

// PackParts lists the parts in priority order.
var PackParts = []string{PackPartCited, PackPartDeclarations, PackPartRelations, PackPartTests, PackPartBodies, PackPartNotes}

// Budget bounds of the pack action, in estimated tokens.
const (
	DefaultPackBudget = 4000
	MaxPackBudget     = 20000
	MinPackBudget     = 200
)

// PackSection is one candidate block of a pack.
type PackSection struct {
	// Part is one of PackParts.
	Part string
	// Label names the block ("internal/a.go:10-20", "callers of Run").
	Label string
	// Header is the failure-state line (UNKNOWN, INCOMPLETE, AMBIGUOUS ...)
	// of the answer the section came from, or "". It stays the first line of
	// the section whenever any of the section is kept.
	Header string
	// Body is the content.
	Body string
	// Rank orders sections of one part, higher first (the confidence rank of
	// a relationship). Ties keep the caller's order, which must be canonical.
	Rank int
}

// PackRow is one line of the parts table.
type PackRow struct {
	Part     string
	Included int
	Cut      int
}

// PackedSection is a section as kept: whole, or shortened with a marker.
type PackedSection struct {
	Part  string
	Label string
	Text  string
	// Shortened is true when the section was kept in part only.
	Shortened bool
}

// PackResult is the planned pack.
type PackResult struct {
	Sections []PackedSection
	Rows     []PackRow
	// Cut counts sections left out or shortened.
	Cut    int
	Budget int
}

// PackTokens is the token estimate of text: bytes/4, rounded up.
func PackTokens(text string) int { return (len(text) + bytesPerToken - 1) / bytesPerToken }

// PlanPack fits sections into budget tokens, counting the parts table and the
// INCOMPLETE line that Render adds.
func PlanPack(sections []PackSection, budget int) PackResult {
	order := make(map[string]int, len(PackParts))
	for i, p := range PackParts {
		order[p] = i
	}
	sorted := append([]PackSection(nil), sections...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if oi, oj := order[sorted[i].Part], order[sorted[j].Part]; oi != oj {
			return oi < oj
		}
		return sorted[i].Rank > sorted[j].Rank
	})

	res := PackResult{Budget: budget}
	rows := make(map[string]*PackRow, len(PackParts))
	for _, p := range PackParts {
		rows[p] = &PackRow{Part: p}
	}
	// The table and the footer are paid for first, at their widest.
	worst := make([]PackRow, len(PackParts))
	for i, p := range PackParts {
		worst[i] = PackRow{Part: p, Included: 9999, Cut: 9999}
	}
	remaining := budget - PackTokens(renderPackTail(worst, true, budget))

	for _, sec := range sorted {
		text := packSectionText(sec)
		cost := PackTokens(text) + 1 // the blank line between sections
		row := rows[sec.Part]
		if row == nil {
			row = &PackRow{Part: sec.Part}
			rows[sec.Part] = row
		}
		if cost <= remaining {
			remaining -= cost
			row.Included++
			res.Sections = append(res.Sections, PackedSection{Part: sec.Part, Label: sec.Label, Text: text})
			continue
		}
		res.Cut++
		row.Cut++
		short, ok := shortenSection(sec, remaining-1)
		if !ok {
			continue
		}
		remaining -= PackTokens(short) + 1
		res.Sections = append(res.Sections, PackedSection{Part: sec.Part, Label: sec.Label, Text: short, Shortened: true})
	}
	for _, p := range PackParts {
		res.Rows = append(res.Rows, *rows[p])
	}
	return res
}

func packSectionText(sec PackSection) string {
	var b strings.Builder
	b.WriteString(sec.Label)
	if sec.Header != "" {
		b.WriteString("\n")
		b.WriteString(sec.Header)
	}
	if sec.Body != "" {
		b.WriteString("\n")
		b.WriteString(sec.Body)
	}
	return b.String()
}

// shortenSection keeps the label, the header and as many whole leading body
// lines as fit in tokens, then a marker naming how many lines were cut. It
// reports false when not even the label, header and marker fit.
func shortenSection(sec PackSection, tokens int) (string, bool) {
	head := sec.Label
	if sec.Header != "" {
		head += "\n" + sec.Header
	}
	lines := []string{}
	if sec.Body != "" {
		lines = strings.Split(sec.Body, "\n")
	}
	marker := func(n int) string { return fmt.Sprintf("... %d line(s) cut", n) }
	best, found := "", false
	text := head
	for kept := 0; kept <= len(lines); kept++ {
		if kept > 0 {
			text += "\n" + lines[kept-1]
		}
		cand := text
		if kept < len(lines) {
			cand += "\n" + marker(len(lines)-kept)
		}
		if PackTokens(cand) > tokens {
			break
		}
		best, found = cand, true
	}
	return best, found
}

// Render is the pack text: the sections, the parts table and, when anything
// was cut, the INCOMPLETE line last.
func (r PackResult) Render() string {
	var b strings.Builder
	for _, s := range r.Sections {
		b.WriteString(s.Text)
		b.WriteString("\n\n")
	}
	b.WriteString(renderPackTail(r.Rows, r.Cut > 0, r.Budget))
	return b.String()
}

func renderPackTail(rows []PackRow, incomplete bool, budget int) string {
	var b strings.Builder
	b.WriteString("PARTS (included / cut)\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "%-20s %d / %d\n", row.Part, row.Included, row.Cut)
	}
	if incomplete {
		fmt.Fprintf(&b, "INCOMPLETE: sections were cut to fit %d estimated tokens; ask with a larger budget or for the part itself.", budget)
	}
	return b.String()
}

// Tokens is the estimate of the rendered pack.
func (r PackResult) Tokens() int { return PackTokens(r.Render()) }
