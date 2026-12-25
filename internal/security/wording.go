package security

import (
	"slices"
	"strings"
)

// Values whose place the format gives away from the name, on the lines below
// it, and values of several words. Both could also be text about a
// credential. What cannot be told from a credential is hidden: a rule here
// that leaves something visible says what it has to be, not what it lacks
// (TestRedactAroundWhatItKeeps has the closest credential to each).

// isPhrase reports that a value of several words is a credential, where the
// format says all of it is one value: any but a reference, settings of their
// own and a label.
func isPhrase(val string) bool {
	return strings.ContainsAny(val, " \t") && !isTemplate(val) && !isSettings(val) && !isLabelText(val)
}

// isLabelText is prose about a credential: "Enter your password", "Must be 8
// to 12 characters". All of it is words, numbers and terms such text uses,
// and one in three is a common word of prose or a word for a credential,
// which a passphrase of random words does not have.
func isLabelText(val string) bool {
	val = withoutPlaceholders(val)
	common, words := 0, 0
	for _, w := range strings.FieldsFunc(val, func(r rune) bool { return r < 0x80 && (isSpaceByte(byte(r)) || strings.ContainsRune("/,;", r)) }) {
		w = strings.ToLower(strings.Trim(w, ".:!?()\"'`*…"))
		if w == "" || allDigits(w) && len(w) <= 3 || isTechnical(w) || strings.Trim(w, "-—–&+=") == "" {
			continue
		}
		if strings.IndexFunc(w, func(r rune) bool {
			return r < 0x80 && !isWordByte(byte(r)) && r != '-' && r != '\'' || r >= '0' && r <= '9' || r == '_'
		}) >= 0 {
			return false
		}
		if words++; proseWords[w] || strings.HasSuffix(w, "'t") {
			common++
		}
	}
	return common > 0 && 3*common >= words
}

// withoutPlaceholders is val with a blank for each placeholder.
func withoutPlaceholders(val string) string {
	var b strings.Builder
	for from := 0; ; {
		s, e, ok := nextPlaceholder(val, from)
		if !ok {
			if from == 0 {
				return val
			}
			b.WriteString(val[from:])
			return b.String()
		}
		b.WriteString(val[from:s])
		b.WriteByte(' ')
		from = e
	}
}

var proseWords = wordSet(strings.Fields(`
	a an the this that these those your my our their its it you we they i he she user users
	is are was were be been being has have had do does did done can could may might must shall should will would
	not no and or but if else when where which who whose what how why then than so as at by for from in into of off on
	out over to too under until up via with without within after before between during per about again all any both
	each either every few more most only other same some such one two first last new old
	please enter type choose select set use used using click confirm change reset forgot show hide need needs needed get
	required optional invalid missing wrong incorrect expired valid empty default generated stored loaded read
	password passwords passwd passphrase passcode secret secrets token tokens key keys credential credentials
	login signin account auth authentication authorization access bearer api client characters character
	passwort kennwort mot passe mots contraseña clave senha parola wachtwoord hasło lösenord adgangskode salasana
	de du des le la les el los las der die das den dem il lo un une una ein eine einen het een et y e und ou o oder
	votre tu su ihr ihre dein deine seu sua uw je jouw per para pour por für von voor van en
`)...)

// holdsMixedWord reports a word of val that looks like a credential.
func holdsMixedWord(val string) bool {
	for _, w := range strings.Fields(val) {
		w = strings.Trim(w, ".,;:!?()\"'`")
		if hasLetterAndDigit(w) && credentialLiteral(w) && !isTechnical(strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// isTechnical is a term of prose with a digit in it: 8-character, 256bit,
// SHA-256, OAuth2, base64. The word is all of the term, in lower case.
func isTechnical(w string) bool {
	if rest := strings.TrimLeft(w, "0123456789"); rest != w {
		return measures[strings.TrimSuffix(strings.TrimPrefix(rest, "-"), "s")]
	}
	for _, name := range [...]string{"sha", "md", "base", "oauth", "utf", "x", "http", "ipv", "ed", "aes", "rsa", "pbkdf", "argon",
		"pkcs", "p", "hs", "rs", "es", "auth", "v", "tls"} {
		if rest, ok := strings.CutPrefix(w, name); ok && rest != "" && len(rest) <= 5 && strings.Trim(rest, "0123456789-.") == "" {
			return true
		}
	}
	return false
}

var measures = wordSet("bit", "byte", "char", "character", "digit", "letter", "day", "hour", "hr", "minute", "min", "second", "sec",
	"ms", "kb", "mb", "gb", "kib", "mib", "gib", "h", "d", "th", "st", "nd", "rd")

// isSettings is several settings in one value ("host=x port=1 password=y").
// Those with a credential's name are read by themselves, so the others have to
// be ones that describe a connection.
func isSettings(val string) bool {
	for _, w := range strings.Fields(val) {
		name, _, ok := strings.Cut(w, "=")
		if !ok || !isPlainSetting(name) && classifyKey(name) != keyStrong {
			return false
		}
	}
	return true
}

// isPlainSetting is the name of a setting that is no credential though it
// stands among some.
func isPlainSetting(name string) bool {
	return plainSettings[strings.ToLower(strings.Trim(name, "\"' "))]
}

var plainSettings = wordSet("host", "hostaddr", "hostname", "server", "port", "user", "username", "dbname", "database", "db", "schema",
	"sslmode", "ssl", "region", "type", "id", "src", "source", "name", "url", "endpoint", "account", "email", "project", "project_id",
	"client_email", "client_id", "auth_uri", "token_uri", "scope", "scopes", "timeout", "connect_timeout", "application_name", "driver",
	"output", "profile", "role_arn", "protocol", "charset", "kind", "version")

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
		e := trimComment(text, i, le, f)
		if i = pastProperties(text, i, e); i < e && (text[i] == '"' || text[i] == '\'') {
			i++ // after a tag: !!str "x"
			e = max(i, i+len(strings.TrimRight(text[i:e], "\"'")))
		}
		val := text[i:e]
		if val == "" || isStructure(val) || !holdsCredential(key, val) || dottedIdentRE.MatchString(val) && !hasLetterAndDigit(val) {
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

// pastProperties is what follows a YAML value's tag and anchor.
func pastProperties(text string, i, e int) int {
	for i < e && (text[i] == '!' || text[i] == '&') {
		i = skipBlanks(text, skipWord(text, i, e), e)
	}
	return i
}

// isStructure is a line of YAML that is no scalar: an entry of a list or a
// mapping, a collection or an alias.
func isStructure(val string) bool {
	if val == "-" || strings.HasPrefix(val, "- ") || strings.HasPrefix(val, "? ") || val[len(val)-1] == ':' {
		return true
	}
	if strings.IndexByte("{[", val[0]) >= 0 || val[0] == '*' && skipName(val, 1, len(val)) == len(val) {
		return true
	}
	return strings.Contains(val, ": ")
}

// blockBelow redacts the block scalar that starts at ls and belongs to key.
// Lines that are settings of their own give up their values. The others are
// one value, whatever its lines are: all of them go, unless together they are a
// label. Then a line that is a credential by itself still goes.
func blockBelow(out []span, text, key string, cat Category, sep, ls int, f format) (spans []span, after int) {
	col := columnOf(text, sep, key)
	_, last := edgeWords(key)
	several := strings.HasSuffix(last, "s") // `secrets: |` holds a list of them
	var lines, values []span
	var whole strings.Builder
	for ls < len(text) {
		le, next := lineAt(text, ls)
		if i := skipBlanks(text, ls, le); i < le {
			if i-ls <= col {
				break
			}
			e := i + len(strings.TrimRight(text[i:le], " \t"))
			val := text[i:e]
			if vs, ok := entryValue(val); several && ok {
				v := span{start: i + vs, end: e, cat: cat, structured: true}
				if !hasPlaceholder(val) {
					values = appendEntryValue(values, text, v, key, val)
				} else if holdsMixedWord(withoutPlaceholders(val[vs:])) {
					values = appendAround(values, text, v.start, v.end, cat)
				}
			} else if hasPlaceholder(val) {
				if holdsMixedWord(withoutPlaceholders(val)) {
					values = appendAround(values, text, i, e, cat) // what an earlier pass left
				}
			} else if !isTemplate(val) && !isWhollyReference(val) && strings.Trim(val, "{}[](),") != "" {
				lines = append(lines, span{start: i, end: e, cat: cat, structured: true})
				if whole.Len() > 0 {
					whole.WriteByte(' ')
				}
				whole.WriteString(val)
			}
		}
		if next == le {
			break
		}
		ls = next
	}
	all := holdsCredential(key, whole.String())
	label := isLabelText(whole.String())
	for _, l := range lines {
		// A line that is no credential, such as an address, does not keep the
		// others visible.
		if val := text[l.start:l.end]; all || holdsCredential(key, val) && (!label || holdsMixedWord(val)) {
			values = append(values, l)
		}
	}
	if len(values) == 0 {
		return out, sep
	}
	slices.SortFunc(values, func(a, b span) int { return a.start - b.start })
	return append(out, values...), values[len(values)-1].end
}

// entryValue is where the value of a line starts that is a setting under a
// name for several credentials: NAME=value or NAME: value. A name that looks
// like a credential is one, with a '=' or ':' in it. A section's header and a
// comment are entries with no value.
func entryValue(line string) (at int, ok bool) {
	if line[0] == '[' && line[len(line)-1] == ']' && isLetters(strings.Trim(line, "[] ")) ||
		strings.HasPrefix(line, "# ") && isLabelText(line[2:]) {
		return len(line), true
	}
	i := skipAny(line, 0, len(line), "\"'")
	n := skipName(line, i, len(line))
	name := line[i:n]
	n = skipAny(line, n, len(line), "\"'")
	at = skipBlanks(line, n, len(line))
	if name == "" || at >= len(line) || line[at] != '=' && line[at] != ':' || looksEncoded(name) ||
		hasLetterAndDigit(name) && credentialLiteral(name) {
		return 0, false
	}
	if line[at] == ':' && at+1 < len(line) && line[at+1] != ' ' || strings.Trim(line[at:], "=") == "" {
		return 0, false
	}
	return skipBlanks(line, at+1, len(line)), true
}

// appendEntryValue adds the value v of the setting line, unless its name says
// that it is no credential.
func appendEntryValue(out []span, text string, v span, key, line string) []span {
	name := line[:skipName(line, skipAny(line, 0, len(line), "\"'"), len(line))]
	for v.end > v.start && strings.IndexByte("\"',", text[v.end-1]) >= 0 {
		v.end--
	}
	v.start = skipAny(text, v.start, v.end, "\"'")
	if v.start >= v.end || isPlainSetting(name) || !holdsCredential(key, text[v.start:v.end]) {
		return out
	}
	return append(out, v)
}

// holdsCredential holds a value to configValue, and one of several words to
// isPhrase.
func holdsCredential(key, val string) bool {
	return configValue(key, val) && (!strings.ContainsAny(val, " \t") || isPhrase(val))
}

// restOfSetting is the value that starts at vs when it is several words that
// the format says are one: the rest of the line, in YAML and in ini files. It
// is empty when they are not, or are a label.
func restOfSetting(text string, vs int, f format) (start, end int) {
	le, _ := lineAt(text, vs)
	e := trimComment(text, vs, le, f)
	if f.has(formatYAML) {
		if vs = pastProperties(text, vs, e); vs < e && strings.IndexByte("{[*|>\"'", text[vs]) >= 0 {
			return vs, vs // a collection, an alias, a block or a quoted scalar
		}
	}
	if vs >= e || !isPhrase(text[vs:e]) {
		return vs, vs
	}
	return vs, e
}

// restOfLine is where the value of an ini setting ends whose first word, up
// to end, is taken as a credential: at the end of its line or its comment.
func restOfLine(text string, end int) int {
	le, _ := lineAt(text, end)
	return max(end, trimComment(text, end, le, formatIni))
}

// trimComment is the end of text[i:le] without its trailing blanks and a
// comment. In YAML a '#' after a blank opens one. In an ini file, where some
// readers have no comments on a value's line, a blank must follow it too.
func trimComment(text string, i, le int, f format) int {
	ini := f.has(formatIni)
	for j := i; j < le; j++ {
		c := text[j]
		if c != '#' && !(ini && c == ';') || j > i && !isSpaceByte(text[j-1]) {
			continue
		}
		if !ini || j+1 == le || isSpaceByte(text[j+1]) {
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
