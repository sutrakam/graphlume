// Package search provides retrieval over the registry.
package search

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SplitIdentifier expands a code identifier into its constituent words.
//
// Why this exists: SQLite FTS5's unicode61 tokenizer treats an identifier as
// one opaque token, so "handleCallback" indexes as a single term and a search
// for "callback" finds nothing. For a code search engine that is a correctness
// problem, not a nicety — a bare word that appears only as a fragment of a
// camelCase or snake_case identifier is the single most common query shape.
//
// Verified empirically against modernc.org/sqlite; see
// tests/integration/fts5_guarantee_test.go.
//
//	handleCallback  -> [handle callback]
//	HTTPServer      -> [http server]
//	handle_callback -> [handle callback]
//
// Single-character fragments are dropped: they add index weight and match
// almost everything.
func SplitIdentifier(s string) []string {
	var out []string
	var cur strings.Builder

	flush := func() {
		// Lowercase FIRST, then measure in runes. Two traps here, both found
		// by FuzzSplitIdentifier: byte length overstates short non-ASCII
		// fragments, and case folding can shorten a string (U+0130 'İ' is two
		// bytes but folds to the single character "i").
		lower := strings.ToLower(cur.String())
		cur.Reset()
		if utf8.RuneCountInString(lower) > 1 {
			out = append(out, lower)
		}
	}

	runes := []rune(s)
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.' || r == '/' || r == '\\' || unicode.IsSpace(r):
			flush()
		case unicode.IsUpper(r):
			// Break on lower->Upper (handleCallback), and on the final capital
			// of an acronym run (HTTPServer -> HTTP, Server).
			prevLower := i > 0 && unicode.IsLower(runes[i-1])
			acronymEnd := i > 0 && unicode.IsUpper(runes[i-1]) &&
				i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if prevLower || acronymEnd {
				flush()
			}
			cur.WriteRune(r)
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// CodeTokens is the words an identifier is indexed under, in order and
// without repeats:
//
//   - its parts, split on camelCase, snake_case and kebab-case boundaries
//     (SplitIdentifier);
//
//   - for a part that mixes letters and digits, its letter and digit runs
//     before the part itself (sha256 -> sha 256 sha256);
//
//   - the whole identifier, lowercased, with its separators removed.
//
//     getUserID   -> [get user id getuserid]
//     get_user_id -> [get user id getuserid]
//     utf8Decode  -> [utf decode utf8decode]
//
// The whole identifier is kept because a search for the exact name should
// match it as one word, while the parts let a search for one word of the name
// find it. Words of one character are dropped, as SplitIdentifier drops them.
//
// No stemming happens here or in the index: in code, parser and parsing name
// different things, and folding them together costs exact-name matches.
func CodeTokens(ident string) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(w string) {
		if utf8.RuneCountInString(w) < 2 {
			return
		}
		if _, dup := seen[w]; dup {
			return
		}
		seen[w] = struct{}{}
		out = append(out, w)
	}
	for _, part := range SplitIdentifier(ident) {
		for _, run := range letterDigitRuns(part) {
			add(run)
		}
		add(part)
	}
	var whole strings.Builder
	for _, r := range ident {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			whole.WriteRune(r)
		}
	}
	add(strings.ToLower(whole.String()))
	return out
}

// letterDigitRuns splits s where it changes between digits and anything else,
// returning nil when s has no such change.
func letterDigitRuns(s string) []string {
	var runs []string
	start := 0
	prevDigit := false
	for i, r := range s {
		d := unicode.IsDigit(r)
		if i > 0 && d != prevDigit {
			runs = append(runs, s[start:i])
			start = i
		}
		prevDigit = d
	}
	if len(runs) == 0 {
		return nil
	}
	return append(runs, s[start:])
}

// ExpandIdentifiers builds the text stored in the FTS `expanded` column: every
// identifier in src as its CodeTokens, de-duplicated across src.
//
// The original text is indexed separately (its own column), so phrases match
// where words are adjacent in the source; the text itself is kept in
// file_blobs.
func ExpandIdentifiers(src string) string {
	seen := make(map[string]struct{})
	var parts []string

	fields := strings.FieldsFunc(src, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
	for _, f := range fields {
		for _, w := range CodeTokens(f) {
			if _, dup := seen[w]; dup {
				continue
			}
			seen[w] = struct{}{}
			parts = append(parts, w)
		}
	}
	return strings.Join(parts, " ")
}
