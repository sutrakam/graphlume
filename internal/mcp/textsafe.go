package mcp

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/untrusted"
)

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
const controlReplacement = untrusted.ControlReplacement

// isControl reports whether r would let text break a line or drive a
// terminal: a C0 control, DEL, a C1 control, or a Unicode line or paragraph
// separator.
func isControl(r rune) bool { return untrusted.IsControl(r) }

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

// splitSummaryLines keeps Summary to its first line and makes each further
// line a note, after the notes already there.
//
// A summary is one line. patch and preview_edit wrote a report of several
// lines into it, and singleLine then printed it as one line with U+FFFD where
// each break was, while structuredContent kept the breaks, so the text and
// the structure disagreed (E2E D19). A note line is still a field through
// singleLine, so a break inside a name cannot start a line.
func (r *Response) splitSummaryLines() {
	if !strings.ContainsAny(r.Summary, "\r\n") {
		return
	}
	lines := reportLines(r.Summary)
	if len(lines) == 0 {
		r.Summary = ""
		return
	}
	r.Summary = lines[0]
	r.Notes = append(r.Notes, lines[1:]...)
}

// textForm is the response as RenderText prints it: a document's first line
// is the summary and the rest are notes ahead of the others, so its line
// breaks do not print as U+FFFD (E2E D19). Any other response is itself.
func (r *Response) textForm() *Response {
	if r.terse {
		r = r.terseForm()
	}
	if !r.document {
		return r
	}
	lines := reportLines(r.Summary)
	if len(lines) < 2 {
		return r
	}
	t := *r
	t.document = false
	t.Summary = lines[0]
	t.Notes = append(lines[1:len(lines):len(lines)], r.Notes...)
	return &t
}

// reportLines is a report's non-blank lines, trailing space trimmed.
func reportLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l = strings.TrimRight(l, " \t\r"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// joinReportLines is a message of several lines as one: its non-blank
// lines, trimmed, joined by "; ". A type checker's error continues on
// indented lines (have/want), which singleLine printed as U+FFFD (E2E D19).
func joinReportLines(s string) string {
	lines := reportLines(s)
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.Join(lines, "; ")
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
// a section banner or a role heading.
const bannerQuote = untrusted.BannerQuote

// evidenceText is an excerpt as it may appear under SOURCE EVIDENCE: its lines
// as the file has them, except that a CRLF ending is a newline, any other
// control character but a tab is U+FFFD, a line that would read as a section
// banner ("=== ... ") or a role heading ("### system") is quoted with
// bannerQuote, and a chat-template or role token ("<|im_start|>", "<<SYS>>",
// "[INST]") loses its brackets. The evidence block is the last section of an
// answer, so a file line shaped like a banner is the one way its text could
// claim to have ended it; a chat token is the way it could claim a model's
// turn. The rules live in internal/untrusted, which the hook and tee answers
// share.
func evidenceText(s string) string { return untrusted.Text(s) }
