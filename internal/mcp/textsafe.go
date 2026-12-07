package mcp

import "strings"

// Repository text cannot forge GraphLume's own lines.
//
// An answer's text is a sequence of lines, and a line's place decides who
// wrote it: a line under SYSTEM METADATA is GraphLume's own. A name, a path or
// a reason can come from the repository, and git allows a newline in a file
// name, so a field written raw could end the line it sits on and start one
// GraphLume never wrote ("=== SYSTEM METADATA ===", "note: ..."). Every field
// written into a line therefore goes through singleLine, and every excerpt under
// SOURCE EVIDENCE through evidenceText. Both keep the byte length of the text
// they are given or grow it by a bounded amount; the length mirrors in
// framing.go measure the cleaned text, not the raw field.

// controlReplacement stands where a control character was.
const controlReplacement = "�"

// isControl reports whether r would let text break a line or drive a
// terminal: a C0 control, DEL, a C1 control, or a Unicode line or paragraph
// separator.
func isControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == ' ' || r == ' '
}

// hasControl reports whether s holds a control character.
func hasControl(s string) bool { return strings.IndexFunc(s, isControl) >= 0 }

// singleLine is s with every control character, tab and newline included,
// replaced by U+FFFD, so it can never end the line it is written into.
func singleLine(s string) string {
	if !hasControl(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		if isControl(r) {
			b.WriteString(controlReplacement)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// singleLineAll is singleLine of each element, as a new slice when any changes.
func singleLineAll(ss []string) []string {
	for i, s := range ss {
		if hasControl(s) {
			out := append([]string(nil), ss...)
			for j := i; j < len(out); j++ {
				out[j] = singleLine(out[j])
			}
			return out
		}
	}
	return ss
}

// bannerQuote is put in front of an excerpt line that would otherwise read as
// a section banner.
const bannerQuote = "| "

// evidenceText is an excerpt as it may appear under SOURCE EVIDENCE: its lines
// as the file has them, except that a CRLF ending is a newline, any other
// control character but a tab is U+FFFD, and a line that would read as a
// section banner ("=== ... ") is quoted with bannerQuote. The evidence block
// is the last section of an answer, so a file line shaped like a banner is the
// one way its text could claim to have ended it.
func evidenceText(s string) string {
	if !needsEvidenceScrub(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for len(s) > 0 {
		line := s
		rest := ""
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line, rest = s[:i], s[i:]
		}
		line = strings.TrimSuffix(line, "\r")
		if looksLikeBanner(line) {
			b.WriteString(bannerQuote)
		}
		for _, r := range line {
			if r != '\t' && isControl(r) {
				b.WriteString(controlReplacement)
				continue
			}
			b.WriteRune(r)
		}
		if rest != "" {
			b.WriteByte('\n')
			rest = rest[1:]
		}
		s = rest
	}
	return b.String()
}

// needsEvidenceScrub reports whether evidenceText would change s.
func needsEvidenceScrub(s string) bool {
	for len(s) > 0 {
		line := s
		rest := ""
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			line, rest = s[:i], s[i+1:]
		}
		if looksLikeBanner(line) || strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && isControl(r) }) {
			return true
		}
		s = rest
	}
	return false
}

// looksLikeBanner reports whether a line, once leading blanks are dropped,
// starts the way a section banner does.
func looksLikeBanner(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " \t\r\v\f"), "===")
}
