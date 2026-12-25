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
	if depth := backslashes(text, open); depth > 0 {
		return escapedQuote(text, open, end, depth)
	}
	raw := takesBackslash(q, f)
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
			case q == '\'' && shellQuoteLen(rest) > 0: // 'it'\''s'
				k += shellQuoteLen(rest)
				continue
			case goesOn(rest):
				return trimmedLine(text, k, end), true
			}
			return k, true
		}
	}
	return end, false
}

// goesOn reports that what follows a closing quote shows it was not one. In a
// string inside a string a quote can be escaped more or fewer times than it
// seems, so escapes are looked past.
func goesOn(rest string) bool {
	i := 0
	for i < len(rest) && strings.IndexByte("\\\"'`", rest[i]) >= 0 {
		if rest[i] == '\\' && (i == 0 || rest[i-1] != '\\') && i+1 < len(rest) && strings.IndexByte("nrt", rest[i+1]) >= 0 {
			return false // the end of a line of text in code
		}
		i++
	}
	return i < len(rest) && strings.IndexByte(" \t\r\n,;.+*|&<>()[]{}", rest[i]) < 0
}

// escapedQuote is closingQuote for a quote written in a string, behind depth
// backslashes: the one that closes it has as many, and one that is part of the
// value has more.
func escapedQuote(text string, open, end, depth int) (at int, closed bool) {
	run := 0
	for k := open + 1; k < end; k++ {
		switch c := text[k]; {
		case c == '\\':
			run++
			continue
		case c == '\n' || c == '\r':
			return k, false
		case c == text[open] && run == depth:
			if goesOn(text[k+1 : end]) {
				return trimmedLine(text, k, end), true
			}
			return k - depth, true
		}
		run = 0
	}
	return end, false
}

// openingQuote is the offset of the quote that opens a value at i, past the
// backslashes that escape it in a string of its own, or -1.
func openingQuote(text string, i, end int) int {
	for i < end && text[i] == '\\' {
		i++
	}
	if i < end && strings.IndexByte("\"'`", text[i]) >= 0 {
		return i
	}
	return -1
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

// shellQuoteLen is how much of s, after a closing single quote, writes one
// quote and opens the string again: \” or "'"', each escaped any number of
// times when the command is in a string itself.
func shellQuoteLen(s string) int {
	n := 0
	next := func(q byte) bool {
		for n < len(s) && s[n] == '\\' {
			n++
		}
		n++
		return n <= len(s) && s[n-1] == q
	}
	if s != "" && s[0] == '\\' && next('\'') && n < len(s) && s[n] == '\'' {
		return n + 1
	}
	if n = 0; next('"') && next('\'') && next('"') && next('\'') {
		return n
	}
	return 0
}

// takesBackslash reports that a backslash between two q is itself, not an
// escape: in single quotes of YAML, SQL and shells, in any on Windows.
func takesBackslash(q byte, f format) bool {
	return q == '\'' && f.has(formatYAML|formatShell|formatSQL) || f.has(formatWindows)
}

// quotes follows which quote is open along a line, for offsets that only grow.
type quotes struct {
	pos  int
	open byte
}

// closes reports that the quote at i ends a string that began before a
// credential's name ("Password: "), so that no value begins there. One line
// says little about what is open: an apostrophe or a line cut in the middle
// turns it round. So what follows the quote has the last word, and anything
// that can start a value does.
func (s *quotes) closes(text string, i int, f format) bool {
	if next := i + 1; next < len(text) && !isSpaceByte(text[next]) && strings.IndexByte("+,.;:)]}&|<>", text[next]) < 0 {
		return false
	}
	return s.at(text, i, f) == text[i]
}

// at is the quote open at i, or 0.
func (s *quotes) at(text string, i int, f format) byte {
	if s.pos >= i {
		return s.open
	}
	ls := 0
	if n := strings.LastIndexByte(text[s.pos:i], '\n'); n >= 0 {
		*s = quotes{pos: s.pos + n + 1}
		ls = s.pos
	}
	for ; s.pos < i; s.pos++ {
		switch c := text[s.pos]; {
		case c == '\\' && (s.open == 0 || !takesBackslash(s.open, f)):
			s.pos++
		case s.open != 0:
			if c == s.open {
				s.open = 0
			}
		case c == '"' || c == '`':
			s.open = c
		case c == '\'' && (s.pos == ls || !isWordByte(text[s.pos-1])): // not don't
			s.open = c
		}
	}
	return s.open
}

// firstToken is val up to a blank, a quote or a comma. What a value is, is
// decided by it as well as by the whole: a URL or a reference further along
// does not make a credential less of one.
func firstToken(val string) string {
	if n := strings.IndexAny(val, " \t\"'`,"); n >= 0 {
		val = val[:n]
	}
	return strings.TrimRight(val, ";)}]\\")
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
	// The end of a line of code that builds text: "token=${TOKEN}\n" +
	for _, q := range [...]string{`\n"`, `\n'`, "\\n`"} {
		rest, _, _ = strings.Cut(rest, q)
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, `\n`), `\r`)
	rest = escapedBlanks.Replace(rest) // "{{.ID}}\t{{.Name}}"
	if strings.Trim(rest, " \t:/@-_.,=&?+|\"'`;()[]") == "" || isAddress(rest) {
		return true
	}
	if rest[0] == '/' && len(rest) < len(val) && val[0] != '/' {
		return true // $HOME/.config/token
	}
	if strings.Contains(rest, " ") {
		return isProse(rest)
	}
	for _, field := range strings.FieldsFunc(rest, func(r rune) bool { return r == '&' || r == ';' }) {
		if name, ok := strings.CutSuffix(field, "="); ok && isLetters(name) {
			continue // ?token=${TOKEN}&expires=${TIME}
		}
		if !isLabel(field) {
			return false
		}
	}
	return true
}

// isLabel is text of nothing but the names of schemes and credentials.
func isLabel(s string) bool {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !(r < 0x80 && isWordByte(byte(r))) || r == '_' }) {
		if !isAuthScheme(w) && (!isLetters(w) || classifyKey(w) == keyNone) {
			return false
		}
	}
	return true
}

var escapedBlanks = strings.NewReplacer(`\t`, " ", `\n`, " ", `\r`, " ")

// isProse is a message around references: words, settings without a value of
// their own and addresses. "Password for ${USER}:", "user=${A} pass=${B}".
func isProse(s string) bool {
	for _, field := range strings.Fields(s) {
		if isAddress(field) {
			continue
		}
		for _, w := range strings.FieldsFunc(field, func(r rune) bool { return strings.ContainsRune("=;&,/:_-", r) }) {
			if w = strings.Trim(w, ".?!'\"`()[]{}<>|+@"); !isLetters(w) {
				return false
			}
		}
	}
	return true
}

func isLetters(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < 0x80 && (lowerASCII(byte(r)) < 'a' || lowerASCII(byte(r)) > 'z') }) < 0
}

// isPlainURL is a URL with nobody's password in it, and nothing after it.
func isPlainURL(val string) bool {
	return schemeRE.MatchString(val) && !strings.ContainsAny(val, "@\"'`\\")
}

func isWordRune(r rune) bool { return r >= 0x80 || isWordByte(byte(r)) }

// isAddress is a URL some of which was a reference, and that has no user name
// or password written in it.
func isAddress(rest string) bool {
	scheme, after, ok := strings.Cut(strings.TrimLeft(rest, "\"'`\\ "), "://")
	if !ok || !isLetters(scheme) || strings.ContainsAny(strings.TrimRight(after, "\"'`\\,;)]} "), "\"'`\\") {
		return false
	}
	user, _, ok := strings.Cut(after, "@")
	return !ok || strings.Trim(user, ":") == ""
}

// isWhollyReference is isReferenceTo for a place where everything written is
// a credential, so that a literal beside the reference is part of one.
func isWhollyReference(val string) bool {
	rest, found := withoutReferences(val)
	return found && strings.IndexFunc(rest, isWordRune) < 0
}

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

// nextPlaceholder is the first placeholder at or after from.
func nextPlaceholder(text string, from int) (start, end int, ok bool) {
	for {
		n := strings.Index(text[from:], redactPrefix)
		if n < 0 {
			return 0, 0, false
		}
		from += n
		if end, _, ok := placeholderAt(text, from); ok {
			return from, end, true
		}
		from += len(redactPrefix)
	}
}

// joinPlaceholders finds the placeholders that have text right against them:
// a vendor's token was in the middle of a credential (hunter2-AKIA...-x1) in a
// form the rules did not know then. In filled, letters and digits stand in
// their place, as many bytes as they have, so that the credential reads as the
// one value it is.
func joinPlaceholders(text string) (filled string, joined []span) {
	for at := 0; ; {
		s, e, ok := nextPlaceholder(text, at)
		if !ok {
			break
		}
		at = e
		if s > 0 && text[s-1] == ':' && e < len(text) && text[e] == '@' && strings.HasPrefix(text[s:], redactPrefix+string(CategoryConnectionString)) {
			rest := text[e+1 : min(len(text), e+maxHeaderLen)]
			if n := strings.IndexFunc(rest, func(r rune) bool { return r == '"' || r == '\'' || r < 0x80 && isSpaceByte(byte(r)) }); n >= 0 {
				rest = rest[:n]
			}
			if strings.IndexByte(rest, '@') < 0 {
				continue // all of a URL's password
			}
		}
		if isJoined(text, s, e) {
			joined = append(joined, span{start: s, end: e})
		}
	}
	return overwrite(text, joined), joined
}

// isJoined reports whether text[s:e] is only a part of the value it is in.
func isJoined(text string, s, e int) bool {
	return s > 0 && joins(text[s-1]) && text[s-1] != ':' && text[s-1] != '=' || e < len(text) && joins(text[e])
}

// overwrite puts letters and digits over the spans.
func overwrite(text string, spans []span) string {
	if len(spans) == 0 {
		return text
	}
	b := []byte(text)
	for _, p := range spans {
		for i := p.start; i < p.end; i++ {
			b[i] = "xZ7"[(i-p.start)%3]
		}
	}
	return string(b)
}

// joins is a byte that would be part of a value beside it. Quotes, brackets
// and what separates values are not.
func joins(c byte) bool {
	return !isSpaceByte(c) && strings.IndexByte("\"'`\\,;()[]{}<>|", c) < 0
}

// hasPlaceholder reports whether val holds a placeholder.
func hasPlaceholder(val string) bool {
	_, _, ok := nextPlaceholder(val, 0)
	return ok
}

// appendAround adds text[s:e] without the placeholders in it: what an earlier
// pass left of a value that is known to be one. What stands between two
// placeholders loses the signs before its first letter; the value's own
// first signs belong to it.
func appendAround(out []span, text string, s, e int, cat Category) []span {
	first := s
	add := func(s, e int) {
		w := s
		for ; w < e && !isWordByte(text[w]); w++ {
		}
		if w == e {
			return
		}
		if s > first {
			s = w
		}
		out = append(out, span{start: s, end: e, cat: cat, structured: true})
	}
	for {
		p, end, ok := nextPlaceholder(text[:e], s)
		if !ok {
			add(s, e)
			return out
		}
		add(s, p)
		s = end
	}
}
