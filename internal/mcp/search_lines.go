package mcp

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// searchLinesPerFile is how many matching lines search shows under each file,
// and searchLineBytes how much of a line it keeps. Together they bound what
// the lines add to a default answer: twenty files, three lines each, a short
// line each.
const (
	searchLinesPerFile = 3
	searchLineBytes    = 160
)

// searchPhrases are the phrases a query asks for, in the form a line is
// compared in: the lower-cased letter-and-digit runs of each term joined by a
// space, which is how the index sees `errors.New`. The engine's own operators
// and the words after NOT are not phrases to find.
func searchPhrases(query string) []string {
	var out []string
	seen := map[string]bool{}
	negated := false
	for _, f := range queryFields(query) {
		if !f.quoted {
			switch f.text {
			case "AND", "OR":
				continue
			case "NOT":
				negated = true
				continue
			}
		}
		if negated {
			negated = false
			continue
		}
		runs := wordRuns(f.text)
		if len(runs) == 0 {
			continue
		}
		p := strings.ToLower(strings.Join(runs, " "))
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// normalizeLine is a line as searchPhrases' phrases are compared against: its
// letter-and-digit runs, lower-cased, joined by a space.
func normalizeLine(line string) string {
	var b strings.Builder
	pending := false
	for _, r := range line {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pending && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pending = false
			b.WriteRune(unicode.ToLower(r))
		} else {
			pending = true
		}
	}
	return b.String()
}

type lineHit struct {
	line int
	text string
}

// matchingLines returns up to max lines of text that hold the query's phrases,
// in file order, as 1-based line numbers with the line clipped. The lines
// holding the most distinct phrases win, then the earliest.
func matchingLines(text string, phrases []string, max int) []lineHit {
	if len(phrases) == 0 || max <= 0 {
		return nil
	}
	type scored struct {
		lineHit
		score int
	}
	var all []scored
	for i, line := range strings.Split(text, "\n") {
		norm := normalizeLine(line)
		if norm == "" {
			continue
		}
		score := 0
		for _, p := range phrases {
			if strings.Contains(norm, p) {
				score++
			}
		}
		if score > 0 {
			all = append(all, scored{lineHit{line: i + 1, text: clipLine(line)}, score})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	if len(all) > max {
		all = all[:max]
	}
	hits := make([]lineHit, len(all))
	for i, s := range all {
		hits[i] = s.lineHit
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].line < hits[j].line })
	return hits
}

// clipLine trims a line and keeps its first searchLineBytes bytes, cut on a
// character boundary.
func clipLine(line string) string {
	line = strings.TrimSpace(line)
	if len(line) <= searchLineBytes {
		return line
	}
	cut := searchLineBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut] + "…"
}

// linesExcerpt renders hits as "N: text" rows.
func linesExcerpt(hits []lineHit) string {
	rows := make([]string, len(hits))
	for i, h := range hits {
		rows[i] = fmt.Sprintf("%d: %s", h.line, h.text)
	}
	return strings.Join(rows, "\n")
}
