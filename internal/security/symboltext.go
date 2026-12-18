package security

import (
	"strings"
	"unicode/utf8"
)

// RedactSymbolText is what every write path applies to a symbol's signature
// and doc comment before the row is stored.
//
// A signature keeps default values (`def connect(key="AKIA...")`) and a doc
// comment can quote a configuration line, so both carry credentials as
// readily as file text does. files_fts is redacted on write (RedactFile in the
// sink); without this the same credential sat beside it in symbols.signature
// and was served by every tool that prints a signature. The placeholder is
// Redact's own, so a redaction is visible, never a silent drop.
func RedactSymbolText(s string) string {
	if s == "" {
		return s
	}
	out, _ := Redact(s)
	return out
}

// RedactCut returns the first n bytes of text, cut on a rune boundary, with
// the credentials in them redacted as Redact would redact them in the whole
// of text. A credential that starts before the cut and ends after it is
// replaced by its placeholder whole, so the result can be up to one
// placeholder longer than n; cutting it again to a hard limit removes only
// placeholder or already redacted text.
//
// It is for every place that keeps a bounded piece of longer text. Cutting
// first and redacting the piece does not work: a credential cut part-way no
// longer looks like one, and its first bytes are kept as plain text.
func RedactCut(text string, n int) string {
	if n >= len(text) {
		out, _ := Redact(text)
		return out
	}
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	var b strings.Builder
	prev := 0
	for _, s := range candidates(text) {
		if s.start >= n {
			break
		}
		b.WriteString(text[prev:s.start])
		b.WriteString(redactPrefix)
		b.WriteString(string(s.cat))
		b.WriteByte(']')
		prev = s.end
	}
	if prev < n {
		b.WriteString(text[prev:n])
	}
	return b.String()
}

// RedactCutRunes is RedactCut for a limit counted in characters: the first n
// characters of text, redacted as part of the whole.
func RedactCutRunes(text string, n int) string {
	if n <= 0 {
		return ""
	}
	off, seen := len(text), 0
	for i := range text {
		if seen == n {
			off = i
			break
		}
		seen++
	}
	return RedactCut(text, off)
}
