package prune

import (
	"bytes"
	"path/filepath"
	"strings"
)

// commentMark ends a comment that ShortenComments shortened.
const commentMark = " …"

// notCode are text and data, where a line that opens like a comment is content.
var notCode = map[string]bool{
	".md": true, ".mdx": true, ".markdown": true, ".rst": true, ".txt": true, ".adoc": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".csv": true, ".html": true, ".xml": true,
}

// ShortenComments cuts each comment of a pruned file to its first line of
// text and says how many it cut. An outline is read to find a definition; the
// rest of a long comment is read with the definition. Lines a tool acts on
// (//go:, #:, @deprecated and the like) are kept whole.
func ShortenComments(path string, src []byte) ([]byte, int) {
	ext := strings.ToLower(filepath.Ext(path))
	if notCode[ext] {
		return src, 0
	}
	python := ext == ".py"
	lines := strings.Split(string(src), "\n")
	var out bytes.Buffer
	out.Grow(len(src))
	cut := 0
	emit := func(i int) {
		out.WriteString(lines[i])
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	// open is the quote of a string that began on an earlier line: what looks
	// like a comment inside it is text.
	open := ""
	for i := 0; i < len(lines); i++ {
		if open == "" {
			if end := commentEnd(lines, i, python); end > i {
				if text, ok := shortened(lines[i:end+1], python); ok {
					cut++
					out.WriteString(text)
					if end < len(lines)-1 {
						out.WriteByte('\n')
					}
				} else {
					for j := i; j <= end; j++ {
						emit(j)
					}
				}
				i = end
				continue
			}
		}
		open = stringState(lines[i], open, python)
		emit(i)
	}
	return out.Bytes(), cut
}

// commentEnd is the last line of the comment that begins line i and runs over
// more than one line, or i.
func commentEnd(lines []string, i int, python bool) int {
	t := strings.TrimSpace(lines[i])
	run := func(prefix string) int {
		end := i
		for end+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[end+1]), prefix) {
			end++
		}
		return end
	}
	closing := ""
	switch {
	case python && strings.HasPrefix(t, "#"):
		return run("#")
	case python && (strings.HasPrefix(t, `"""`) || strings.HasPrefix(t, `'''`)):
		closing = t[:3]
	case !python && strings.HasPrefix(t, "//"):
		return run("//")
	case !python && strings.HasPrefix(t, "/*"):
		closing = "*/"
	default:
		return i
	}
	if strings.Contains(t[len(closing):], closing) {
		return i
	}
	for end := i + 1; end < len(lines); end++ {
		if at := strings.Index(lines[end], closing); at >= 0 {
			// Code after the end of the comment would be lost with it.
			if strings.TrimSpace(lines[end][at+len(closing):]) != "" {
				return i
			}
			return end
		}
	}
	return i
}

// shortened is a comment of several lines as its first line of text and the
// lines a tool acts on. It is not ok when nothing would be left out.
func shortened(lines []string, python bool) (string, bool) {
	first := strings.TrimSpace(lines[0])
	indent := lines[0][:len(lines[0])-len(strings.TrimLeft(lines[0], " \t"))]
	open, closing := "", ""
	switch {
	case python && !strings.HasPrefix(first, "#"):
		open, closing = first[:3], first[:3]
	case strings.HasPrefix(first, "/**"):
		open, closing = "/**", "*/"
	case strings.HasPrefix(first, "/*"):
		open, closing = "/*", "*/"
	}
	text := func(l string) string {
		l = strings.TrimSpace(l)
		if closing == "" {
			return l
		}
		l = strings.TrimSuffix(strings.TrimPrefix(l, open), closing)
		if !python {
			l = strings.TrimPrefix(strings.TrimSpace(l), "*")
		}
		return strings.TrimSpace(l)
	}
	// blank is a line of a comment with no words: "//", " *", a rule of dashes.
	blank := func(l string) bool { return strings.Trim(text(l), "/#*-=~_ \t") == "" }
	var kept []string
	dropped, said := false, false
	for _, l := range lines {
		switch {
		case blank(l):
		case directive(text(l)):
			kept = append(kept, text(l))
		case !said:
			said = true
			kept = append(kept, text(l)+commentMark)
		default:
			dropped = true
		}
	}
	if !dropped {
		return "", false
	}
	if closing == "" {
		return indent + strings.Join(kept, "\n"+indent), true
	}
	sep := " "
	if python {
		sep = ""
	}
	return indent + open + sep + strings.Join(kept, "\n"+indent) + sep + closing, true
}

// directive reports a line of a comment that a compiler, a linter or a reader
// deciding whether to call the thing acts on.
func directive(s string) bool {
	for _, p := range []string{"//go:", "//export ", "//nolint", "// +build", "#!", "# type:", "#:", "# noqa", "/// <reference"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	l := strings.ToLower(s)
	return strings.Contains(l, "@deprecated") || strings.HasPrefix(strings.TrimLeft(l, "/# "), "deprecated:")
}

// stringState is the quote of a multi-line string still open at the end of
// line, given the one open at its start.
func stringState(line, open string, python bool) string {
	quotes := []string{"`"}
	if python {
		quotes = []string{`"""`, `'''`}
	}
	for i := 0; i < len(line); {
		if open != "" {
			at := strings.Index(line[i:], open)
			if at < 0 {
				return open
			}
			i, open = i+at+len(open), ""
			continue
		}
		rest := line[i:]
		found := false
		for _, q := range quotes {
			if strings.HasPrefix(rest, q) {
				open, i, found = q, i+len(q), true
				break
			}
		}
		if found {
			continue
		}
		switch c := line[i]; {
		case c == '"' || c == '\'':
			// A string within the line; an apostrophe that opens none (a Rust
			// lifetime) is passed over.
			i++
			for j := i; j < len(line); j++ {
				if line[j] == '\\' {
					j++
				} else if line[j] == c {
					i = j + 1
					break
				}
			}
		case !python && strings.HasPrefix(rest, "//"), python && c == '#':
			return ""
		default:
			i++
		}
	}
	return open
}
