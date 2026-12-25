package security

import "strings"

// Credentials in forms that have no '=' or ':' next to the name: a header's
// scheme and token, a flag and its argument, a line that is a name and a
// value. Each function is a single forward pass over the text.

// appendAuthorization finds the credential of an Authorization header
// whatever carries the header: a request file, a curl line, a map literal.
// The vendor table's bearer pattern already covers sixteen characters and
// more anywhere; beside the header's name a shorter one is a credential too.
func appendAuthorization(out []span, text string, f format) []span {
	const name = "authorization"
	if !containsAny(text, "uthorization", "UTHORIZATION") {
		return out
	}
	for i := 0; i+len(name) < len(text); i++ {
		if lowerASCII(text[i]) != 'a' || !strings.EqualFold(text[i:i+len(name)], name) {
			continue
		}
		around := i - 1 // the quote around the header, if there is one
		i += len(name)
		le, _ := lineAt(text[:min(len(text), i+maxHeaderLen)], i)
		j := i
		for j < le && strings.IndexByte("\"'`\\] \t", text[j]) >= 0 {
			j++
		}
		switch {
		case j < le && (text[j] == ':' || text[j] == '=' || text[j] == ','):
			if j > i {
				around = -1 // only around the name
			}
			j++
			if j < le && text[j] == '>' {
				j++
			}
		case j > i && j < le && (text[j-1] == '"' || text[j-1] == '\''):
			// `proxy_set_header Authorization "Basic ..."`
		default:
			continue
		}
		for j < le && strings.IndexByte("\"'`\\ \t", text[j]) >= 0 {
			j++
		}
		if strings.IndexByte("\"'`", text[j-1]) >= 0 {
			around = j - 1
		}
		word := j
		for j < le && (isWordByte(text[j]) || text[j] == '-') {
			j++
		}
		vs := word
		if isAuthScheme(text[word:j]) {
			if vs = skipBlanks(text, j, le); vs == j {
				continue
			}
		} else if !f.has(formatHTTP) {
			continue
		}
		ve := vs
		if f.has(formatHTTP) {
			ve = trimmedLine(text, vs, len(text)) // "Basic user password"
		} else {
			// Neither scheme's credential has a blank in it.
			ve = headerEnd(text, around, vs, skipWord(text, vs, len(text)), f)
		}
		val := text[vs:ve]
		if isHeaderValue(val, f) || isHeaderValue(firstToken(val), f) {
			out = append(out, span{start: vs, end: ve, cat: CategoryToken, structured: true})
		}
		i = max(i, ve-1)
	}
	return out
}

// headerEnd is where a header's value from vs ends, no later than end: at the
// quote that closes the one at around, or at the blank.
func headerEnd(text string, around, vs, end int, f format) int {
	if around >= 0 && strings.IndexByte("\"'`", text[around]) >= 0 {
		if at, closed := closingQuote(text, around, len(text), f); closed && at >= vs && at < end {
			end = at
		}
	}
	return vs + len(strings.TrimRight(text[vs:end], "\"'`\\,;)}]>"))
}

// backslashes counts those right before i.
func backslashes(text string, i int) int {
	return i - len(strings.TrimRight(text[:i], `\`))
}

func isHeaderValue(val string, f format) bool {
	ok := len(val) >= 6 && hasLetterAndDigit(val)
	if f.has(formatHTTP | formatShell) {
		ok = len(val) >= minValueLen && !isMarker(val) && !nonSecretWords[strings.ToLower(val)]
	}
	return ok && acceptStandalone(val)
}

// maxHeaderLen bounds how far after a header's or a flag's name its value may
// begin, so a minified line full of them costs a bounded amount for each. The
// value itself is read to its end.
const maxHeaderLen = 4096

func isAuthScheme(w string) bool {
	switch strings.ToLower(w) {
	case "bearer", "basic", "token", "apikey", "api-key":
		return true
	}
	return false
}

// appendFlags finds a credential given as the argument after its flag:
// `--password hunter2`. `--password=hunter2` is an assignment.
func appendFlags(out []span, text string, f format) []span {
	var open quotes
	ls := 0
	for base := 0; ; {
		p := strings.Index(text[base:], "--")
		if p < 0 {
			return out
		}
		if n := strings.LastIndexByte(text[base:base+p], '\n'); n >= 0 {
			ls = base + n + 1
		}
		p += base
		base = p + 2
		if p > 0 && !isSpaceByte(text[p-1]) && strings.IndexByte("\"'`=([", text[p-1]) < 0 {
			continue
		}
		le, _ := lineAt(text[:min(len(text), p+maxHeaderLen)], p)
		ne := skipName(text, base, min(le, base+maxKeyLen))
		vs := skipBlanks(text, ne, le)
		if ne == base || vs == ne || vs >= le {
			continue
		}
		name := text[base:ne]
		cat, ok := secretName(name)
		if name == "requirepass" || name == "masterauth" {
			cat, ok = CategoryPassword, true
		}
		if !ok {
			continue
		}
		if o := openingQuote(text, vs, le); o >= 0 && open.closes(text, o, f) {
			continue // the end of a string that ends in the flag
		}
		s, e, next, quoted := literalAt(text, vs, len(text), f)
		val := text[s:e]
		if !quoted {
			val = strings.TrimRight(val, "\"'`,;)}]\\")
		}
		isValue := func(val string) bool {
			return configValue(name, val) && (quoted || plausibleValue(name, val, false, true, "")) && val[0] != '-' && !isOptionList(val)
		}
		if first := firstToken(val); !isValue(val) && (!credentialLiteral(first) || !isValue(first)) {
			continue
		}
		// In a script the word after the flag is its argument. Elsewhere, in
		// a script's comment and in a usage text's second column it is as
		// likely prose, and has to look like a credential.
		argument := f.has(formatShell) && vs-ne == 1 && !opensComment(text, ls, p)
		if argument || credentialLiteral(val) || credentialLiteral(firstToken(val)) {
			out = append(out, span{start: s, end: s + len(val), cat: cat})
			base = next
		}
	}
}

// isOptionList is an argument that is settings of its own, as docker's
// `--secret id=npm,src=.npmrc` takes.
func isOptionList(val string) bool {
	key, _, ok := strings.Cut(val, "=")
	switch key {
	case "id", "src", "source", "target", "type", "env", "mode", "uid", "gid", "file", "name":
		return ok
	}
	return false
}

func opensComment(text string, ls, end int) bool {
	i := skipBlanks(text, ls, end)
	return i < end && text[i] == '#'
}

// appendLineForms reads the formats whose settings are one to a line.
func appendLineForms(out []span, text string, f format) []span {
	switch {
	case f.has(formatProperties):
		return appendProperties(out, text)
	case f.has(formatRobot):
		return appendRobot(out, text)
	case f.has(formatCSV):
		return appendCSV(out, text)
	}
	env := f.has(formatDocker|formatUnknown) && strings.Contains(text, "ENV")
	if f.has(formatDocker) {
		env = env || containsFold(text, "env ")
	}
	// `setenv` and `set-environment`; then `requirepass`, `auth-pass`,
	// `masterauth` and `user x on >x`.
	setenv := f.has(formatShell|formatIni|formatUnknown) && containsAny(text, "tenv ", "-environment ")
	redis := f.has(formatIni|formatUnknown) && (containsAny(text, "pass ", "masterauth ") ||
		strings.IndexByte(text, '>') >= 0 && strings.Contains(text, "user "))
	basic := f.has(formatHTTP) && strings.Contains(text, "[Basic")
	if !env && !setenv && !redis && !basic && !f.has(formatIni|formatNode) {
		return out
	}

	inBasic, continued := false, false
	for ls := 0; ls < len(text); {
		le, next := lineAt(text, ls)
		i := skipBlanks(text, ls, le)
		start := ls
		ls = next
		if i == le {
			continued = false
			continue
		}
		if basic {
			out, inBasic = basicAuthLine(out, text, i, le, inBasic)
			continue
		}
		wasContinued := continued
		continued = f.has(formatDocker) && text[le-1] == '\\' && text[i] != '#'
		if env && !wasContinued {
			n := len(out)
			if out = envLine(out, text, start, i, le, f); len(out) > n {
				continue
			}
		}
		if setenv {
			n := len(out)
			if out = setenvLine(out, text, i, le, f); len(out) > n {
				continue
			}
		}
		if redis {
			n := len(out)
			if out = redisLine(out, text, i, le, f); len(out) > n {
				continue
			}
		}
		switch {
		case f.has(formatIni):
			out = nameValueLine(out, text, i, le, f)
		case f.has(formatNode):
			out = nodeLine(out, text, i, le, f)
		}
	}
	return out
}

// envLine reads a Dockerfile's older form, ENV NAME value, where the value is
// the rest of the line and of the lines a backslash joins to it. Without a
// path (a build log) the name must be spelled as environment names are, and
// the instruction may follow the builder's own step marker.
func envLine(out []span, text string, ls, i, le int, f format) []span {
	if !f.has(formatDocker) {
		p := strings.Index(text[ls:le], "ENV ")
		if p < 0 {
			return out
		}
		before := strings.TrimRight(text[ls:ls+p], " \t")
		if before != "" && before[len(before)-1] != ':' && before[len(before)-1] != ']' {
			return out
		}
		i = ls + p
	}
	if le-i < 5 || !strings.EqualFold(text[i:i+3], "env") || text[i+3] != ' ' && text[i+3] != '\t' {
		return out
	}
	ns := skipBlanks(text, i+3, le)
	ne := skipName(text, ns, le)
	vs := skipBlanks(text, ne, le)
	if vs == ne || vs == le || text[vs] == '=' {
		return out
	}
	name := text[ns:ne]
	if !f.has(formatDocker) && strings.ToUpper(name) != name {
		return out
	}
	cat, ok := secretName(name)
	if !ok {
		return out
	}
	return appendLogicalValue(out, text, name, cat, vs, le, true)
}

// appendLogicalValue adds the value that starts at vs and runs to the end of
// its line, going on over the lines a trailing backslash joins to it. Each
// line's part is a span of its own, so the lines stay lines. spaces says
// whether a value may hold white space.
func appendLogicalValue(out []span, text, name string, cat Category, vs, le int, spaces bool) []span {
	var parts []span
	var whole strings.Builder
	for {
		e := vs + len(strings.TrimRight(text[vs:le], " \t"))
		more := continues(text[vs:le])
		if spaces {
			more = continues(text[vs:e])
		}
		if more {
			e = vs + len(strings.TrimRight(text[vs:strings.LastIndexByte(text[:e], '\\')], " \t"))
		}
		if e > vs {
			whole.WriteString(text[vs:e])
			parts = append(parts, span{start: vs, end: e, cat: cat, structured: true})
		}
		if !more {
			break
		}
		ls := strings.IndexByte(text[le:], '\n')
		if ls < 0 {
			break
		}
		ls += le + 1
		if le, _ = lineAt(text, ls); ls > le {
			break
		}
		vs = skipBlanks(text, ls, le)
	}
	val := whole.String()
	if hasPlaceholder(val) {
		// An earlier pass took part of it; the rest is still the value.
		for _, p := range parts {
			if standsInside(text[p.start:p.end]) {
				continue
			}
			if at, end, ok := nextPlaceholder(text[:p.end], p.start); ok {
				// Words around it that the earlier pass left on purpose.
				if !spaces && isMessage(text[p.start:at]) {
					p.start = at
				}
				if !spaces && isMessage(text[end:p.end]) {
					p.end = end
				}
			}
			out = appendAround(out, text, p.start, p.end, cat)
		}
		return out
	}
	if n := len(val); n > 1 && (val[0] == '"' || val[0] == '\'') && val[n-1] == val[0] {
		val = val[1 : n-1]
		if len(parts) > 0 {
			parts[0].start++
			parts[len(parts)-1].end--
		}
	}
	if !configValue(name, val) || !spaces && isMessage(val) && !isPhrase(val) {
		return out
	}
	for _, p := range parts {
		if p.end > p.start {
			out = append(out, p)
		}
	}
	return out
}

// standsInside reports that a placeholder in val stands for a value inside it,
// which was read by itself: a=b="x".
func standsInside(val string) bool {
	for from := 0; ; {
		at, end, ok := nextPlaceholder(val, from)
		if !ok {
			return false
		}
		before := strings.TrimRight(val[from:at], "\"' \t")
		if strings.HasSuffix(before, "=") || endsInName(before) || before == "Some" || before == "Just" {
			return true
		}
		from = end
	}
}

// endsInName reports that s ends in a credential's name and a colon.
func endsInName(s string) bool {
	if !strings.HasSuffix(s, ":") {
		return false
	}
	key, ok := keyBefore(s, len(s)-1)
	return ok && classifyKey(key) == keyStrong
}

// isMessage is text of several words with none among them that looks like a
// credential.
func isMessage(val string) bool {
	if !strings.ContainsAny(val, " \t") {
		return false
	}
	for _, w := range strings.Fields(val) {
		if credentialLiteral(w) && hasLetterAndDigit(w) {
			return false
		}
	}
	return true
}

// continues reports a line that a backslash joins to the next: an odd number
// of them, since two are one that is escaped.
func continues(line string) bool {
	return (len(line)-len(strings.TrimRight(line, `\`)))%2 == 1
}

// setenvLine reads csh's and tmux's `setenv NAME value`, and tmux's long
// spelling of it, with the flags tmux takes in between.
func setenvLine(out []span, text string, i, le int, f format) []span {
	e := skipWord(text, i, le)
	if w := text[i:e]; w == "tmux" {
		i = skipBlanks(text, e, le)
		e = skipWord(text, i, le)
	}
	if w := text[i:e]; w != "setenv" && w != "set-environment" {
		return out
	}
	i = skipBlanks(text, e, le)
	for i < le && text[i] == '-' {
		e = skipWord(text, i, le)
		target := text[e-1] == 't'
		if i = skipBlanks(text, e, le); target {
			i = skipBlanks(text, skipWord(text, i, le), le)
		}
	}
	e = skipName(text, i, le)
	name := text[i:e]
	cat, ok := secretName(name)
	vs := skipBlanks(text, e, le)
	if !ok || vs == e {
		return out
	}
	s, e, _, _ := literalAt(text, vs, le, f)
	if configValue(name, text[s:e]) {
		out = append(out, span{start: s, end: e, cat: cat, structured: true})
	}
	return out
}

// redisLine reads the passwords of a redis, valkey or sentinel configuration,
// commented out or not: requirepass, masterauth, sentinel's auth-pass, and an
// ACL user's >password.
func redisLine(out []span, text string, i, le int, f format) []span {
	for i < le && (text[i] == '#' || text[i] == ' ') {
		i++
	}
	var words [16]span
	n := 0
	for i < le && n < len(words) {
		s, e, next, _ := literalAt(text, i, le, f)
		words[n] = span{start: s, end: e, cat: CategoryPassword, structured: true}
		n++
		i = skipBlanks(text, max(next, i+1), le)
	}
	word := func(k int) string { return strings.ToLower(text[words[k].start:words[k].end]) }
	add := func(k int) {
		if configValue("password", text[words[k].start:words[k].end]) {
			out = append(out, words[k])
		}
	}
	switch {
	case n == 2 && (word(0) == "requirepass" || word(0) == "masterauth"):
		add(1)
	case n == 4 && word(0) == "config" && word(1) == "set" && (word(2) == "requirepass" || word(2) == "masterauth"):
		add(3)
	case n == 4 && word(0) == "sentinel" && word(1) == "auth-pass":
		add(3)
	case n >= 4 && word(0) == "user" && (word(2) == "on" || word(2) == "off"):
		for k := 3; k < n; k++ {
			if w := words[k]; text[w.start] == '>' && w.end-w.start > 1 {
				words[k].start++
				add(k)
			}
		}
	}
	return out
}

// nameValueLine reads an ini or conf line that is a name, white space and one
// value: `password hunter2`, `password "hunter2";`.
func nameValueLine(out []span, text string, i, le int, f format) []span {
	ne := skipName(text, i, le)
	vs := skipBlanks(text, ne, le)
	if vs == ne || vs == le || text[vs] == '=' || text[vs] == ':' {
		return out
	}
	name := text[i:ne]
	cat, ok := secretName(name)
	if !ok {
		return out
	}
	s, e, next, quoted := literalAt(text, vs, le, f)
	val := text[s:e]
	if !quoted {
		val = strings.TrimRight(val, ";")
	}
	rest := strings.TrimLeft(text[next:le], " \t")
	if rest != "" && rest[0] != '#' && rest[0] != ';' || !configValue(name, val) || !quoted && !plausibleValue(name, val, false, true, "") {
		return out
	}
	if cat != CategoryPassword && !hasLetterAndDigit(val) && len(val) < minEntropyLen {
		return out // a directive and its setting, not a token
	}
	return append(out, span{start: s, end: s + len(val), cat: cat, structured: true})
}

// nodeLine reads `password "hunter2"`, a node with a string argument in KDL
// and a call without parentheses in Gradle, Groovy and Ruby. The name opens
// the line or a block on it.
func nodeLine(out []span, text string, i, le int, f format) []span {
	for i < le {
		ne := skipName(text, i, le)
		vs := skipBlanks(text, ne, le)
		if ne > i && vs > ne && vs < le && (text[vs] == '"' || text[vs] == '\'') {
			name := text[i:ne]
			s, e, next, quoted := literalAt(text, vs, le, f)
			if cat, ok := secretName(name); ok && quoted && configValue(name, text[s:e]) {
				out = append(out, span{start: s, end: e, cat: cat, structured: true})
			}
			i = next
		}
		n := strings.IndexAny(text[i:le], "{;")
		if n < 0 {
			break
		}
		i = skipBlanks(text, i+n+1, le)
	}
	return out
}

// basicAuthLine reads one line of a request file that has a [BasicAuth]
// section, whose entries are `user: password`. in says whether the line
// before it was inside the section.
func basicAuthLine(out []span, text string, i, le int, in bool) ([]span, bool) {
	line := text[i:le]
	if line[0] == '[' {
		return out, strings.HasPrefix(line, "[BasicAuth]") || strings.HasPrefix(line, "[Basic]")
	}
	if !in || line[0] == '#' {
		return out, in
	}
	c := strings.IndexByte(line, ':')
	if c < 0 || strings.HasPrefix(line, "HTTP") || strings.HasPrefix(line[c:], "://") {
		return out, false // the response, or the next request
	}
	vs := skipBlanks(text, i+c+1, le)
	ve := vs + len(strings.TrimRight(text[vs:le], " \t"))
	if ve > vs && acceptStandalone(text[vs:ve]) {
		out = append(out, span{start: vs, end: ve, cat: CategoryPassword, structured: true})
	}
	return out, true
}

// appendProperties reads a Java properties file: a name, then '=', ':' or
// white space, then a value that a trailing backslash carries onto the next
// line. A value of several words is a message, not a credential.
func appendProperties(out []span, text string) []span {
	joined := false
	for ls := 0; ls < len(text); {
		le, next := lineAt(text, ls)
		i := skipBlanks(text, ls, le)
		ls = next
		first := !joined
		joined = continues(text[i:le]) && (joined || text[i] != '#' && text[i] != '!')
		if !first || i == le || text[i] == '#' || text[i] == '!' {
			continue
		}
		ne := skipName(text, i, le)
		vs := skipBlanks(text, ne, le)
		if vs < le && (text[vs] == '=' || text[vs] == ':') {
			vs = skipBlanks(text, vs+1, le)
		} else if vs == ne {
			continue
		}
		name := text[i:ne]
		if cat, ok := secretName(name); ok && vs < le {
			out = appendLogicalValue(out, text, name, cat, vs, le, false)
		}
	}
	return out
}

// appendLeftovers finds what earlier rules left of a value they took the first
// part of, and with it the sign that there was more: the literal in
// `token = Some "x"`, stored as `token = [REDACTED:generic-token] "x"`, and
// the line that continues a value in a properties file.
func appendLeftovers(out []span, text string, f format) []span {
	for base := 0; ; {
		p := strings.Index(text[base:], redactPrefix)
		if p < 0 {
			return out
		}
		p += base
		end, cat, ok := placeholderAt(text, p)
		if base = p + len(redactPrefix); !ok {
			continue
		}
		base = end
		b := p
		for b > 0 && (text[b-1] == ' ' || text[b-1] == '\t') {
			b--
		}
		if b == 0 || text[b-1] != '=' && text[b-1] != ':' {
			continue
		}
		le, next := lineAt(text[:min(len(text), base+maxHeaderLen)], base)
		i := skipBlanks(text, base, le)
		if i > base && i < le && f.has(formatIni) && opensEntry(text, b) {
			if e := restOfLine(text, base); e > base {
				out = appendAround(out, text, i, e, cat)
				continue
			}
		}
		if i > base && i < le && !f.has(formatShell|formatDocker) {
			// In a shell the next word is a command.
			if s, e, _, quoted := literalAt(text, i, le, f); quoted && e < le && text[e] == text[s-1] && configValue("password", text[s:e]) && strings.IndexFunc(text[s:e], isWordRune) >= 0 {
				out = append(out, span{start: s, end: e, cat: cat, structured: true})
			}
			continue
		}
		if !f.has(formatProperties) || strings.Trim(text[i:le], `\`) != "" {
			continue
		}
		if len(text[i:le])%2 == 1 {
			continue // still joined to the next line: appendProperties reads it
		}
		if i < le || next >= len(text) {
			continue
		}
		out = appendLinesAfter(out, text, next, cat)
	}
}

// appendLinesAfter adds the line at next where it is no entry of its own, and
// the lines it goes on over: what is left of a value whose first line is
// already a placeholder. Whether that line was joined to it is no longer
// written anywhere.
func appendLinesAfter(out []span, text string, next int, cat Category) []span {
	for known := false; next < len(text); known = true {
		ls := next
		var le int
		le, next = lineAt(text, ls)
		s := skipBlanks(text, ls, le)
		if s == le || !known && isPropertiesEntry(text[s:le]) {
			break
		}
		more := continues(text[s:le])
		e := s + len(strings.TrimRight(text[s:le], " \t"))
		if more {
			e--
		}
		if out = appendAround(out, text, s, e, cat); !more {
			break
		}
	}
	return out
}

// linesAfter reads the line after each credential as it will be read once the
// credential is a placeholder, so that a second pass finds nothing more.
func linesAfter(text string, spans []span) []span {
	var out []span
	for _, s := range spans {
		b := strings.TrimRight(text[:s.start], " \t")
		if b == "" || b[len(b)-1] != '=' && b[len(b)-1] != ':' {
			continue
		}
		if le, next := lineAt(text, s.end); strings.TrimSpace(text[s.end:le]) == "" && next > le {
			out = appendLinesAfter(out, text, next, s.cat)
		}
	}
	return out
}

// isPropertiesEntry reports a line that is a comment, or a name with a value
// of its own. Base64 ends in '=', and is neither.
func isPropertiesEntry(line string) bool {
	if line[0] == '#' || line[0] == '!' {
		return true
	}
	n := skipName(line, 0, len(line))
	if n == 0 || n == len(line) || strings.IndexByte("=: \t", line[n]) < 0 {
		return false
	}
	return strings.Trim(line[n:], "=: \t\\") != ""
}

// appendRobot reads Robot Framework variables: a row of the Variables
// section, and a VAR or Set Variable row anywhere. Cells are separated by a
// tab or by two spaces; elsewhere the cell after a variable is a keyword.
func appendRobot(out []span, text string) []span {
	variables := false
	for ls := 0; ls < len(text); {
		le, next := lineAt(text, ls)
		i := skipBlanks(text, ls, le)
		ls = next
		if i == le || text[i] == '#' {
			continue
		}
		if strings.HasPrefix(text[i:le], "***") {
			variables = containsFold(text[i:le], "variable")
			continue
		}
		literal := variables
		if s, e := robotCell(text, i, le); text[s:e] == "VAR" {
			literal = true
			i, _ = robotCell(text, e, le)
		}
		if le-i < 4 || strings.IndexByte("$&@%", text[i]) < 0 || text[i+1] != '{' {
			continue
		}
		c := strings.IndexByte(text[i:le], '}')
		if c < 0 {
			continue
		}
		name := text[i+2 : i+c]
		// A type may follow the name: ${PASSWORD: str}.
		if t := strings.IndexByte(name, ':'); t >= 0 {
			name = name[:t]
		}
		name = strings.ReplaceAll(name, " ", "_")
		cat, ok := secretName(name)
		if !ok {
			continue
		}
		at := i + c + 1
		if at = skipBlanks(text, at, le); at < le && text[at] == '=' {
			at++
		}
		s, e := robotCell(text, at, le)
		if !literal {
			if !strings.EqualFold(text[s:e], "set variable") {
				continue
			}
			s, e = robotCell(text, e, le)
		}
		// %{NAME} and @{NAME} are variables, as ${NAME} is.
		if val := text[s:e]; configValue(name, val) && (val[1] != '{' || val[len(val)-1] != '}') {
			out = append(out, span{start: s, end: e, cat: cat, structured: true})
		}
	}
	return out
}

func robotCell(text string, i, le int) (start, end int) {
	i = skipBlanks(text, i, le)
	e := i
	for e < le && text[e] != '\t' && (text[e] != ' ' || e+1 < le && text[e+1] != ' ') {
		e++
	}
	return i, e
}

// maxCSVColumns bounds the columns a header is read for.
const maxCSVColumns = 1024

// appendCSV reads the columns of a delimited file whose header names a
// credential. A quoted cell that spans lines is redacted line by line.
func appendCSV(out []span, text string) []span {
	le, _ := lineAt(text, 0)
	header := text[:le]
	sep := byte(',')
	for _, c := range []byte{'\t', ';', '|'} {
		if strings.Count(header, string(c)) > strings.Count(header, string(sep)) {
			sep = c
		}
	}
	names := make(map[int]string)
	first := true
	column := 0
	for i := 0; i < len(text); {
		vs, ve, end := csvCell(text, i, sep)
		cell := text[vs:ve]
		if first {
			name := strings.ReplaceAll(strings.Trim(cell, " \t\ufeff"), " ", "_")
			if _, ok := secretName(name); ok && column < maxCSVColumns {
				names[column] = name
			}
		} else if name, ok := names[column]; ok && csvSecret(name, cell) {
			cat := categoryForKey(name)
			for s := vs; s < ve; {
				e, n := lineAt(text[:ve], s)
				if e > s {
					out = append(out, span{start: s, end: e, cat: cat, structured: true})
				}
				s = n
			}
		}
		column++
		if end >= len(text) {
			break
		}
		if text[end] != sep { // the end of the record
			if first && len(names) == 0 {
				return out
			}
			first, column = false, 0
			if text[end] == '\r' && end+1 < len(text) && text[end+1] == '\n' {
				end++
			}
		}
		i = end + 1
	}
	return out
}

// csvSecret: a password column holds passwords, but a "token" column is as
// often a word of a corpus, so any other cell has to look machine-made.
func csvSecret(name, cell string) bool {
	return configValue(name, strings.TrimSpace(cell)) &&
		(categoryForKey(name) == CategoryPassword || credentialLiteral(cell) || len(cell) >= minEntropyLen && !strings.Contains(cell, " "))
}

// csvCell reads the cell at i: its content, and where its delimiter, line end
// or the text's end is.
func csvCell(text string, i int, sep byte) (vs, ve, end int) {
	if text[i] == '"' {
		for j := i + 1; j < len(text); j++ {
			if text[j] != '"' {
				continue
			}
			if j+1 < len(text) && text[j+1] == '"' {
				j++
				continue
			}
			end = j + 1
			for end < len(text) && text[end] != sep && text[end] != '\n' && text[end] != '\r' {
				end++
			}
			if strings.TrimSpace(text[j+1:end]) != "" {
				j = end // the quote did not end the cell
			}
			return i + 1, j, end
		}
		// Never closed: the line is all that can be said to be in the cell.
		end, _ = lineAt(text, i)
		return i + 1, end, end
	}
	end = i
	for end < len(text) && text[end] != sep && text[end] != '\n' && text[end] != '\r' {
		end++
	}
	return i, end, end
}
