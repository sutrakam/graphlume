// Package csvcell neutralises CSV cells against spreadsheet formula
// injection.
//
// A spreadsheet that opens a CSV file evaluates a cell starting with =, +, -
// or @ as a formula, and some also do so after a leading tab or carriage
// return, or for the full-width forms of the four signs. encoding/csv's
// quoting guards the file's own delimiters, not how the application reads a
// quoted cell. GraphLume writes symbol names, repository paths and client
// tool names into CSV files, all chosen by someone else, so every cell goes
// through Safe (an archtest enforces it).
//
// The remedy prefixes a single quote, which a spreadsheet shows as text. It
// changes the bytes: a program reading the file back strips one leading quote
// from a cell that starts with one of the trigger characters after it.
package csvcell

import "unicode/utf8"

// Safe returns s with a single quote prefixed when its first character would
// make a spreadsheet read the cell as a formula; any other s is returned
// unchanged.
func Safe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch r {
	case '＝', '＋', '－', '＠': // full-width = + - @
		return "'" + s
	}
	return s
}

// Row returns the cells, each passed through Safe, as one CSV record.
func Row(cells ...string) []string {
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = Safe(c)
	}
	return out
}
