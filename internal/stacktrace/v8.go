package stacktrace

import (
	"regexp"
	"strings"
)

// V8 (Node.js, Chrome) prints one frame per line, with the function and the
// location in parentheses, or the location alone for an anonymous function:
//
//	TypeError: Cannot read properties of undefined (reading 'id')
//	    at OrderService.place (/app/src/orders/service.ts:42:17)
//	    at async Promise.all (index 0)
//	    at /app/src/server.js:10:5
//
// A source-mapped path (webpack:///./src/x.ts) is kept as written.
var (
	v8AtRe      = regexp.MustCompile(`^\s*at\s+(.*\S)\s*$`)
	v8CauseRe   = regexp.MustCompile(`^\s*\[cause\]:\s*\S`)
	v8LocRe     = regexp.MustCompile(`^(.*?):(\d+):(\d+)$`)
	v8LocLineRe = regexp.MustCompile(`^(.*?):(\d+)$`)
	v8IndexRe   = regexp.MustCompile(`^index \d+$`)
)

func (p *parser) v8Line(i int) bool {
	l := p.lines[i]
	if v8CauseRe.MatchString(l) {
		p.open(JavaScript, l).CausedBy = true
		return true
	}
	m := v8AtRe.FindStringSubmatch(l)
	if m == nil {
		return false
	}
	rest := m[1]
	name, loc := "", rest
	if strings.HasSuffix(rest, ")") {
		if k := strings.LastIndex(rest, " ("); k >= 0 {
			name, loc = rest[:k], rest[k+2:len(rest)-1]
		}
	}
	name = strings.TrimPrefix(name, "async ")
	name = strings.TrimPrefix(name, "new ")

	f := Frame{Language: JavaScript, Function: name, InputLine: i + 1}
	switch {
	case strings.ContainsAny(loc, "() "):
		// An eval frame nests a location inside the location; there is no
		// one file to name. A space is never in a V8 location either.
		if name == "" || loc != "<anonymous>" && !v8IndexRe.MatchString(loc) {
			return false
		}
	case loc == "native" || loc == "<anonymous>":
		if name == "" {
			return false
		}
	default:
		if lm := v8LocRe.FindStringSubmatch(loc); lm != nil && lm[1] != "" {
			f.File, f.Line, f.Column = lm[1], atoi(lm[2]), atoi(lm[3])
		} else if lm := v8LocLineRe.FindStringSubmatch(loc); lm != nil && lm[1] != "" {
			f.File, f.Line = lm[1], atoi(lm[2])
		} else {
			return false
		}
	}
	p.add(f)
	return true
}
