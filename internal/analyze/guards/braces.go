package guards

import (
	"regexp"
	"sort"
	"strings"
)

type blockKind int

const (
	kindPlain blockKind = iota
	kindIf
	kindElseIf
	kindElse
	kindSwitch
	kindCatch
	kindWhile
	kindFunc
)

type caseMark struct {
	off   int
	label string
}

type block struct {
	kind      blockKind
	open, end int // offsets of '{' and of the matching '}' (len(src) if unclosed)
	cond      string
	tag       string // switch tag
	parent    *block
	chain     []string // conditions of the if-chain up to and including this block
	cases     []caseMark
	closed    bool
}

type early struct {
	pos    int // offset from which the negation holds
	parent *block
	cond   string
}

type braceFile struct {
	src, masked []byte
	lineStart   []int
	blocks      []*block
	earlyExits  []early
	root        *block
}

var (
	reTerminator = regexp.MustCompile(`^(return|throw|panic\s*\(|continue|break|os\.Exit\s*\(|log\.Fatal\w*\s*\()`)
	reOneLineIf  = regexp.MustCompile(`^if\s*\((.*)\)\s*(return|throw|continue|break)\b`)
	reGoFunc     = regexp.MustCompile(`(^|[^\w$])func\b`)
	reMethod     = regexp.MustCompile(`^(?:(?:public|private|protected|static|async|get|set|override|readonly|final|abstract|synchronized)\s+)*\*?\s*([A-Za-z_$][\w$]*)\s*(?:<.*>)?\s*\(.*\)\s*(?::\s*[^{]+)?$`)
	controlWords = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "with": true, "else": true, "return": true, "do": true, "try": true, "foreach": true, "using": true, "lock": true, "select": true, "synchronized": true}
)

// mask returns src with comments blanked and string contents blanked (quote
// marks and newlines kept), so every offset is the same as in src.
func mask(src []byte, lang string) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	blank := func(a, b int) {
		for i := a; i < b && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	hashComment := lang == "python" || lang == "ruby" || lang == "bash"
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '/' && !hashComment:
			j := i
			for j < len(src) && src[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j - 1
		case c == '/' && i+1 < len(src) && src[i+1] == '*' && !hashComment:
			j := i + 2
			for j+1 < len(src) && (src[j] != '*' || src[j+1] != '/') {
				j++
			}
			j += 2
			blank(i, j)
			i = j - 1
		case c == '#' && hashComment:
			j := i
			for j < len(src) && src[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j - 1
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			multi := c == '`'
			for j < len(src) {
				if src[j] == '\\' && (c != '`' || lang != "go") {
					j += 2
					continue
				}
				if src[j] == c {
					break
				}
				if src[j] == '\n' && !multi {
					break
				}
				j++
			}
			if j > len(src) {
				j = len(src)
			}
			blank(i+1, j)
			i = j
		}
	}
	return out
}

func parseBraces(src []byte, lang string) *braceFile {
	f := &braceFile{src: src, masked: mask(src, lang)}
	f.lineStart = []int{0}
	for i, c := range src {
		if c == '\n' {
			f.lineStart = append(f.lineStart, i+1)
		}
	}
	f.root = &block{kind: kindPlain, end: len(src)}
	cur := f.root
	m := f.masked
	stmt := 0
	pdepth := 0
	goLike := lang == "go"
	var lastClosed *block // block closed with only whitespace since
	lastClosedAt := 0

	startStmt := func(i int) { stmt = i; pdepth = 0 }
	for i := 0; i < len(m); i++ {
		c := m[i]
		switch c {
		case '(', '[':
			pdepth++
		case ')', ']':
			if pdepth > 0 {
				pdepth--
			}
		case '{':
			hdr := strings.TrimSpace(string(m[stmt:i]))
			b := &block{open: i, end: len(m), parent: cur}
			f.classify(b, hdr, string(src[stmt:i]), lastClosed, lastClosedAt, stmt)
			f.blocks = append(f.blocks, b)
			cur = b
			lastClosed = nil
			startStmt(i + 1)
		case '}':
			f.finishStmt(cur, string(m[stmt:i]), string(src[stmt:i]), i)
			if cur != f.root {
				cur.end = i
				cur.closed = true
				f.closeBlock(cur, i)
				lastClosed, lastClosedAt = cur, i+1
				cur = cur.parent
			}
			startStmt(i + 1)
		case ';':
			if pdepth > 0 {
				continue
			}
			txt := strings.TrimSpace(string(m[stmt:i]))
			if goLike && (strings.HasPrefix(txt, "if ") || strings.HasPrefix(txt, "switch ") || strings.HasPrefix(txt, "for ")) {
				continue // Go init statement: the header continues
			}
			f.finishStmt(cur, string(m[stmt:i]), string(src[stmt:i]), i)
			startStmt(i + 1)
		case ':':
			if pdepth > 0 || cur.kind != kindSwitch {
				continue
			}
			if i+1 < len(m) && m[i+1] == ':' || i > 0 && m[i-1] == ':' {
				continue
			}
			from := stmt
			if k := strings.LastIndexByte(string(m[stmt:i]), '\n'); k >= 0 {
				from = stmt + k + 1 // a case label starts its own line
			}
			txt := strings.TrimSpace(string(m[from:i]))
			if strings.HasPrefix(txt, "case ") || txt == "default" || strings.HasPrefix(txt, "case(") {
				orig := strings.TrimSpace(string(src[from:i]))
				cur.cases = append(cur.cases, caseMark{off: i, label: caseLabel(cur.tag, orig)})
				startStmt(i + 1)
			}
		}
		if lastClosedAt >= 0 && lastClosed != nil && i >= lastClosedAt && c > ' ' && c != '}' {
			if !strings.HasPrefix(string(m[i:min(i+4, len(m))]), "else") {
				lastClosed = nil
			}
			lastClosedAt = -1 // decided at the first token after the brace
		}
	}
	return f
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func caseLabel(tag, c string) string {
	if strings.HasPrefix(c, "default") {
		if tag == "" {
			return "default case"
		}
		return "default case of " + tag
	}
	v := strings.TrimSpace(strings.TrimPrefix(c, "case"))
	if tag == "" {
		return v
	}
	if strings.Contains(v, ",") {
		return tag + " in (" + v + ")"
	}
	return tag + " == " + v
}

// parenBody returns the text inside the first balanced parentheses of s.
func parenBody(s string) (string, bool) {
	a := strings.IndexByte(s, '(')
	if a < 0 {
		return "", false
	}
	d := 0
	for i := a; i < len(s); i++ {
		switch s[i] {
		case '(':
			d++
		case ')':
			d--
			if d == 0 {
				return strings.TrimSpace(s[a+1 : i]), true
			}
		}
	}
	return "", false
}

// kwCond returns the condition after a leading keyword, parenthesised (C
// family) or bare (Go).
func kwCond(h, kw string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(h, kw))
	if strings.HasPrefix(rest, "(") {
		if b, ok := parenBody(rest); ok {
			return b
		}
	}
	if i := strings.LastIndexByte(rest, ';'); i >= 0 { // Go: if init; cond
		rest = rest[i+1:]
	}
	return strings.TrimSpace(rest)
}

func startsWord(h, w string) bool {
	if !strings.HasPrefix(h, w) {
		return false
	}
	return len(h) == len(w) || !isIdent(h[len(w)])
}

func (f *braceFile) classify(b *block, hdr, orig string, prev *block, prevAt, stmt int) {
	h := hdr
	o := strings.TrimSpace(orig)
	switch {
	case startsWord(h, "else"):
		rest := strings.TrimSpace(strings.TrimPrefix(h, "else"))
		var chain []string
		if prev != nil && prev.parent == b.parent {
			chain = prev.chain
		}
		if startsWord(rest, "if") {
			b.kind = kindElseIf
			b.cond = kwCond(strings.TrimSpace(strings.TrimPrefix(o, "else")), "if")
			b.chain = append(append([]string{}, chain...), b.cond)
		} else {
			b.kind = kindElse
			b.chain = chain
		}
	case startsWord(h, "if"):
		b.kind = kindIf
		b.cond = kwCond(o, "if")
		b.chain = []string{b.cond}
	case startsWord(h, "switch"):
		b.kind = kindSwitch
		b.tag = kwCond(o, "switch")
		if strings.Contains(b.tag, ".(type)") {
			b.tag = strings.TrimSpace(b.tag)
		}
	case startsWord(h, "catch"):
		b.kind = kindCatch
		b.cond = "an error is caught"
		if body, ok := parenBody(o); ok && body != "" {
			b.cond = "an error is caught (" + body + ")"
		}
	case startsWord(h, "while"):
		b.kind = kindWhile
		b.cond = kwCond(o, "while")
	case reGoFunc.MatchString(h) || startsWord(h, "function") ||
		strings.Contains(h, "=>") || startsWord(h, "async") && strings.Contains(h, "("):
		b.kind = kindFunc
	default:
		if m := reMethod.FindStringSubmatch(h); m != nil && !controlWords[m[1]] {
			b.kind = kindFunc
		}
	}
}

// finishStmt records a one-line early exit: `if (c) return x;`.
func (f *braceFile) finishStmt(cur *block, masked, orig string, at int) {
	t := strings.TrimSpace(masked)
	if m := reOneLineIf.FindStringSubmatch(t); m != nil {
		o := strings.TrimSpace(orig)
		if body, ok := parenBody(strings.TrimPrefix(o, "if")); ok {
			f.earlyExits = append(f.earlyExits, early{pos: at, parent: cur, cond: body})
		}
	}
}

// closeBlock records `if (c) { ...; return }` as an early exit for the
// parent block, provided the if stands alone (no else-if or else follows).
func (f *braceFile) closeBlock(b *block, at int) {
	if b.kind != kindIf {
		return
	}
	body := strings.TrimSpace(string(f.masked[b.open+1 : at]))
	body = strings.TrimSpace(strings.TrimRight(body, "; \t\n"))
	if body == "" {
		return
	}
	cut := strings.LastIndexAny(body, ";{}")
	last := strings.TrimSpace(body[cut+1:])
	if !reTerminator.MatchString(last) {
		return
	}
	// Remember it as pending until we know no else follows.
	f.earlyExits = append(f.earlyExits, early{pos: -(at + 1), parent: b.parent, cond: b.cond})
}

func (f *braceFile) offset(line, col int) (int, bool) {
	if line < 1 || line > len(f.lineStart) {
		return 0, false
	}
	start := f.lineStart[line-1]
	end := len(f.src)
	if line < len(f.lineStart) {
		end = f.lineStart[line] - 1
	}
	if col > 0 {
		o := start + col - 1
		if o > end {
			o = end
		}
		return o, true
	}
	o := start
	for o < end && (f.src[o] == ' ' || f.src[o] == '\t') {
		o++
	}
	return o, true
}

func (f *braceFile) labels(line, col int) []string {
	off, ok := f.offset(line, col)
	if !ok {
		return nil
	}
	// Enclosing blocks, innermost first, up to and including the function.
	var chain []*block
	for _, b := range f.blocks {
		if b.open < off && off <= b.end {
			chain = append(chain, b)
		}
	}
	sort.Slice(chain, func(i, j int) bool { return chain[i].open > chain[j].open })
	var levels [][]string
	scope := []*block{}
	for _, b := range chain {
		scope = append(scope, b)
		if b.kind == kindFunc {
			break
		}
	}
	if len(scope) > 0 && scope[len(scope)-1].kind != kindFunc {
		scope = append(scope, f.root) // no function: top level
	} else {
		scope = append(scope, nil)
	}
	for i := 0; i < len(scope)-1; i++ {
		b := scope[i]
		var l []string
		switch b.kind {
		case kindIf, kindWhile:
			l = append(l, b.cond)
		case kindElseIf:
			for _, c := range b.chain[:len(b.chain)-1] {
				l = append(l, neg(c))
			}
			l = append(l, b.cond)
		case kindElse:
			for _, c := range b.chain {
				l = append(l, neg(c))
			}
		case kindCatch:
			l = append(l, b.cond)
		case kindSwitch:
			var mk *caseMark
			for k := range b.cases {
				if b.cases[k].off < off {
					mk = &b.cases[k]
				}
			}
			if mk != nil {
				l = append(l, mk.label)
			}
		}
		// Early exits among b's own statements before the site.
		levels = append(levels, append(l, f.earlyLabels(b, off)...))
	}
	// The function (or root) body's own early exits belong to the level
	// that contains the site directly; blocks above handled by the loop,
	// the function block itself carries only early exits.
	var out []string
	for i := len(levels) - 1; i >= 0; i-- {
		out = append(out, levels[i]...)
	}
	// Same-line operators.
	ls := f.lineStart[line-1]
	le := len(f.src)
	if line < len(f.lineStart) {
		le = f.lineStart[line] - 1
	}
	if off >= ls && off <= le {
		out = append(out, inlineLabels(string(f.masked[ls:le]), string(f.src[ls:le]), off-ls, inlineSyntax{and: "&&", or: "||", ternary: true})...)
	}
	return dedup(out)
}

func dedup(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// earlyLabels lists the negations of early exits made directly in b before
// off, in source order.
func (f *braceFile) earlyLabels(b *block, off int) []string {
	var out []string
	for _, e := range f.earlyExits {
		if e.parent != b {
			continue
		}
		pos := e.pos
		if pos < 0 {
			// Block form: valid only when no else follows the closed if.
			end := -pos - 1
			if f.followedByElse(end) {
				continue
			}
			pos = end
		}
		if pos < off {
			out = append(out, neg(e.cond))
		}
	}
	return out
}

func (f *braceFile) followedByElse(closeAt int) bool {
	i := closeAt + 1
	for i < len(f.masked) && (f.masked[i] == ' ' || f.masked[i] == '\t' || f.masked[i] == '\n' || f.masked[i] == '\r') {
		i++
	}
	return strings.HasPrefix(string(f.masked[i:min(i+4, len(f.masked))]), "else")
}
