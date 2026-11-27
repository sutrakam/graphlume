package stacktrace

import (
	"regexp"
	"strings"
)

// Python prints the outermost frame first, each followed by its source line,
// and names the exception last:
//
//	Traceback (most recent call last):
//	  File "/app/shop/orders.py", line 42, in place_order
//	    total = price(order)
//	ValueError: negative total
//
// Exception groups (3.11) prefix every line with "  | ", and 3.11 marks the
// failing expression with a line of carets.
var (
	pyTracebackRe = regexp.MustCompile(`^[\s|+-]*Traceback \(most recent call last\):\s*$`)
	pyFileRe      = regexp.MustCompile(`^[\s|]*File "(.+)", line (\d+)(?:, in (.+?))?\s*$`)
	pyRepeatRe    = regexp.MustCompile(`^[\s|]*\[Previous line repeated (\d+) more times?\]\s*$`)
	pyCaretRe     = regexp.MustCompile(`^[\s|]*[\^~]+\s*$`)
)

func (p *parser) pythonLine(i int) (int, bool) {
	l := p.lines[i]
	if pyTracebackRe.MatchString(l) {
		p.open(Python, "")
		return 0, true
	}
	if m := pyRepeatRe.FindStringSubmatch(l); m != nil {
		if p.cur >= 0 {
			p.tr.Sections[p.cur].Omitted += atoi(m[1])
		}
		return 0, true
	}
	m := pyFileRe.FindStringSubmatch(l)
	if m == nil {
		return 0, false
	}
	p.add(Frame{Language: Python, Function: m[3], File: m[1], Line: atoi(m[2]), InputLine: i + 1})

	// The source line, and the caret line under it, belong to this frame.
	consumed := 0
	indent := indentOf(l)
	if next := i + 1; next < len(p.lines) {
		src := p.lines[next]
		if strings.TrimSpace(src) != "" && indentOf(src) > indent && !pyFileRe.MatchString(src) && !pyTracebackRe.MatchString(src) {
			consumed++
		}
	}
	for next := i + 1 + consumed; next < len(p.lines) && pyCaretRe.MatchString(p.lines[next]); next++ {
		consumed++
	}
	return consumed, true
}

func indentOf(l string) int {
	return len(l) - len(strings.TrimLeft(l, " \t|"))
}
