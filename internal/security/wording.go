package security

import (
	"regexp"
	"strings"
)

// Values that the format gives a place away from the name, on the lines below
// it, and values of several words. The rule is one for all of them: what
// belongs to a credential's name is hidden, whole, unless the whole is a
// label. Nothing is decided by a line or a word of it, and what is left alone
// is read by the other rules like any text.

// holdsSecret reports that val, all of the value of key, is to be hidden. One
// word is held to configValue, as everywhere.
func holdsSecret(key, val string) bool {
	if !strings.ContainsAny(val, " \t\n") {
		return configValue(key, val)
	}
	return !isNoSecret(key, val)
}

// isNoSecret is a label, and a value with nothing in it but references
// (${DB_PASSWORD}) and signs.
func isNoSecret(key, val string) bool {
	rest, _ := withoutReferences(val)
	return strings.IndexFunc(rest, isWordRune) < 0 || isNameLabel(key, val)
}

// labelLead is what may stand before the name in a label: "Please enter your
// new password:". labelNames are the names, beside the words of the key.
var (
	labelLead  = regexp.MustCompile(`^(please )?((enter|type|choose|confirm|repeat|change|reset|forgot|show|hide) )?((a|an|the|your) )?((new|old|current) )?`)
	labelNames = wordSet("password", "passphrase", "passcode", "secret", "token", "api key", "api token", "access key", "access token",
		"secret key", "client secret", "credentials")
)

// isNameLabel reports that val only names the credential, in one of the few
// ways that a form or a prompt does.
func isNameLabel(key, val string) bool {
	if len(val) > maxKeyLen {
		return false
	}
	val = strings.Join(strings.Fields(strings.ToLower(strings.Trim(val, " \t\r\n.:?!*"))), " ")
	val = val[len(labelLead.FindString(val)):]
	if labelNames[val] {
		return true
	}
	words := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '_' || r == '-' || r == '.' || r == ' ' {
				return -1
			}
			return r
		}, strings.ToLower(s))
	}
	return val != "" && words(val) == words(key)
}

// hideValue redacts the parts, the lines of one value of the key before sep,
// or none of it. Placeholders in it stay as they are. after is where reading
// goes on: behind what was hidden, or else right behind sep.
func hideValue(out []span, text, key string, cat Category, sep int, parts []span) (spans []span, after int) {
	n := len(out)
	var whole strings.Builder
	for _, p := range parts {
		whole.WriteString(text[p.start:p.end])
		whole.WriteByte('\n')
	}
	if !isNoSecret(key, whole.String()) {
		for _, p := range parts {
			out = appendPieces(out, text, p, cat)
		}
	}
	if len(out) == n {
		return out, sep + 1
	}
	return out, parts[len(parts)-1].end
}

// appendPieces adds p without the placeholders in it. The signs a value starts
// with belong to it; those between two placeholders do not.
func appendPieces(out []span, text string, p span, cat Category) []span {
	if s, _, ok := nextPlaceholder(text[:p.end], p.start); !ok {
		return append(out, span{start: p.start, end: p.end, cat: cat, structured: true})
	} else if strings.IndexFunc(text[p.start:s], isWordRune) >= 0 {
		out = append(out, span{start: p.start, end: s, cat: cat, structured: true})
		p.start = s
	}
	return appendAround(out, text, p.start, p.end, cat)
}

// appendWholeValues adds the values that end where their format says, beside
// what appendAssignments takes.
func appendWholeValues(out []span, text string, f format) []span {
	for i := 0; i < len(text); i++ {
		if text[i] != ':' && text[i] != '=' {
			continue
		}
		sepEnd := i + 1
		if sepEnd < len(text) && (text[i] == ':' && text[sepEnd] == '=' || text[i] == '=' && text[sepEnd] == '>') {
			sepEnd++
		}
		// Most of these signs are code, and are left before a name is read.
		v := skipBlanks(text, sepEnd, len(text))
		below := v == len(text) || strings.IndexByte("\r\n|>#!&", text[v]) >= 0
		if !below && !f.has(formatYAML|formatIni) {
			b := i
			for b > 0 && (text[b-1] == ' ' || text[b-1] == '\t') {
				b--
			}
			if b == 0 || text[b-1] != ']' && (text[b-1] != '\n' || !f.has(formatJSON)) {
				continue
			}
		}
		var after int
		key, ok := keyBefore(text, i)
		if ok {
			ok = classifyKey(key) == keyStrong
		} else if key, ok = indexedName(text, i); ok && text[i] == '=' {
			out = appendLiteral(out, text, key, sepEnd, f)
			continue
		} else if key, ok = nameAbove(text, i); ok && text[i] == ':' && f.has(formatJSON) {
			out = appendLiteral(out, text, key, sepEnd, f)
			continue
		} else {
			continue
		}
		if !ok {
			continue
		}
		if out, after = valueBelow(out, text, key, i, sepEnd, f); after == i && (text[i] == ':' && f.has(formatYAML) || f.has(formatIni)) && opensEntry(text, i+1) {
			// The line is read only for the one name that opens it.
			if cat, ok := secretName(key); ok {
				out, after = settingValue(out, text, key, cat, i, sepEnd, f)
			}
		}
		i = max(i, after-1)
	}
	return out
}

// appendLiteral adds the quoted literal at i, the value of key.
func appendLiteral(out []span, text, key string, i int, f format) []span {
	cat, ok := secretName(key)
	if !ok {
		return out
	}
	if i = openingQuote(text, skipBlanks(text, i, len(text)), len(text)); i < 0 {
		return out
	}
	s, e, _, _ := literalAt(text, i, len(text), f)
	if !holdsSecret(key, text[s:e]) {
		return out
	}
	return append(out, span{start: s, end: e, cat: cat, structured: true})
}

// isArgument reports that val is the value of name in a list of arguments. One
// word with a digit in it is, wherever it stands. Several words are when next
// says that they come right after the name: further along they are a message
// or, as in String("token", "", "the token to use"), a help text.
func isArgument(name, val string, next bool) bool {
	if _, ok := secretName(name); !ok || name[0] == '$' {
		return false // "$TOKEN" is a use of it
	}
	if strings.ContainsAny(val, " \t") {
		return next && holdsSecret(name, val)
	}
	return strings.ContainsAny(val, "0123456789") && configValue(name, val)
}

// appendArguments adds the literals after a credential's name in a list of
// arguments, on one line. It starts at the commas, which are few.
func appendArguments(out []span, text string) []span {
	isQuote := func(c byte) bool { return c == '"' || c == '\'' || c == '`' }
	for i := 0; ; {
		n := strings.IndexByte(text[i:], ',')
		if n < 0 {
			return out
		}
		e := i + n - 1
		for e >= i && (text[e] == ' ' || text[e] == '\t') {
			e--
		}
		i += n + 1
		if e < 0 || !isQuote(text[e]) {
			continue
		}
		s := e
		for s > 0 && e-s <= maxKeyLen && isKeyByte(text[s-1]) {
			s--
		}
		if s == 0 || text[s-1] != text[e] || !isCredentialName(text[s:e]) {
			continue
		}
		out, i = appendAfterName(out, text, text[s:e], i)
	}
}

// maxArguments is how many literals after a name can be its value. A longer
// list on one line is a list of words.
const maxArguments = 4

// appendAfterName reads the arguments from i on, until the list or its line
// ends or another name starts.
func appendAfterName(out []span, text, name string, i int) (spans []span, after int) {
	seen := 0
	for next := true; i < len(text) && seen < maxArguments; i++ {
		switch c := text[i]; c {
		case ' ', '\t', ',':
			continue
		case '\n', ')', '}', ';', ':', '=':
			return out, i // with ':' or '=' the next literal has a name of its own
		case '"', '\'', '`':
			j := i + 1
			for j < len(text) && text[j] != c && text[j] != '\n' {
				if text[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(text) || text[j] == '\n' {
				return out, min(j, len(text)) // never closed
			}
			seen++
			val := text[i+1 : j]
			if isCredentialName(val) {
				return out, j + 1
			}
			if isArgument(name, val, next) {
				out = append(out, span{start: i + 1, end: j, cat: categoryForKey(name)})
			}
			i = j
		}
		next = false
	}
	return out, i
}

// scanWhole finds the values that end where their format says, and those that
// stand away from their name.
func scanWhole(text string, f format) []span {
	var out []span
	if strings.Contains(text, "://") {
		out = appendURLPasswords(out, text)
	}
	if strings.ContainsAny(text, ":=") {
		out = appendWholeValues(out, text, f)
	}
	out = appendStatements(out, text, f)
	if !f.has(formatXML | formatJSON | formatYAML) {
		out = appendArguments(out, text)
	}
	if strings.Contains(text, "</") {
		out = appendElements(out, text, true)
	}
	if f.has(formatXML) {
		out = appendMarkup(out, text, true)
	}
	return fold(out, text)
}

// valueLines are the lines of a YAML value from i on, where the value or its
// line starts: that line and those below it that are indented more than col,
// the name's column. In a plain scalar a comment is no part of it.
func valueLines(text string, i, col int, plain bool) (parts []span) {
	for first := true; i < len(text); first = false {
		le, next := lineAt(text, i)
		s := skipBlanks(text, i, le)
		if s < le && !first && s-i <= col {
			break
		}
		e := s + len(strings.TrimRight(text[s:le], " \t"))
		if plain {
			e = beforeComment(text, s, le)
		}
		if s < e {
			parts = append(parts, span{start: s, end: e})
		}
		if next == le {
			break
		}
		i = next
	}
	return parts
}

// beforeComment is the end of the plain scalar text[i:le].
func beforeComment(text string, i, le int) int {
	for j := i; j < le; j++ {
		if text[j] == '#' && (j == i || isSpaceByte(text[j-1])) {
			le = j
		}
	}
	return i + len(strings.TrimRight(text[i:le], " \t"))
}

// settingValue redacts the value at i, on the line of its name, of a setting
// in YAML or an ini file: up to the end of the line, and in YAML of the lines
// that continue it. An ini file has no comment there that all its readers
// know. One word is left to the rules for one, which take a word with a dot
// for code; there is none here. after is where reading goes on, or sep.
func settingValue(out []span, text, key string, cat Category, sep, i int, f format) (spans []span, after int) {
	le, _ := lineAt(text, i)
	i = skipBlanks(text, i, le)
	parts := []span{{start: i, end: i + len(strings.TrimRight(text[i:le], " \t"))}}
	tagged := false
	if f.has(formatYAML) {
		v := pastProperties(text, i, le)
		tagged, i = v > i, v
		if i == le || !startsScalar(text, i) {
			return out, sep
		}
		parts = valueLines(text, i, columnOf(text, sep, key), true)
	}
	if len(parts) == 0 {
		return out, sep
	}
	if val := text[parts[0].start:parts[0].end]; len(parts) == 1 && !tagged && !strings.ContainsAny(val, " \t") &&
		(isCodeName(val, true) || !dottedIdentRE.MatchString(val)) {
		return out, sep
	}
	return hideValue(out, text, key, cat, sep, parts)
}

// pastProperties is what follows a YAML value's tag and anchor.
func pastProperties(text string, i, e int) int {
	for i < e && (text[i] == '!' || text[i] == '&') {
		i = skipBlanks(text, skipWord(text, i, e), e)
	}
	return i
}

// startsScalar reports that a plain scalar starts at i, and not a quoted one, a
// block, an alias or a collection. A placeholder is a piece of a scalar.
func startsScalar(text string, i int) bool {
	_, _, ok := placeholderAt(text, i)
	return ok || strings.IndexByte("{[*|>\"'#", text[i]) < 0
}

// isCollection is the first line below a name when it opens a list or a
// mapping: those have values of their own. The name in a mapping has no
// ':', '=' or quotes in it, and blanks only in quotes.
func isCollection(line string) bool {
	if line == "-" || strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "? ") {
		return true
	}
	name, _, ok := strings.Cut(line+" ", ": ")
	if n := len(name); n > 1 && (name[0] == '"' || name[0] == '\'') && name[n-1] == name[0] {
		return ok && !strings.ContainsAny(name[1:n-1], "=:\"'")
	}
	return ok && !strings.ContainsAny(name, "=:\"' \t")
}

// valueBelow finds the value of the name before the colon or the equals sign
// at sep when nothing else is on its line: a YAML block (`password: |`), a
// YAML scalar or a quoted literal on the next line. after is where reading
// goes on.
func valueBelow(out []span, text, key string, sep, sepEnd int, f format) (spans []span, after int) {
	i := skipBlanks(text, sepEnd, len(text))
	if i < len(text) && strings.IndexByte("\r\n|>#!&", text[i]) < 0 {
		return out, sep // before the line's end is looked for: a line can hold many names
	}
	if i < len(text) && strings.IndexByte("#!&", text[i]) >= 0 && (!f.has(formatYAML) || !opensEntry(text, sep+1)) {
		return out, sep
	}
	le, next := lineAt(text, i)
	i = pastProperties(text, i, le)
	block := text[sep] == ':' && sepEnd == sep+1 && i > sepEnd && i < le && (text[i] == '|' || text[i] == '>')
	if block {
		if i = skipAny(text, i+1, le, "+-0123456789"); i < le && !isSpaceByte(text[i]) {
			return out, sep
		}
		i = skipBlanks(text, i, le)
	}
	if next == le || i < le && text[i] != '#' {
		return out, sep
	}
	cat, ok := secretName(key)
	if !ok || statementWords[wordBefore(text, sep, key)] {
		return out, sep
	}
	col := columnOf(text, sep, key)
	if block {
		if first := skipSpace(text, next); lineStart(text, first) < next || first-lineStart(text, first) <= col {
			return out, sep
		}
		return hideValue(out, text, key, cat, sep, valueLines(text, next, col, false))
	}
	// Empty lines may stand between the two, and in YAML comments.
	ls := next
	for {
		le, next = lineAt(text, ls)
		if i = skipBlanks(text, ls, le); i < le && (text[i] != '#' || !f.has(formatYAML)) {
			break
		}
		if next == le {
			return out, sep
		}
		ls = next
	}
	if f.has(formatYAML) && text[sep] == ':' {
		if i-ls <= col {
			return out, sep
		}
		i = pastProperties(text, i, le)
		if i < le && startsScalar(text, i) {
			if e := beforeComment(text, i, le); isCollection(text[i:e]) {
				return out, sep
			}
			return hideValue(out, text, key, cat, sep, valueLines(text, i, col, true))
		}
	}
	if i == le || text[i] != '"' && text[i] != '\'' {
		return out, sep
	}
	n := i + 1
	for n < le && text[n] != text[i] {
		if text[n] == '\\' {
			n++
		}
		n++
	}
	if n = skipBlanks(text, n+1, le); n < le && text[n] == ':' && (n+1 == le || isSpaceByte(text[n+1])) {
		return out, sep // a name of its own
	}
	s, e, _, _ := literalAt(text, i, len(text), f)
	if !holdsSecret(key, text[s:e]) {
		return out, sep
	}
	return append(out, span{start: s, end: e, cat: cat, structured: true}), e
}

func lineStart(text string, i int) int { return strings.LastIndexByte(text[:i], '\n') + 1 }

// indexedName is the name in d['password'] = or d["password"] =, for the '='
// at sep.
func indexedName(text string, sep int) (string, bool) {
	j := sep
	for j > 0 && (text[j-1] == ' ' || text[j-1] == '\t') {
		j--
	}
	if j == 0 || text[j-1] != ']' {
		return "", false
	}
	for j--; j > 0 && text[j-1] == ' '; {
		j--
	}
	end := j
	for j > 0 && end-j < maxTypeLen && strings.IndexByte("\"'\\", text[j-1]) >= 0 {
		j-- // more than one when the code is in a string of a shell's
	}
	if j == end {
		return "", false
	}
	key, ok := keyBefore(text, j)
	if ok {
		_, ok = secretName(key)
	}
	return key, ok
}

// nameAbove is the quoted name on the line before the one that starts with
// the colon at sep.
func nameAbove(text string, sep int) (string, bool) {
	j := sep
	for j > 0 && isSpaceByte(text[j-1]) {
		j--
	}
	if j == sep || j == 0 || text[j-1] != '"' {
		return "", false
	}
	return keyBefore(text, j)
}

// columnOf is the column of the name before sep.
func columnOf(text string, sep int, key string) int {
	at := strings.LastIndex(text[:sep], key)
	if at > 0 && (text[at-1] == '"' || text[at-1] == '\'') {
		at--
	}
	return at - strings.LastIndexByte(text[:at], '\n') - 1
}

// wordBefore is the word in front of the name before sep, on its line.
func wordBefore(text string, sep int, key string) string {
	at := strings.LastIndex(text[:sep], key)
	before := strings.TrimRight(text[max(0, at-maxTypeLen):at], " \t")
	return before[strings.LastIndexAny(before, " \t\n({,;")+1:]
}

func skipAny(text string, i, end int, chars string) int {
	for i < end && strings.IndexByte(chars, text[i]) >= 0 {
		i++
	}
	return i
}
