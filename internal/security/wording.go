package security

import "strings"

// Values whose place the format gives away from the name, on the lines below
// it, and values of several words. Both could also be text about a
// credential, so what they say decides.

// isPhrase reports that a value of several words holds a credential, where
// the format says all of it is one value. A label or a message does not: none
// of its words is a mix of letters and digits, but for the measures and the
// algorithms such text names. A passphrase of plain words reads the same way
// as a message, and stays.
func isPhrase(val string) bool {
	if !strings.ContainsAny(val, " \t") || isTemplate(val) {
		return false
	}
	short := 0
	for _, w := range strings.Fields(val) {
		w = strings.Trim(w, ".,;:!?()\"'`")
		if !hasLetterAndDigit(w) || isTechnical(w) {
			continue
		}
		if credentialLiteral(w) {
			return true
		}
		if len(w) >= 3 {
			short++
		}
	}
	return short > 1
}

// isTechnical is a word of prose with a digit in it: 8-character, 256bit,
// SHA-256, OAuth2, base64.
func isTechnical(w string) bool {
	w = strings.ToLower(w)
	if rest := strings.TrimLeft(w, "0123456789"); rest != w {
		return strings.HasPrefix(rest, "-") && isLetters(strings.ReplaceAll(rest, "-", "")) ||
			measures[strings.TrimSuffix(rest, "s")]
	}
	for _, name := range [...]string{"sha", "md5", "base64", "base32", "oauth", "utf", "x509", "x.509", "http", "ipv", "ed25519",
		"aes", "rsa", "pbkdf2", "argon2", "pkcs", "p256", "hs256", "rs256", "es256", "auth0", "k8s", "e2e", "bech32", "blake"} {
		if rest, ok := strings.CutPrefix(w, name); ok && len(rest) <= 6 && !isLettersOnly(rest) {
			return true
		}
	}
	return false
}

// isLettersOnly is one or more letters.
func isLettersOnly(s string) bool { return s != "" && isLetters(s) }

var measures = wordSet("bit", "byte", "char", "character", "day", "hour", "hr", "minute", "min", "second", "sec", "ms",
	"kb", "mb", "gb", "kib", "mib", "gib", "k", "m", "g", "h", "d", "th", "st", "nd", "rd", "x")

// valueBelow finds the value of the name before the colon or the equals sign
// at sep when nothing else is on its line: a YAML block (`password: |`), a
// YAML scalar or a quoted literal on the next line. after is where reading
// goes on.
func valueBelow(out []span, text, key string, sep, sepEnd int, f format) (spans []span, after int) {
	i := skipBlanks(text, sepEnd, len(text))
	if i < len(text) && strings.IndexByte("\r\n|>", text[i]) < 0 {
		return out, sep // before the line's end is looked for: a line can hold many names
	}
	le, next := lineAt(text, i)
	block := text[sep] == ':' && sepEnd == sep+1 && i > sepEnd && i < le
	if block {
		if i = skipAny(text, i+1, le, "+-0123456789"); i < le && !isSpaceByte(text[i]) {
			return out, sep
		}
		i = skipBlanks(text, i, le)
	}
	if next == le || i < le && !(block && text[i] == '#') {
		return out, sep
	}
	cat, ok := secretName(key)
	if !ok || statementWords[wordBefore(text, sep, key)] {
		return out, sep
	}
	if block {
		return blockBelow(out, text, key, cat, sep, next, f)
	}
	// Empty lines may stand between the two, and in YAML comments.
	ls := next
	for {
		le, next = lineAt(text, ls)
		if i = skipBlanks(text, ls, le); i < le && !(text[i] == '#' && f.has(formatYAML)) {
			break
		}
		if next == le {
			return out, sep
		}
		ls = next
	}
	if text[i] != '"' && text[i] != '\'' {
		if !f.has(formatYAML) || text[sep] != ':' || i-ls <= columnOf(text, sep, key) {
			return out, sep
		}
		e := trimComment(text, i, le, "#")
		val := text[i:e]
		if val == "" || strings.IndexByte("-?{[&*!|>%@`$#", val[0]) >= 0 || strings.Contains(val, ": ") || val[len(val)-1] == ':' ||
			!holdsCredential(key, val) || !isPhrase(val) && !plausibleValue(key, val, false, true, "") {
			return out, sep
		}
		return append(out, span{start: i, end: e, cat: cat, structured: true}), e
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
	if !holdsCredential(key, text[s:e]) {
		return out, sep // a label
	}
	return append(out, span{start: s, end: e, cat: cat, structured: true}), e
}

// blockBelow redacts the block scalar that starts at ls and belongs to key.
// Its lines are one value: when any of it is a credential, all but references
// go. In a file of another format it takes a word that looks like one.
func blockBelow(out []span, text, key string, cat Category, sep, ls int, f format) (spans []span, after int) {
	col := columnOf(text, sep, key)
	var lines []span
	words := 0 // lines of more than one word
	secret, assigned := false, false
	for ls < len(text) {
		le, next := lineAt(text, ls)
		i := skipBlanks(text, ls, le)
		if i < le {
			if i-ls <= col {
				break
			}
			e := i + len(strings.TrimRight(text[i:le], " \t"))
			val := text[i:e]
			switch {
			case hasPlaceholder(val), isWhollyReference(val), isTemplate(val):
			case isEntry(val, strings.HasSuffix(lowerLast(key), "s")):
				assigned = true // a list of its own, read as assignments
			default:
				lines = append(lines, span{start: i, end: e, cat: cat, structured: true})
				if strings.ContainsAny(val, " \t") {
					words++
					secret = secret || isPhrase(val)
				} else if f.has(formatYAML) {
					secret = secret || words == 0 && configValue(key, val)
				} else {
					secret = secret || credentialLiteral(val)
				}
			}
		}
		if next == le {
			break
		}
		ls = next
	}
	if words > 0 && !f.has(formatYAML|formatUnknown) {
		return out, sep
	}
	if words > 0 && secret {
		// One word on a line among lines of text says little by itself.
		secret = false
		for _, l := range lines {
			val := text[l.start:l.end]
			secret = secret || isPhrase(val) || credentialLiteral(val) && hasLetterAndDigit(val)
		}
	}
	if !secret || assigned || len(lines) == 0 {
		return out, sep
	}
	return append(out, lines...), lines[len(lines)-1].end
}

func lowerLast(key string) string {
	_, last := edgeWords(key)
	return last
}

// isEntry is a line that is a setting of its own: `name: value`, a bracket, and
// under a name for several (`secrets: |`) NAME=value, which in a password's
// block is a password with a '=' in it.
func isEntry(line string, several bool) bool {
	line = strings.TrimLeft(line, "\"'- ")
	n := skipName(line, 0, len(line))
	if n == 0 || n >= len(line) {
		return n == 0 && line != "" && strings.IndexByte("{}[]#", line[0]) >= 0
	}
	if line[n] == ':' {
		return n+1 == len(line) || line[n+1] == ' '
	}
	return several && line[n] == '=' && strings.Trim(line[n:], "=") != ""
}

// holdsCredential holds a value to configValue, and one of several words to
// isPhrase.
func holdsCredential(key, val string) bool {
	return configValue(key, val) && (!strings.ContainsAny(val, " \t") || isPhrase(val))
}

// restOfSetting is where the value at vs ends when it is several words that
// the format says are one: the rest of the line in YAML and in ini files. It
// is vs when they are not, or are a message.
func restOfSetting(text string, vs int, f format) int {
	le, _ := lineAt(text, vs)
	marks := "#"
	if f.has(formatIni) {
		marks = "#;"
	}
	e := trimComment(text, vs, le, marks)
	val := text[vs:e]
	if val == "" || strings.IndexByte("{[&*!|>%@`\"'", val[0]) >= 0 || !isPhrase(val) {
		return vs
	}
	return e
}

// restOfLine is where the value of an ini setting ends whose first word, up
// to end, is taken as a credential: at the end of its line, unless a comment or
// another setting follows (`conninfo` strings, options on one line).
func restOfLine(text string, end int) int {
	le, _ := lineAt(text, end)
	e := trimComment(text, end, le, "#;")
	if rest := text[end:e]; strings.IndexByte(rest, '=') >= 0 || hasPlaceholder(rest) || strings.IndexFunc(rest, isWordRune) < 0 ||
		end < e && !isSpaceByte(text[end]) {
		return end
	}
	return e
}

// trimComment is the end of text[i:le] without its trailing blanks and a
// comment, which one of marks opens after a blank.
func trimComment(text string, i, le int, marks string) int {
	for j := i; j < le; j++ {
		if strings.IndexByte(marks, text[j]) >= 0 && (j == i || isSpaceByte(text[j-1])) {
			le = j
		}
	}
	return i + len(strings.TrimRight(text[i:le], " \t"))
}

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
