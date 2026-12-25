package parse

import (
	"bytes"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Fixed-form Fortran. A `C`, `c`, `*` or `!` in column 1 makes a comment of
// the line, any character but a blank or a zero in column 6 continues the
// line before, and columns 73 to 80 hold a sequence number. The grammar reads
// free form only: it takes a comment for code (`C CALL SUB(X)` was a call) and a
// continuation for a statement of its own, and loses the routines around them.
//
// fortranFreeForm writes the same lines in free form: the comment marks become
// `!`, a continued line ends in `&` and the mark in column 6 goes. Every
// character of code stays in its line and column.
func init() {
	lineRewriters["fortran"] = fortranFreeForm
}

// fortranFixedExtensions are the extensions compilers read as fixed form.
var fortranFixedExtensions = map[string]bool{".f": true, ".for": true, ".f77": true, ".fpp": true}

var fortranSequence = relazy.New(`^ [A-Za-z]{0,4}[0-9]{2,8}\s*$`)

// fortranFixedForm reports whether a file is fixed form: by its extension,
// unless a line of it can only be free form (a statement that starts before
// column 7, or a `&` at the end of a line within the code columns).
func fortranFixedForm(filePath string, lines [][]byte) bool {
	if !fortranFixedExtensions[strings.ToLower(path.Ext(filePath))] {
		return false
	}
	for _, line := range lines {
		if fortranFixedComment(line) || line[0] == '#' {
			continue
		}
		for i := 0; i < len(line) && i < 5; i++ {
			if line[i] == '\t' {
				break
			}
			if isIdentStart(line[i]) {
				return false
			}
		}
		if code := bytes.TrimRight(line[:fortranCodeEnd(line)], " \t\r"); len(code) > 0 && len(code) <= 72 && code[len(code)-1] == '&' {
			return false
		}
	}
	return true
}

// fortranFixedComment reports whether a line of fixed form is a comment or
// blank. A `D` in column 1 is a line compiled for debugging only.
func fortranFixedComment(line []byte) bool {
	if len(bytes.TrimSpace(line)) == 0 {
		return true
	}
	switch line[0] {
	case 'C', 'c', '*', '!', 'D', 'd':
		return true
	}
	t := bytes.TrimLeft(line, " \t")
	return t[0] == '!' && len(line)-len(t) != 5
}

// fortranMark is the offset of a line's continuation mark, or -1: column 6, or a
// digit after a tab in the first columns.
func fortranMark(line []byte) int {
	if tab := bytes.IndexByte(line[:min(6, len(line))], '\t'); tab >= 0 {
		if len(bytes.TrimSpace(line[:tab])) == 0 && tab+1 < len(line) && line[tab+1] >= '1' && line[tab+1] <= '9' {
			return tab + 1
		}
		return -1
	}
	if len(line) > 5 && line[5] != ' ' && line[5] != '0' && line[5] != '\r' && len(bytes.TrimSpace(line[:5])) == 0 {
		return 5
	}
	return -1
}

// fortranCodeEnd is where a line's trailing `!` comment starts, or its length.
// Column 6 is no comment.
func fortranCodeEnd(line []byte) int {
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\'' || c == '"':
			end := bytes.IndexByte(line[i+1:], c)
			if end < 0 {
				return len(line)
			}
			i += end + 1
		case c == '!' && i != 5:
			return i
		}
	}
	return len(line)
}

func fortranFreeForm(filePath string, src []byte) ([]byte, columnMap, bool) {
	lines := bytes.Split(src, []byte("\n"))
	if !fortranFixedForm(filePath, lines) {
		return nil, nil, false
	}
	code := -1 // the last line of code
	changed := false
	for i, line := range lines {
		if len(bytes.TrimSpace(line)) == 0 || line[0] == '#' {
			continue
		}
		if fortranFixedComment(line) {
			if !bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte("!")) {
				lines[i] = append([]byte("!"), line[1:]...)
				changed = true
			}
			continue
		}
		if len(line) >= 73 && fortranSequence.Match(line[71:]) {
			line = line[:72]
			lines[i], changed = line, true
		}
		if mark := fortranMark(line); mark >= 0 && code >= 0 {
			line = bytes.Clone(line)
			line[mark] = ' '
			lines[i], changed = line, true
			before := lines[code]
			end := fortranCodeEnd(before)
			joined := append(bytes.Clone(bytes.TrimRight(before[:end], " \t\r")), " &"...)
			lines[code] = append(joined, before[end:]...)
		}
		code = i
	}
	if !changed {
		return nil, nil, false
	}
	return bytes.Join(lines, []byte("\n")), nil, true
}
