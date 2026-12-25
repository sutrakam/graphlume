package security

import "strings"

// Where a value ends.
//
// One rule holds for every form: after a credential's name, a value whose end
// is not certain goes on to the end of its line. A quote that never closes, a
// closing quote with more of a word right after it, and text that a YAML
// scalar cannot be followed by are all read that way. Guessing short shows
// the rest of a credential; guessing long hides some punctuation.

// closingQuote is the offset of the quote that ends the literal opened at
// open, read no further than end or the line. closed is false when there is
// none. Where text after the quote says the value goes on, the offset is the
// end of the line instead.
func closingQuote(text string, open, end int, f format) (at int, closed bool) {
	q := text[open]
	// YAML, SQL and shells take a backslash in single quotes as itself.
	raw := q == '\'' && f.has(formatYAML|formatShell|formatSQL)
	for k := open + 1; k < end; k++ {
		switch c := text[k]; {
		case c == '\\' && !raw:
			k++
		case c == '\n' || c == '\r':
			return k, false
		case c == q:
			rest := text[k+1 : end]
			switch {
			case k == open+1 && !raw && (rest == "" || rest[0] == q):
				return k, true // empty, or the first of Python's three
			case rest != "" && rest[0] == q: // a doubled quote: YAML, SQL, CSV
				k++
				continue
			case q == '\'' && strings.HasPrefix(rest, `\''`): // 'it'\''s' in a shell
				k += 3
				continue
			case q == '\'' && strings.HasPrefix(rest, `"'"'`): // 'it'"'"'s'
				k += 4
				continue
			case rest != "" && (isWordByte(rest[0]) || rest[0] == '$' || rest[0] == '@'):
				return trimmedLine(text, k, end), true
			}
			return k, true
		}
	}
	return end, false
}

// scalarEnd is closingQuote for a whole YAML scalar, which nothing but a
// comment or a flow collection's own punctuation can follow.
func scalarEnd(text string, open, end int, f format) (at int, closed bool) {
	at, closed = closingQuote(text, open, end, f)
	if !closed || at >= end {
		return at, closed
	}
	rest := strings.TrimLeft(text[at+1:end], " \t")
	if rest != "" && strings.IndexByte("\r\n#,]}", rest[0]) < 0 {
		at = trimmedLine(text, at, end)
	}
	return at, true
}

// trimmedLine is the end of the line from is on, without its trailing blanks.
func trimmedLine(text string, from, end int) int {
	for i := from; i < end; i++ {
		if text[i] == '\n' || text[i] == '\r' {
			end = i
			break
		}
	}
	return from + len(strings.TrimRight(text[from:end], " \t"))
}

// quotes follows which quote is open along a line, so that the quote closing
// a message (`"Password: "`) is not taken for one that opens a value.
type quotes struct {
	at   int
	open byte
}

// to reads on to offset i and returns the quote open there, or 0. ls is where
// the line of i starts.
func (s *quotes) to(text string, ls, i int) byte {
	if s.at < ls {
		*s = quotes{at: ls}
	}
	for ; s.at < i; s.at++ {
		switch c := text[s.at]; {
		case c == '\\':
			s.at++
		case s.open != 0:
			if c == s.open {
				s.open = 0
			}
		case c == '"' || c == '`':
			s.open = c
		case c == '\'' && (s.at == ls || !isWordByte(text[s.at-1])): // not don't
			s.open = c
		}
	}
	return s.open
}

// isReferenceTo is a value that names where the credential is instead of being
// it: $NAME, ${NAME}, $(command), {{ expression }}, %(name)s, <%= x %>, alone,
// one after another, or as parts of a URL, a path or a header. A value that
// only contains one is not: the rest of it is a literal.
func isReferenceTo(val string) bool {
	if val[0] != '$' && !containsAny(val, "${", "{{", "%(", "<%", "$(") {
		return false
	}
	rest, found := withoutReferences(val)
	if !found {
		return false
	}
	if strings.Trim(rest, " \t:/@-_.,=&?+|\"'`;()[]") == "" || strings.Contains(rest, "://") {
		return true
	}
	if rest[0] == '/' && len(rest) < len(val) && val[0] != '/' {
		return true // $HOME/.config/token
	}
	words := strings.FieldsFunc(rest, func(r rune) bool { return !(r < 0x80 && isWordByte(byte(r))) || r == '_' })
	prose := strings.Contains(strings.TrimSpace(rest), " ")
	for _, w := range words {
		if !isAuthScheme(w) && classifyKey(w) == keyNone && !(prose && !hasDigit(w)) {
			return false
		}
	}
	return true
}

// isWhollyReference is isReferenceTo for a place where everything written is
// a credential, so that a literal beside the reference is part of one.
func isWhollyReference(val string) bool {
	rest, found := withoutReferences(val)
	return found && strings.IndexFunc(rest, func(r rune) bool { return r >= 0x80 || isWordByte(byte(r)) }) < 0
}

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

// withoutReferences is val with its references taken out. One that is cut off
// by the end of val runs to the end: a bare value is read up to a space.
func withoutReferences(val string) (rest string, found bool) {
	var b strings.Builder
	for i := 0; i < len(val); {
		n := referenceLen(val[i:])
		if n == 0 {
			b.WriteByte(val[i])
			i++
			continue
		}
		found = true
		i += n
	}
	return b.String(), found
}

func referenceLen(s string) int {
	until := func(from int, mark string) int {
		if n := strings.Index(s[from:], mark); n >= 0 {
			return from + n + len(mark)
		}
		return len(s)
	}
	switch {
	case strings.HasPrefix(s, "{{"):
		return until(2, "}}")
	case strings.HasPrefix(s, "<%"):
		return until(2, "%>")
	case strings.HasPrefix(s, "%("):
		n := until(2, ")")
		if n < len(s) && isWordByte(s[n]) {
			n++ // the conversion in %(name)s
		}
		return n
	case strings.HasPrefix(s, "${"):
		return accessorsLen(s, balanced(s, 1, '{', '}'))
	case strings.HasPrefix(s, "$("):
		return accessorsLen(s, balanced(s, 1, '(', ')'))
	case s[0] != '$':
		return 0
	}
	i := 1
	if i < len(s) && s[i] == '$' {
		i++ // $$NAME, as make and compose escape it
	}
	n := i
	for n < len(s) && isWordByte(s[n]) {
		n++
	}
	switch {
	case n == i:
		if len(s) == i || len(s) == i+1 && strings.IndexByte("@*?#!<^.", s[i]) >= 0 {
			return len(s) // $@
		}
		if s[i] == '.' && i == 1 {
			return accessorsLen(s, i) // $.path
		}
		return 0
	case s[i] >= '0' && s[i] <= '9':
		if n != i+1 || n < len(s) && s[n] == '$' {
			return 0 // $2y$10$..., a password hash
		}
	}
	if n < len(s) && s[n] == ':' { // PowerShell's $env:NAME
		switch strings.ToLower(s[i:n]) {
		case "env", "script", "global", "private", "local", "using", "variable":
			for n++; n < len(s) && isWordByte(s[n]); {
				n++
			}
		}
	}
	return accessorsLen(s, n)
}

// accessorsLen goes on over what is read from a variable: ->name, ::NAME,
// ?.name, .name, ["name"] and a call.
func accessorsLen(s string, n int) int {
	for n < len(s) {
		m := n
		switch {
		case s[n] == '[':
			m = balanced(s, n, '[', ']')
		case s[n] == '(':
			m = balanced(s, n, '(', ')')
		default:
			for _, op := range [...]string{"?->", "->", "::", "?.", "."} {
				if strings.HasPrefix(s[n:], op) {
					m = n + len(op)
					for m < len(s) && (isWordByte(s[m]) || s[m] == '$') {
						m++
					}
					if m == n+len(op) {
						m = n
					}
					break
				}
			}
		}
		if m == n {
			break
		}
		n = m
	}
	return n
}

// balanced is the offset after the bracket that closes the one at from.
func balanced(s string, from int, open, end byte) int {
	depth := 0
	for i := from; i < len(s); i++ {
		switch s[i] {
		case open:
			depth++
		case end:
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// knownCategories are what a placeholder may name.
var knownCategories = func() map[Category]bool {
	m := map[Category]bool{
		CategoryPrivateKey: true, CategoryPassword: true, CategoryAPIKey: true, CategoryToken: true,
		CategorySecret: true, CategoryHighEntropy: true, CategorySensitiveFile: true, "value": true,
	}
	for _, d := range detectors {
		m[d.cat] = true
	}
	return m
}()

// placeholderAt reads a placeholder this package wrote at i: where it ends
// and what it names. Text that only looks like one is text. One cut off by
// the end of the text is still one.
func placeholderAt(text string, i int) (end int, cat Category, ok bool) {
	if !strings.HasPrefix(text[i:], redactPrefix) {
		return i, "", false
	}
	s := i + len(redactPrefix)
	e := s
	for e < len(text) && e-s < maxKeyLen && (isWordByte(text[e]) || text[e] == '-') {
		e++
	}
	cat = Category(text[s:e])
	if e == len(text) {
		for c := range knownCategories {
			if strings.HasPrefix(string(c), string(cat)) {
				return e, CategorySecret, true
			}
		}
		return i, "", false
	}
	if !knownCategories[cat] {
		return i, "", false
	}
	if text[e] == ']' {
		return e + 1, cat, true
	}
	return i, "", false
}

// hasPlaceholder reports whether val holds a placeholder.
func hasPlaceholder(val string) bool {
	for i := 0; ; {
		n := strings.Index(val[i:], redactPrefix)
		if n < 0 {
			return false
		}
		if _, _, ok := placeholderAt(val, i+n); ok {
			return true
		}
		i += n + len(redactPrefix)
	}
}

// appendAround adds text[s:e] without the placeholders in it: what an earlier
// pass left of a value that is known to be one.
func appendAround(out []span, text string, s, e int, cat Category) []span {
	add := func(s, e int) {
		for ; s < e && !isWordByte(text[s]); s++ {
		}
		if s < e {
			out = append(out, span{start: s, end: e, cat: cat, structured: true})
		}
	}
	for i := s; ; {
		n := strings.Index(text[i:e], redactPrefix)
		if n < 0 {
			add(s, e)
			return out
		}
		i += n
		end, _, ok := placeholderAt(text[:e], i)
		if !ok {
			i += len(redactPrefix)
			continue
		}
		add(s, i)
		i, s = end, end
	}
}
