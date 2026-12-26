package parse

import (
	"bytes"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// The two COBOL texts the grammar cannot read: statements of another language
// between EXEC and END-EXEC, and a program in free format.

// cobolWithoutExec overwrites every `EXEC SQL ... END-EXEC` (and EXEC CICS, DLI
// or any other), over as many lines as it takes. In the PROCEDURE DIVISION
// CONTINUE, the statement that does nothing, stands in its place, so an IF
// around it keeps a statement and the full stop after it still ends the
// sentence. Elsewhere it is a declaration, and its full stop goes with it. An
// EXEC with no END-EXEC is left alone, and so is one in a literal or a comment.
func cobolWithoutExec(src []byte) []byte {
	if !cobolExec.Match(src) {
		return src
	}
	out := bytes.Clone(src)
	procedure := false
	for at := 0; at < len(src); {
		eol := len(src)
		if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
			eol = at + i
		}
		next := eol + 1
		line := src[at:eol]
		if len(line) > 6 && (line[6] == '*' || line[6] == '/') {
			at = next
			continue
		}
		if m := cobolDivision.FindSubmatch(line); m != nil {
			procedure = strings.EqualFold(string(m[1]), "procedure")
		}
		for i := min(6, len(line)); i < len(line); {
			c := line[i]
			if c == '"' || c == '\'' {
				end := bytes.IndexByte(line[i+1:], c)
				if end < 0 {
					break
				}
				i += end + 2
				continue
			}
			if !cobolWordByte(c) {
				i++
				continue
			}
			start := i
			for i < len(line) && cobolWordByte(line[i]) {
				i++
			}
			if !strings.EqualFold(string(line[start:i]), "exec") {
				continue
			}
			end := cobolEndExec.FindIndex(src[at+i:])
			if end == nil {
				return out
			}
			from, to := at+start, at+i+end[1]
			if !procedure {
				for to < len(src) && src[to] == ' ' {
					to++
				}
				if to < len(src) && src[to] == '.' {
					to++
				}
			}
			blankKeepingLines(out[from:to])
			if procedure && eol-from >= len("CONTINUE") {
				copy(out[from:], "CONTINUE")
			}
			// Go on after the block, on the line it ends on.
			if last := bytes.LastIndexByte(src[from:to], '\n'); last >= 0 {
				at, eol = from+last+1, len(src)
				if j := bytes.IndexByte(src[to:], '\n'); j >= 0 {
					eol = to + j
				}
				next, line = eol+1, src[at:eol]
			}
			i = to - at
		}
		at = next
	}
	return out
}

var (
	cobolExec     = relazy.New(`(?i)\bexec\s`)
	cobolEndExec  = relazy.New(`(?i)\bend-exec\b`)
	cobolDivision = relazy.New(`(?i)^.{0,11}\b(identification|id|environment|data|procedure)\s+division\b`)

	cobolFreeDirective = relazy.New(`(?im)^\s*(?:>>\s*source\s+(?:format\s+)?(?:is\s+)?free|\$set\s+sourceformat\s*\(?\s*["']?free)`)
	cobolHeading       = relazy.New(`(?im)^([^\t\n]*?)\b(?:identification\s+division|id\s+division|program-id)\b`)
)

func cobolWordByte(c byte) bool {
	return c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// cobolMargin is how many columns stand before the code in fixed format, and
// cobolWidth the column it ends at.
const (
	cobolMargin = 7
	cobolWidth  = 72
)

// cobolFreeFormat reports whether a program is written in free format: it says
// so, or its first heading starts before the column fixed format allows one in.
// A file with neither (a copybook) is read as fixed.
func cobolFreeFormat(src []byte) bool {
	if cobolFreeDirective.Match(src) {
		return true
	}
	for _, m := range cobolHeading.FindAllSubmatchIndex(src, 20) {
		before := string(src[m[2]:m[3]])
		if strings.Contains(before, "*") {
			continue // a heading's words in a comment
		}
		return len(before) < cobolMargin && strings.TrimSpace(before) == ""
	}
	return false
}

// cobolFixedFormat writes a free-format program in fixed format: each line
// moved right by the margin, a `*>` comment and a `>>` directive taken out. A
// line too long for the code columns loses its indentation, then the inside of
// its long literals, and at last its end, with the full stop kept.
func cobolFixedFormat(_ string, src []byte) ([]byte, columnMap, bool) {
	if !cobolFreeFormat(src) {
		return nil, nil, false
	}
	var out bytes.Buffer
	lines := bytes.Split(src, []byte("\n"))
	// The written column of each byte of a line, for the lines that did not just
	// move right.
	moved := map[int][]int{}
	for n, line := range lines {
		if n > 0 {
			out.WriteByte('\n')
		}
		code := bytes.TrimRight(cobolCode(line), " \t\r")
		if len(code) == 0 {
			continue
		}
		out.WriteString(strings.Repeat(" ", cobolMargin))
		if len(code) <= cobolWidth-cobolMargin && bytes.IndexByte(code, '\t') < 0 {
			out.Write(code)
			continue
		}
		text, columns := cobolShorten(code, cobolWidth-cobolMargin)
		out.Write(text)
		moved[n+1] = append(columns, len(code))
	}
	return out.Bytes(), func(line, col int) int {
		col = max(col-cobolMargin, 0)
		if columns, ok := moved[line]; ok {
			return columns[min(col, len(columns)-1)]
		}
		return col
	}, true
}

// cobolCode is a free-format line without its comment, and nothing for a
// directive.
func cobolCode(line []byte) []byte {
	trimmed := bytes.TrimLeft(line, " \t")
	if bytes.HasPrefix(trimmed, []byte(">>")) || bytes.HasPrefix(trimmed, []byte("$")) {
		return nil
	}
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '"' || c == '\'':
			end := bytes.IndexByte(line[i+1:], c)
			if end < 0 {
				return line
			}
			i += end + 1
		case c == '*' && i+1 < len(line) && line[i+1] == '>':
			return line[:i]
		}
	}
	return line
}

// cobolShorten fits a line into width bytes and returns the column each kept
// byte was written in. A tab is one space.
func cobolShorten(code []byte, width int) ([]byte, []int) {
	const keptLiteral = 30 // a program's name is shorter: CALL still reads it whole
	indent := len(code) - len(bytes.TrimLeft(code, " \t"))
	over := len(code) - width
	first := min(indent, max(over, 0))
	over -= first
	var text []byte
	var columns []int
	keep := func(i int) {
		c := code[i]
		if c == '\t' {
			c = ' '
		}
		text, columns = append(text, c), append(columns, i)
	}
	for i := first; i < len(code); i++ {
		keep(i)
		if c := code[i]; c == '"' || c == '\'' {
			end := bytes.IndexByte(code[i+1:], c)
			if end < 0 {
				continue
			}
			end += i + 1
			from := i + 1
			if long := end - from - keptLiteral; long > 0 && over > 0 {
				cut := min(over, end-from-1)
				from, over = from+cut, over-cut
			}
			for j := from; j <= end; j++ {
				keep(j)
			}
			i = end
		}
	}
	if len(text) > width {
		stop := text[len(text)-1] == '.'
		cut := width - 1
		for cut > 0 && text[cut] != ' ' {
			cut--
		}
		text, columns = text[:cut], columns[:cut]
		if stop {
			text, columns = append(text, '.'), append(columns, len(code)-1)
		}
	}
	return text, columns
}
