package parse

import (
	"bytes"
	"strings"
	"unicode/utf8"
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
// is written, not here.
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
	if utf8.RuneCountInString(s) > maxDocChars {
		s = string([]rune(s)[:maxDocChars])
	}
	return s
}
