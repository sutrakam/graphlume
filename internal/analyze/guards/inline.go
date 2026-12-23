package guards

import "strings"

// inlineLabels reads the part of one line that precedes the call: a ternary
// (`c ? call() : other`) or a short-circuit operator (`c && call()`).
// masked is the line with strings blanked, orig the same line unmasked, off
// the byte offset of the call within it. and/or/ternary spell the operators.
type inlineSyntax struct {
	and, or string
	ternary bool // c ? a : b
	pyCond  bool // a if c else b
}

func inlineLabels(masked, orig string, off int, s inlineSyntax) []string {
	if off > len(masked) {
		off = len(masked)
	}
	var out []string
	// Split at depth 0 of the text before the call.
	depth := 0
	var parts []string // operands separated by and/or
	var ops []string
	last := 0
	qPos, cPos := -1, -1
	for i := 0; i < off; i++ {
		switch masked[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		}
		if depth != 0 {
			continue
		}
		if strings.HasPrefix(masked[i:], s.and) && s.and != "" && opBoundary(masked, i, s.and) {
			parts = append(parts, orig[last:i])
			ops = append(ops, "and")
			last = i + len(s.and)
			i += len(s.and) - 1
			continue
		}
		if strings.HasPrefix(masked[i:], s.or) && s.or != "" && opBoundary(masked, i, s.or) {
			parts = append(parts, orig[last:i])
			ops = append(ops, "or")
			last = i + len(s.or)
			i += len(s.or) - 1
			continue
		}
		if s.ternary && masked[i] == '?' && qPos < 0 {
			next := byte(0)
			if i+1 < len(masked) {
				next = masked[i+1]
			}
			if next != '.' && next != '?' && (i == 0 || masked[i-1] != '?') {
				qPos = i
			}
		} else if s.ternary && masked[i] == ':' && qPos >= 0 && cPos < 0 {
			cPos = i
		}
	}
	if s.ternary && qPos >= 0 {
		cond := ternaryCond(orig[:qPos])
		if cond != "" {
			if cPos >= 0 {
				out = append(out, neg(cond))
			} else {
				out = append(out, cond)
			}
		}
		return out
	}
	if s.pyCond {
		if l, ok := pyTernary(masked, orig, off); ok {
			return l
		}
	}
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i == 0 {
			p = stripLead(p)
		}
		if p == "" {
			continue
		}
		// The operand before operator i guards the call only if every
		// operator up to the call is the same kind.
		if ops[i] == "and" {
			out = append(out, p)
		} else {
			out = append(out, neg(p))
		}
	}
	return out
}

func opBoundary(s string, i int, op string) bool {
	if op[0] >= 'a' && op[0] <= 'z' { // word operator: and / or
		if i > 0 && isIdent(s[i-1]) {
			return false
		}
		if j := i + len(op); j < len(s) && isIdent(s[j]) {
			return false
		}
	}
	return true
}

func isIdent(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// stripLead removes what precedes a condition on a statement line:
// `if (`, `return `, `x = `, `const x = `.
func stripLead(p string) string {
	p = strings.TrimSpace(p)
	for _, kw := range []string{"return ", "if (", "if ", "while (", "while ", "assert ", "await "} {
		if strings.HasPrefix(p, kw) {
			p = strings.TrimSpace(p[len(kw):])
			break
		}
	}
	p = strings.TrimLeft(p, "(")
	if i := lastAssign(p); i >= 0 {
		p = strings.TrimSpace(p[i+1:])
	}
	return p
}

func ternaryCond(p string) string { return strings.TrimSpace(stripLead(p)) }

// lastAssign returns the index of the last plain `=` or `:=` assignment.
func lastAssign(p string) int {
	idx := -1
	for i := 0; i < len(p); i++ {
		if p[i] != '=' {
			continue
		}
		prev, next := byte(0), byte(0)
		if i > 0 {
			prev = p[i-1]
		}
		if i+1 < len(p) {
			next = p[i+1]
		}
		if next == '=' || next == '>' || prev == '=' || prev == '!' || prev == '<' || prev == '>' {
			continue
		}
		idx = i
	}
	return idx
}

// pyTernary reads `a if c else b` for a call at off.
func pyTernary(masked, orig string, off int) ([]string, bool) {
	ifAt := indexWord(masked, "if", 0)
	if ifAt < 0 {
		return nil, false
	}
	elseAt := indexWord(masked, "else", ifAt)
	if elseAt < 0 {
		return nil, false
	}
	// A statement `if c:` has no else on its line; only a ternary does.
	cond := strings.TrimSpace(orig[ifAt+2 : elseAt])
	if cond == "" {
		return nil, false
	}
	switch {
	case off < ifAt:
		return []string{cond}, true
	case off > elseAt:
		return []string{neg(cond)}, true
	}
	return nil, false
}

func indexWord(s, w string, from int) int {
	for i := from; i+len(w) <= len(s); i++ {
		if s[i:i+len(w)] != w {
			continue
		}
		if i > 0 && isIdent(s[i-1]) {
			continue
		}
		if j := i + len(w); j < len(s) && isIdent(s[j]) {
			continue
		}
		return i
	}
	return -1
}
