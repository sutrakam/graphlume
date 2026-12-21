package parse

import (
	"bytes"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// maxDocChars bounds the documentation kept per symbol: the first paragraph of
// the leading doc comment or docstring, cut at this many characters.
const maxDocChars = 300

// maxDocScanLines bounds how far above or below a declaration the capture looks.
const maxDocScanLines = 200

// leadingDoc returns the first paragraph of the doc comment or docstring that
// documents the declaration whose range starts on startLine (1-based) and whose
// name sits on nameLine, collapsed to one line and cut to maxDocChars. It
// returns "" when the declaration has none. Redaction happens where the symbol
// is written, not here, except for a paragraph that is cut: that is redacted
// before the cut (redactcut.go).
func leadingDoc(lang string, lines [][]byte, startLine, nameLine int) string {
	if startLine < 1 || startLine > len(lines) {
		return ""
	}
	var raw []string
	if lang == "python" {
		raw = pythonDocstring(lines, nameLine)
	} else {
		raw = commentAbove(lang, lines, startLine)
	}
	return firstParagraph(raw)
}

// commentAbove collects the comment block that ends on the line above
// startLine, skipping annotation and decorator lines in between. Lines come
// back in source order with their comment markers removed.
func commentAbove(lang string, lines [][]byte, startLine int) []string {
	i := startLine - 2 // index of the line above
	for ; i >= 0 && startLine-2-i < maxDocScanLines; i-- {
		t := strings.TrimSpace(string(lines[i]))
		if strings.HasPrefix(t, "@") || strings.HasPrefix(t, "#[") {
			continue
		}
		break
	}
	if i < 0 {
		return nil
	}
	t := strings.TrimSpace(string(lines[i]))
	switch {
	case strings.HasSuffix(t, "*/"):
		var out []string
		for j := i; j >= 0 && i-j < maxDocScanLines; j-- {
			l := strings.TrimSpace(string(lines[j]))
			open := strings.HasPrefix(l, "/*")
			out = append(out, stripBlockLine(l))
			if open {
				reverse(out)
				return out
			}
		}
		return nil
	case isLineComment(lang, t):
		var out []string
		for j := i; j >= 0 && i-j < maxDocScanLines; j-- {
			l := strings.TrimSpace(string(lines[j]))
			if !isLineComment(lang, l) {
				break
			}
			out = append(out, stripLineMarker(l))
		}
		reverse(out)
		return out
	}
	return nil
}

func isLineComment(lang, t string) bool {
	if strings.HasPrefix(t, "//go:") || strings.HasPrefix(t, "// +build") || strings.HasPrefix(t, "//nolint") {
		return false
	}
	if strings.HasPrefix(t, "//") {
		return true
	}
	switch lang {
	case "ruby", "bash", "shell", "elixir", "perl", "r", "powershell":
		return strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#!")
	}
	return false
}

func stripLineMarker(l string) string {
	l = strings.TrimLeft(l, "/#!")
	return strings.TrimSpace(l)
}

func stripBlockLine(l string) string {
	l = strings.TrimPrefix(l, "/**")
	l = strings.TrimPrefix(l, "/*")
	l = strings.TrimSuffix(l, "*/")
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "*")
	return strings.TrimSpace(l)
}

func reverse(s []string) {
	for a, b := 0, len(s)-1; a < b; a, b = a+1, b-1 {
		s[a], s[b] = s[b], s[a]
	}
}

// pythonDocstring reads the string literal that opens the body of the
// definition whose name is on nameLine: the first statement after the
// signature, when it is a triple-quoted string.
func pythonDocstring(lines [][]byte, nameLine int) []string {
	depth := 0
	i := nameLine - 1
	end := -1
	for ; i >= 0 && i < len(lines) && i < nameLine-1+20; i++ {
		l := string(lines[i])
		if k := strings.Index(l, "#"); k >= 0 {
			l = l[:k]
		}
		for _, c := range l {
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			}
		}
		if depth <= 0 && strings.HasSuffix(strings.TrimSpace(l), ":") {
			end = i
			break
		}
	}
	if end < 0 {
		return nil
	}
	j := end + 1
	for j < len(lines) && len(bytes.TrimSpace(lines[j])) == 0 {
		j++
	}
	if j >= len(lines) {
		return nil
	}
	t := strings.TrimSpace(string(lines[j]))
	t = strings.TrimLeft(t, "rRuUbBfF")
	var q string
	switch {
	case strings.HasPrefix(t, `"""`):
		q = `"""`
	case strings.HasPrefix(t, `'''`):
		q = `'''`
	default:
		return nil
	}
	t = t[3:]
	var out []string
	for k := j; k < len(lines) && k-j < maxDocScanLines; k++ {
		if k > j {
			t = strings.TrimSpace(string(lines[k]))
		}
		if c := strings.Index(t, q); c >= 0 {
			out = append(out, strings.TrimSpace(t[:c]))
			return out
		}
		out = append(out, t)
	}
	return out
}

// firstParagraph joins the lines up to the first blank one, collapses
// whitespace and cuts the result to maxDocChars characters.
func firstParagraph(raw []string) string {
	var parts []string
	for _, l := range raw {
		if l == "" {
			if len(parts) == 0 {
				continue
			}
			break
		}
		if strings.HasPrefix(l, "@") && len(parts) > 0 {
			break // a Javadoc tag ends the description
		}
		parts = append(parts, l)
	}
	s := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	s = strings.ToValidUTF8(s, "")
	return cutRunesRedacted(s, maxDocChars)
}

// rationaleMarkers open a comment that records why code is the way it is.
var rationaleMarkers = []string{"WHY:", "NOTE:", "HACK:", "IMPORTANT:", "RATIONALE:", "TODO:", "FIXME:"}

// maxRationaleChars bounds the rationale kept per symbol, apart from its doc.
const maxRationaleChars = 300

// rationaleOf returns the comment text on one source line when it is a whole-line
// comment that opens with a rationale marker, else "".
func rationaleOf(lang, line string) string {
	t := strings.TrimSpace(line)
	switch {
	case isLineComment(lang, t):
	case lang == "python" && strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#!"):
	default:
		return ""
	}
	t = stripLineMarker(t)
	for _, m := range rationaleMarkers {
		if strings.HasPrefix(t, m) {
			return t
		}
	}
	return ""
}

// attachRationale appends the marked comments inside each function, method or
// type body to that symbol's Doc, under the innermost symbol that encloses the
// comment, so context shows why the code is the way it is next to what it is.
func attachRationale(lang string, lines [][]byte, syms []model.Symbol) {
	var owners []int
	for i := range syms {
		if hasSignature(syms[i].Kind) && syms[i].Range.End.Line > syms[i].Range.Start.Line {
			owners = append(owners, i)
		}
	}
	if len(owners) == 0 {
		return
	}
	found := map[int][]string{}
	for ln := 1; ln <= len(lines); ln++ {
		note := rationaleOf(lang, string(lines[ln-1]))
		if note == "" {
			continue
		}
		best := -1
		for _, i := range owners {
			r := syms[i].Range
			if ln <= r.Start.Line || ln > r.End.Line {
				continue
			}
			if best < 0 || r.End.Line-r.Start.Line < syms[best].Range.End.Line-syms[best].Range.Start.Line { //nolint:gosec // G602: best is an index into syms once it is not negative
				best = i
			}
		}
		if best >= 0 {
			found[best] = append(found[best], note)
		}
	}
	for i, notes := range found {
		s := strings.ToValidUTF8(strings.Join(notes, " "), "")
		s = cutRunesRedacted(s, maxRationaleChars)
		if syms[i].Doc != "" {
			s = syms[i].Doc + " " + s
		}
		syms[i].Doc = s
	}
}

// deprecationPrefixes open an annotation, attribute or decorator line that marks
// the declaration below it deprecated.
var deprecationPrefixes = []string{"@Deprecated", "@deprecated", "@warnings.deprecated", "@typing_extensions.deprecated", "@typing.deprecated", "#[deprecated"}

// isDeprecated reports whether the declaration whose range starts on startLine
// (1-based) and whose name sits on nameLine carries a deprecation marker: on
// its own header lines, on the annotation lines above it, or in the doc
// comment above those (Go `Deprecated:` paragraph, JSDoc/Javadoc `@deprecated`).
func isDeprecated(lang string, lines [][]byte, startLine, nameLine int) bool {
	if startLine < 1 || startLine > len(lines) {
		return false
	}
	if nameLine < startLine {
		nameLine = startLine
	}
	for ln := startLine; ln <= nameLine && ln <= len(lines) && ln-startLine < 20; ln++ {
		if deprecationLine(strings.TrimSpace(string(lines[ln-1]))) {
			return true
		}
	}
	for i := startLine - 2; i >= 0 && startLine-2-i < maxDocScanLines; i-- {
		t := strings.TrimSpace(string(lines[i]))
		if !strings.HasPrefix(t, "@") && !strings.HasPrefix(t, "#[") && !strings.HasPrefix(t, "[") {
			break
		}
		if deprecationLine(t) {
			return true
		}
	}
	for _, l := range commentAbove(lang, lines, startLine) {
		if strings.HasPrefix(l, "Deprecated:") || strings.HasPrefix(l, "@deprecated") {
			return true
		}
	}
	return false
}

func deprecationLine(t string) bool {
	for _, p := range deprecationPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return strings.HasPrefix(t, "[") && strings.Contains(t, "Obsolete")
}
