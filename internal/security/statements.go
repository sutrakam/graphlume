package security

import "strings"

// appendURLPasswords finds the password in "scheme://user:password@host".
// Only the password is taken: scheme, user and host are architecture, and
// letting an agent see architecture is the entire point of the index.
//
// A password should have its '/' and '@' percent-encoded and often does not,
// so the '@' that ends it is looked for rather than assumed to be the first.
// Each URL is read no further than the next one, which keeps this linear.
func appendURLPasswords(out []span, text string) []span {
	for base := 0; ; {
		p := strings.Index(text[base:], "://")
		if p < 0 {
			return out
		}
		base += p + len("://")
		vs := base
		if isIPv6(text[vs:min(len(text), vs+maxTypeLen)]) {
			continue
		}
		for vs < len(text) && strings.IndexByte(":@/\"'", text[vs]) < 0 && !isSpaceByte(text[vs]) {
			vs++
		}
		if vs == len(text) || text[vs] != ':' {
			continue
		}
		vs++
		end := vs
		for end < len(text) && text[end] != '"' && text[end] != '\'' && !isSpaceByte(text[end]) && !strings.HasPrefix(text[end:], "://") {
			end++
		}
		if ve := urlPasswordEnd(text, vs, end); ve > vs && acceptStandalone(text[vs:ve]) {
			out = append(out, span{start: vs, end: ve, cat: CategoryConnectionString, specific: true})
			base = ve
		}
	}
}

// urlPasswordEnd is the '@' that ends the password at vs, in a URL that is
// over at end, or vs when what is there is a port.
func urlPasswordEnd(text string, vs, end int) int {
	authority := vs + len(untilAny(text[vs:end], "/?#"))
	first := text[vs:authority]
	ve := strings.LastIndexByte(first, '@')
	if ve < 0 && isPort(first) {
		return vs
	}
	if ve < 0 {
		// The password holds a '/', '?' or '#'. Code and markup around the
		// URL is not part of it.
		end = vs + len(untilAny(text[vs:end], "<>`\\"))
	}
	// An '@' past the first '/' belongs to the path (an npm scope, a version)
	// when a host stands between the two: a name with a dot or a port. A bare
	// word could as well be more of the password, and goes with it.
	for i := authority; i+1 < end; i++ {
		if text[i] != '@' || !isWordByte(text[i+1]) && strings.IndexByte("[]${%", text[i+1]) < 0 {
			continue
		}
		if ve < 0 {
			ve = i - vs
			continue
		}
		host := untilAny(text[vs+ve+1:i], "/?#")
		if strings.IndexAny(host, ".:$%{[") >= 0 || text[i-1] == '/' || isVersion(text[i+1:end]) ||
			strings.IndexAny(text[vs+ve+1:i], "?#") >= 0 || host == "localhost" {
			break
		}
		ve = i - vs
	}
	if ve <= 0 {
		return vs
	}
	return vs + ve
}

// isIPv6 is an address in brackets, whose colons separate no user name.
func isIPv6(s string) bool {
	return s != "" && s[0] == '[' && strings.HasPrefix(strings.TrimLeft(s[1:], "0123456789abcdefABCDEF:.%"), "]")
}

func untilAny(s, chars string) string {
	if n := strings.IndexAny(s, chars); n >= 0 {
		return s[:n]
	}
	return s
}

// isPort is what stands after a host's colon: digits, a reference to them, or
// a name for them in a description.
func isPort(s string) bool {
	return s == "" || allDigits(s) || strings.IndexByte("$%{<*:", s[0]) >= 0 || strings.EqualFold(s, "port") ||
		strings.HasSuffix(s, ",") || allDigits(untilAny(s, ",)]}"))
}

func isVersion(s string) bool {
	s = s[:min(len(s), maxKeyLen)]
	if host := untilAny(s, ":/?#"); strings.Count(host, ".") == 3 && allDigits(strings.ReplaceAll(host, ".", "")) {
		return false // an IPv4 address
	}
	s = strings.TrimPrefix(s, "v")
	return s != "" && s[0] >= '0' && s[0] <= '9' || strings.HasPrefix(s, "latest") || strings.HasPrefix(s, "sha")
}

// appendStatements finds the password an SQL statement sets, wherever the
// statement stands: a script, a string in code, a console's output.
//
//	CREATE USER bob WITH PASSWORD 'x'
//	ALTER USER bob IDENTIFIED WITH plugin BY 'x' REPLACE 'y'
//	SET PASSWORD FOR bob = 'x'
func appendStatements(out []span, text string, f format) []span {
	for base := 0; base < len(text); {
		i := nextStatementWord(text, base)
		if i < 0 {
			return out
		}
		e := skipName(text, i, len(text))
		base = e
		if i > 0 && isKeyByte(text[i-1]) {
			continue
		}
		vs := -1
		switch strings.ToLower(text[i:e]) {
		case "password":
			if vs = assignedPassword(text, i, e); vs < 0 && setsPassword(text, i, f) {
				if vs = skipSpace(text, e); vs == e {
					continue
				}
			}
		case "identified":
			vs = identifiedBy(text, e)
			if vs >= 0 && !f.has(formatSQL) && !inStatement(text, i) &&
				(text[i:e] != "IDENTIFIED" || openingQuote(text, vs, len(text)) < 0) {
				continue // "the column identified by 'name'"
			}
		}
		if vs < 0 {
			continue
		}
		s, ve, next, quoted := literalAt(text, vs, len(text), f)
		if !quoted && strings.EqualFold(text[i:e], "password") {
			continue
		}
		if s, ve = statementValue(text, s, ve, quoted, f); s < ve {
			out = append(out, span{start: s, end: ve, cat: CategoryPassword, structured: true})
		}
		base = max(base, next)
		if r := skipSpace(text, next); hasWord(text, r, "replace") {
			s, ve, next, quoted = literalAt(text, skipSpace(text, r+len("replace")), len(text), f)
			if s, ve = statementValue(text, s, ve, quoted, f); quoted && s < ve {
				out = append(out, span{start: s, end: ve, cat: CategoryPassword, structured: true})
				base = max(base, next)
			}
		}
	}
	return out
}

// nextStatementWord is the next place "password" or "identified" starts, in
// any case.
func nextStatementWord(text string, from int) int {
	for i := from; i+len("password") <= len(text); i++ {
		switch text[i] {
		case 'p', 'P':
			if text[i+1]|0x20 == 'a' && strings.EqualFold(text[i:i+len("password")], "password") {
				return i
			}
		case 'i', 'I':
			if text[i+1]|0x20 == 'd' && i+len("identified") <= len(text) && strings.EqualFold(text[i:i+len("identified")], "identified") {
				return i
			}
		}
	}
	return -1
}

// inStatement reports that the text before i, on its line or a few above, opens
// a statement about users.
func inStatement(text string, i int) bool {
	before := text[max(0, i-maxStatementLen):i]
	return (containsFold(before, "create ") || containsFold(before, "alter ") || containsFold(before, "grant ")) &&
		(containsFold(before, " user ") || containsFold(before, " role ") || containsFold(before, " to "))
}

// setsPassword reports that the word PASSWORD at i is a role's option. In an
// SQL file a literal after it says so. Elsewhere it takes the words in front
// of it: "log in with password 'x'" is prose, and WITH PASSWORD is not.
func setsPassword(text string, i int, f format) bool {
	from := max(0, i-maxStatementLen)
	line := text[from:i]
	if n := strings.LastIndexByte(line, '\n'); n >= 0 {
		line = line[n+1:]
	}
	if f.has(formatSQL) {
		return !strings.Contains(line, "--")
	}
	before := strings.TrimRight(text[from:i], " \t\r\n")
	word := before[strings.LastIndexAny(before, " \t\r\n\"'`(")+1:]
	switch strings.ToLower(word) {
	case "encrypted", "unencrypted":
		return true
	case "with":
		if word == "WITH" && text[i] == 'P' {
			return true
		}
	}
	return (containsFold(line, "create ") || containsFold(line, "alter ")) &&
		(containsFold(line, " user ") || containsFold(line, " role "))
}

// maxStatementLen bounds the text read around a statement's word.
const maxStatementLen = 256

// assignedPassword is where the value starts in SET PASSWORD FOR bob = 'x',
// with the function it may be wrapped in, or -1.
func assignedPassword(text string, i, e int) int {
	before := strings.TrimRight(text[max(0, i-16):i], " \t")
	if len(before) < 3 || !strings.EqualFold(before[len(before)-3:], "set") {
		return -1
	}
	le, _ := lineAt(text[:min(len(text), e+maxStatementLen)], e)
	eq := strings.IndexByte(text[e:le], '=')
	if eq < 0 || !hasWord(text, skipBlanks(text, e, le), "for") && strings.TrimSpace(text[e:e+eq]) != "" {
		return -1
	}
	vs := skipBlanks(text, e+eq+1, le)
	if hasWord(text, vs, "password") {
		if vs = skipBlanks(text, vs+len("password"), le); vs < le && text[vs] == '(' {
			vs = skipBlanks(text, vs+1, le)
		}
	}
	return vs
}

// identifiedBy is where the value starts after IDENTIFIED: past the plugin's
// name, BY, AS or USING, and what may stand before a literal. -1 is a
// statement with no value, or no statement.
func identifiedBy(text string, i int) int {
	value := false
	for range 6 {
		j := skipSpace(text, i)
		if j == i && (j >= len(text) || text[j] != '(') || j >= len(text) {
			return -1
		}
		i = j
		switch c := text[i]; {
		case value && c == '(':
			i++
			if skipSpace(text, i) == i {
				return i
			}
			continue
		case value && !hasWord(text, i, "password") && !hasWord(text, i, "values"):
			if hasWord(text, i, "random") {
				return -1
			}
			return i
		case !value && openingQuote(text, i, len(text)) >= 0:
			_, _, next, _ := literalAt(text, i, min(len(text), i+maxStatementLen), formatUnknown)
			i = next
			continue
		}
		e := skipName(text, i, len(text))
		if e == i {
			return -1
		}
		switch strings.ToLower(text[i:e]) {
		case "by", "as", "using":
			value = true
		case "with", "via", "password", "values":
		default:
			if value {
				return i
			}
		}
		i = e
	}
	return -1
}

// statementValue is the part of the literal text[s:e] that is a password, or
// nothing: code that puts one in, a parameter, or a grammar's word for one.
func statementValue(text string, s, e int, quoted bool, f format) (int, int) {
	val := text[s:e]
	if !quoted {
		val = strings.TrimRight(untilAny(val, ";\"'`"), ",)]}\\")
		if !configValue("password", val) || !plausibleValue("password", val, false, true, "") ||
			!hasLetterAndDigit(val) && !(f.has(formatSQL) && isLetters(val) && s+len(val) < len(text) && text[s+len(val)] == ';') {
			return s, s
		}
		return s, s + len(val)
	}
	if !configValue("password", val) || isInserted(val) || grammarWords[strings.ToLower(val)] {
		return s, s
	}
	return s, e
}

var grammarWords = wordSet("auth_string", "authentication_string", "hash_string", "auth_token", "new_password", "old_password",
	"current_auth_string", "user_password", "as shown")

// isInserted is a literal that code fills in: '" + pw + "', '{password}',
// '#{password}', '&pw', ':pw', '%s'.
func isInserted(val string) bool {
	switch val[0] {
	case '{', '#':
		return val[len(val)-1] == '}' && strings.IndexByte(val, '{') >= 0
	case '&', ':', '%', '@':
		name := strings.Trim(val[1:], "&%:@()[]")
		return name == "" || skipName(name, 0, len(name)) == len(name) && !hasLetterAndDigit(name)
	}
	// The string ends, and starts again after an operator.
	in := strings.TrimLeft(val, "\\")
	if in == "" || strings.IndexByte("\"'`", in[0]) < 0 {
		return false
	}
	in = strings.TrimLeft(in[1:], " \t")
	return in == "" || strings.IndexByte("+.,|&", in[0]) >= 0
}

// hasWord reports the word at i, in any case.
func hasWord(text string, i int, word string) bool {
	return len(text)-i >= len(word) && strings.EqualFold(text[i:i+len(word)], word) &&
		(i+len(word) == len(text) || !isKeyByte(text[i+len(word)]))
}

func skipSpace(text string, i int) int {
	for i < len(text) && isSpaceByte(text[i]) {
		i++
	}
	return i
}
