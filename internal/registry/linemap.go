package registry

import "strings"

// LineMap maps a line of a file's old text to the same line in its new text,
// for lines in the common prefix or the common suffix of the two; any other
// line is changed and maps to -1. Lines are 1-based, as symbols and edges
// store them. Deliberately not a diff: a line between two edits is reported
// changed, which only costs a re-derivation, never a wrong row.
type LineMap struct {
	prefix, oldLen, newLen, suffix int
}

// NewLineMap compares the two texts line by line.
func NewLineMap(old, cur string) LineMap {
	o, n := splitLines(old), splitLines(cur)
	p := 0
	for p < len(o) && p < len(n) && o[p] == n[p] {
		p++
	}
	s := 0
	for s < len(o)-p && s < len(n)-p && o[len(o)-1-s] == n[len(n)-1-s] {
		s++
	}
	return LineMap{prefix: p, oldLen: len(o), newLen: len(n), suffix: s}
}

// Map returns line's number in the new text, or -1.
func (m LineMap) Map(line int) int {
	switch {
	case line < 1 || line > m.oldLen:
		return -1
	case line <= m.prefix:
		return line
	case line > m.oldLen-m.suffix:
		return line + m.newLen - m.oldLen
	}
	return -1
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
