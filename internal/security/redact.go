package security

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// redactPrefix opens every placeholder.
//
// It doubles as the idempotence marker. Redaction is applied at more than one
// layer (the excerpt builder, then the MCP response), and any candidate value
// CONTAINING this prefix is wholly or partly the output of an earlier pass.
// Re-redacting it would nest placeholders, corrupt the text and invalidate the
// line/column arithmetic callers depend on — so every acceptance path, and the
// backward key walk, checks for it.
const redactPrefix = "[REDACTED:"

// RedactorVersion identifies the set of rules Redact applies. An index records
// the version its stored text was redacted with, and text redacted under an
// older version is redacted again. Bump it whenever a detector is added or a
// pattern widened.
const RedactorVersion = 3

const (
	// minValueLen is the shortest literal treated as a credential. Below this a
	// "value" is punctuation or a type name, and redacting it only damages the
	// excerpt. No real credential is three bytes long.
	minValueLen = 4

	// minEntropyLen and entropyFloor gate the entropy signal. Entropy NEVER
	// fires on its own: base64 blobs, hashes, UUIDs and minified code are
	// everywhere in real repositories, and an entropy-only detector redacts so
	// much of a codebase that people turn it off — which is a worse outcome
	// than a slightly narrower detector. It only ever confirms a value that
	// already sits behind a credential-adjacent name (see keyWeak).
	minEntropyLen = 20
	entropyFloor  = 3.5
)

// Finding records that a credential exists, where it is, and what kind it is.
// Deliberately everything EXCEPT the value: that is the whole contract of this
// package restated as a struct.
//
// Line/Col follow model.Position — 1-indexed line, 0-indexed byte column — so a
// caller can turn a Finding into model.Evidence without adjusting anything.
type Finding struct {
	Category Category
	Line     int
	Col      int
	Length   int // byte length of the value that was removed
}

// Placeholder is the text that replaced the value.
func (f Finding) Placeholder() string { return redactPrefix + string(f.Category) + "]" }

// String renders a finding the way it is safe to log: location and kind only.
func (f Finding) String() string {
	return fmt.Sprintf("%s at %d:%d (%d bytes)", f.Category, f.Line, f.Col, f.Length)
}

// Redact replaces every secret VALUE in text with a categorised placeholder and
// returns what it found.
//
// Structure survives on purpose. "DB_PASSWORD=[REDACTED:generic-password]" still
// tells the agent that this file configures a database password and what the
// variable is called, which is the fact it can actually use; the seven bytes it
// loses are the seven bytes it must never have.
//
// The result has as many lines as text.
//
// Redact is idempotent: Redact(Redact(x)) == Redact(x), with no findings on the
// second pass.
//
// The text is read as an excerpt or a command's output, of no known format.
// For text that came from a file, RedactFile and RedactExcerpt know more.
func Redact(text string) (string, []Finding) {
	return redactAs(text, formatUnknown)
}

func redactAs(text string, f format) (string, []Finding) {
	spans := candidatesIn(text, f)
	if len(spans) == 0 {
		return text, nil
	}

	var b strings.Builder
	b.Grow(len(text) + len(spans)*32)
	findings := make([]Finding, 0, len(spans))
	var pos posTracker
	pos.reset(text)

	prev := 0
	for _, s := range spans {
		b.WriteString(text[prev:s.start])
		s.writePlaceholder(&b, text)
		prev = s.end

		line, col := pos.at(s.start)
		findings = append(findings, Finding{Category: s.cat, Line: line, Col: col, Length: s.end - s.start})
	}
	b.WriteString(text[prev:])
	return b.String(), findings
}

// Detect reports the secrets in text without rewriting it, for callers that
// only need to answer "does this file contain credentials, and where" — the
// "exists: true, key: DB_PASSWORD" shape from spec §24.
func Detect(text string) []Finding { return detectAs(text, formatUnknown) }

// DetectIn is Detect for the whole or a piece of the file at path, read as
// RedactExcerpt reads it. A configuration language's masked literals are not
// findings, and are looked at like any other text.
func DetectIn(path, text string) []Finding { return detectAs(text, formatOf(path)) }

func detectAs(text string, f format) []Finding {
	spans := candidatesIn(text, f)
	if len(spans) == 0 {
		return nil
	}
	findings := make([]Finding, 0, len(spans))
	var pos posTracker
	pos.reset(text)
	for _, s := range spans {
		line, col := pos.at(s.start)
		findings = append(findings, Finding{Category: s.cat, Line: line, Col: col, Length: s.end - s.start})
	}
	return findings
}

// RedactFile applies path classification before content scanning.
//
// For a file whose very identity is a credential (.env, id_rsa, a kubeconfig)
// pattern matching is the wrong tool: the whole file is the secret, every line
// of it, and a pattern that misses one line leaks. So the content is suppressed
// wholesale and replaced with a statement of what was suppressed — which is
// still useful to an agent ("this service is configured by a .env with 14
// entries") and cannot leak.
// SuppressedNotice is what is served in place of a file whose content is
// never served: its path and size, nothing of what is in it.
func SuppressedNotice(path, content string) string {
	lines := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		lines++ // a final line with no terminator still counts
	}
	return fmt.Sprintf("%s%s] %s suppressed in full: %d lines, %d bytes. "+
		"Files of this kind are credentials end to end, so GraphLume never serves their contents.",
		redactPrefix, CategorySensitiveFile, path, lines, len(content))
}

func RedactFile(path, content string) (string, []Finding) {
	if !IsSensitivePath(path) {
		// The value literals of a configuration language go first
		// (valuemask.go), so Redact sees only what is left: keys and code.
		// The masked literals are not Findings. They are values never kept,
		// not credentials found, and counting them would turn every .tf
		// file into a report of leaked secrets.
		masked, _ := MaskValues(path, content)
		return redactAs(masked, formatOf(path))
	}
	return SuppressedNotice(path, content), []Finding{{Category: CategorySensitiveFile, Line: 1, Col: 0, Length: len(content)}}
}

// RedactExcerpt is RedactFile for a piece of the file at path that is served
// on its own: what the file's format says about credentials applies, and
// nothing is suppressed by name. Where the whole file is at hand, redact that
// and cut the piece from it: the lines are the same, and a piece can lose the line
// that says what it is part of.
func RedactExcerpt(path, text string) (string, []Finding) {
	masked, _ := MaskValues(path, text)
	return redactAs(masked, formatOf(path))
}

// span is a byte range of text that must not be served.
type span struct {
	start, end int
	cat        Category
	// specific marks a match from a distinctive vendor pattern. When two
	// candidates collide, the specific one wins so the agent is told
	// "aws-access-key" rather than the vaguer "generic-api-key" it would get
	// from the assignment around it.
	specific bool
	// structured marks a match by the text's own format (a column, an
	// element, a line of settings), which knows where the value ends. It
	// ranks between the two.
	structured bool
}

// writePlaceholder writes what stands in for text[s.start:s.end]: the
// category, and as many line ends as the value had, so that every line after
// a key block keeps its number. The index's line ranges are those of the file.
func (s span) writePlaceholder(b *strings.Builder, text string) {
	b.WriteString(redactPrefix)
	b.WriteString(string(s.cat))
	b.WriteByte(']')
	for range strings.Count(text[s.start:s.end], "\n") {
		b.WriteByte('\n')
	}
}

func (s span) rank() int {
	switch {
	case s.specific:
		return 2
	case s.structured:
		return 1
	}
	return 0
}

func candidates(text string) []span { return candidatesIn(text, formatUnknown) }

func candidatesIn(text string, f format) []span {
	var joined []span
	if strings.Contains(text, redactPrefix) {
		text, joined = joinPlaceholders(text)
	}
	out := beyond(scan(text, f), joined)
	if len(joined) > 0 || strings.Contains(text, redactPrefix) {
		out = closePlaceholders(text, out)
	}
	if !f.has(formatShell|formatDocker) && len(out) > 0 {
		if more := literalsAfter(text, out, f); len(more) > 0 {
			out = union(out, more)
		}
	}
	if f.has(formatProperties) && len(out) > 0 {
		if more := linesAfter(text, out); len(more) > 0 {
			out = union(out, more)
		}
	}

	// A vendor's token can be a part of the value it stands in. The value is
	// then read again with the token as an ordinary piece of it.
	var tokens []span
	for _, s := range out {
		if s.cat == CategoryConnectionString && s.start > 0 && text[s.start-1] == ':' && s.end < len(text) && text[s.end] == '@' {
			continue // the password of a URL, which ends there
		}
		if s.specific && isJoined(text, s.start, s.end) {
			tokens = append(tokens, s)
		}
	}
	if len(tokens) == 0 {
		return out
	}
	all := append(tokens, joined...)
	slices.SortFunc(all, func(a, b span) int { return a.start - b.start })
	wider := beyond(scan(overwrite(text, tokens), f), all)
	return union(out, wider)
}

// closePlaceholders makes a span that ends inside a placeholder take in all of
// it, so that no piece of one is left. The spans are in order.
func closePlaceholders(text string, spans []span) []span {
	s, e, ok := nextPlaceholder(text, 0)
	for i := range spans {
		for ok && e < spans[i].end {
			s, e, ok = nextPlaceholder(text, e)
		}
		if ok && s < spans[i].end {
			spans[i].end = e
		}
	}
	return spans
}

// beyond drops the spans that hold nothing but what is in known, and makes the
// others take in the whole of each known span they touch. Both are in order.
func beyond(spans, known []span) []span {
	if len(known) == 0 {
		return spans
	}
	kept := spans[:0]
	k := 0
	for _, s := range spans {
		for k < len(known) && known[k].end <= s.start {
			k++
		}
		if k < len(known) && known[k].start <= s.start {
			if s.end <= known[k].end {
				continue
			}
			s.start = known[k].start
		}
		for n := k; n < len(known) && known[n].start < s.end; n++ {
			s.end = max(s.end, known[n].end)
		}
		kept = append(kept, s)
	}
	return kept
}

// union is the spans of both, in order, with those that overlap made one that
// is called what the widest of them is.
func union(a, b []span) []span {
	all := append(slices.Clone(a), b...)
	slices.SortStableFunc(all, func(x, y span) int { return x.start - y.start })
	out := all[:0]
	for _, s := range all {
		if n := len(out); n > 0 && s.start < out[n-1].end {
			last := &out[n-1]
			if s.end-s.start > last.end-last.start {
				last.cat, last.specific = s.cat, s.specific
			}
			last.end = max(last.end, s.end)
			continue
		}
		out = append(out, s)
	}
	return out
}

func scan(text string, f format) []span {
	sig := prescan(text)
	if f == formatUnknown {
		// A manifest or a settings file printed by a command says what it is
		// by how it opens.
		switch t := strings.TrimLeft(text, " \t\r\n"); {
		case t == "":
			return nil
		case t[0] == '{' || t[0] == '[':
			f |= formatJSON
		case t[0] == '<':
			f |= formatXML
		}
	}

	var out []span
	for i := range detectors {
		d := &detectors[i]
		if !d.guard(text, sig) {
			continue
		}
		if d.anchor != "" {
			out = appendAnchored(out, text, d)
			continue
		}
		for _, m := range d.re.FindAllStringSubmatchIndex(text, -1) {
			s, e := m[2], m[3] // group 1: the value, by construction
			if s >= 0 && acceptStandalone(text[s:e]) && (d.accept == nil || d.accept(text[s:e])) {
				out = append(out, span{start: s, end: e, cat: d.cat, specific: true})
			}
		}
	}
	if sig.at {
		out = appendURLPasswords(out, text)
	}
	if sig.assign {
		out = appendAssignments(out, text, f)
	}
	if sig.quote {
		out = appendNamedLiterals(out, text, f)
	}
	if strings.Contains(text, "${") {
		out = appendShellDefaults(out, text)
	}
	if strings.Contains(text, redactPrefix) {
		out = appendLeftovers(out, text, f)
	}
	out = appendAuthorization(out, text, f)
	out = appendFlags(out, text, f)
	out = appendStatements(out, text, f)
	out = appendElements(out, text)
	out = appendLineForms(out, text, f)
	if f.has(formatXML) {
		out = appendMarkup(out, text)
	}
	if f.has(formatYAML | formatUnknown) {
		out = appendManifests(out, text, f)
	}
	if f.has(formatJSON) && (manifestPair(text) || manifestSecret(text)) {
		out = appendObjects(out, text, 0, len(text), false, formatJSON)
	}
	if len(out) < 2 {
		return out
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].start != out[j].start {
			return out[i].start < out[j].start
		}
		if a, b := out[i].rank(), out[j].rank(); a != b {
			return a > b
		}
		return out[i].end > out[j].end
	})

	// Keep the earliest, most specific, longest candidate and fold anything it
	// overlaps into it. Splitting the overlap could emit a placeholder inside a
	// secret, and dropping it could leave the remainder of one visible.
	kept := out[:0]
	end := -1
	for _, s := range out {
		if s.start < end {
			if last := &kept[len(kept)-1]; s.end > end && (s.rank() > 0 || goesFurther(text[end:s.end])) {
				end = s.end
				last.end = end
			}
			continue
		}
		kept = append(kept, s)
		end = s.end
	}
	return kept
}

// goesFurther reports that rest, which an assignment has past the end of the
// span it overlaps, is more of a credential. An assignment only guesses where
// a bare value ends, and may have taken a quote, a bracket or a closing tag.
func goesFurther(rest string) bool {
	return hasLetterAndDigit(rest) && !strings.HasPrefix(rest, "</")
}

// appendAnchored runs an anchored detector at each occurrence of its literal
// rather than at every byte. strings.Index is vectorised and the anchored
// regexp fails in constant time when it does not apply, which turns a full NFA
// walk of the text into a handful of short ones. Correctness is unchanged
// because the anchor is a literal prefix of every match the pattern can produce.
func appendAnchored(out []span, text string, d *detector) []span {
	for base := 0; base < len(text); {
		p := strings.Index(text[base:], d.anchor)
		if p < 0 {
			break
		}
		p += base
		if d.boundary && p > 0 && isWordByte(text[p-1]) {
			base = p + len(d.anchor)
			continue
		}
		m := d.re.FindStringSubmatchIndex(text[p:])
		if m == nil {
			base = p + len(d.anchor)
			continue
		}
		if s, e := p+m[2], p+m[3]; m[2] >= 0 && acceptStandalone(text[s:e]) && (d.accept == nil || d.accept(text[s:e])) {
			out = append(out, span{start: s, end: e, cat: d.cat, specific: true})
		}
		base = p + m[1]
	}
	return out
}

// isWordByte reports whether c is a regexp word byte: [A-Za-z0-9_].
func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// acceptStandalone rejects a vendor-pattern match that is, or contains, output
// from an earlier pass. Contains rather than HasPrefix: a match can begin one
// byte before a placeholder ("token:A[REDACTED:jwt]" — another FuzzRedact
// find), and re-redacting that would nest placeholders and corrupt the text.
func acceptStandalone(val string) bool {
	return !hasPlaceholder(val) && !isTemplate(val)
}

// appendAssignments finds "credential-ish name <separator> value" across every
// syntax GraphLume indexes at once: env files (DB_PASSWORD=x), YAML and JSON
// (password: "x"), Go (password := "x"), Ruby and JS hashes (password => "x"),
// properties files and JVM flags (-Dpassword=x).
//
// It is hand-written rather than one big regexp, for two reasons. Speed is the
// obvious one — this scan runs on every byte served, and the equivalent regexp
// measured ~4 MB/s against ~500 MB/s here, because a case-insensitive keyword
// alternation with bounded key repeats compiles to a program Go's NFA has to
// walk for every input byte. The other is that the interesting decisions are
// not regular: what counts as a key, which separator implies assignment, and
// whether a value is a literal or an expression are all judgement calls, and
// they are far easier to read — and to argue about in review — as code.
//
// An operator may do more than assign (`?=`, `+=`, jsonnet's `::` and `+:`), a
// type may stand between the name and the '=' (`password: String = "x"`), and
// the value may be wrapped (`Some("x")`). Those are read for a literal in
// quotes; `token += chunk` is code, except in a makefile, where it is a value.
func appendAssignments(out []span, text string, f format) []span {
	var open quotes
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '=' && c != ':' {
			continue
		}
		sepEnd := i + 1
		if sepEnd < len(text) {
			switch {
			case c == ':' && text[sepEnd] == '=': // Go, Pascal
				sepEnd++
			case c == '=' && (text[sepEnd] == '>' || text[sepEnd] == '='): // Ruby/JS hash, comparison
				sepEnd++
			}
		}

		if c == ':' && sepEnd == i+1 && sepEnd < len(text) && text[sepEnd] == ':' {
			continue // `password::`, read at its last colon
		}
		literalOnly := false // the operator or the type asks for a quoted value
		indexed := false     // d["password"] = "x", where a label is as likely
		key, ok := keyBefore(text, i)
		switch {
		case ok && classifyKey(key) != keyNone:
			if c == ':' && text[i-1] == ':' {
				literalOnly = true
			}
			var next int
			if out, next = valueBelow(out, text, key, i, sepEnd, f); next > i {
				i = next - 1
				continue
			}
			if c == ':' && f.has(formatYAML) || f.has(formatIni) {
				// The line is read only for the one name that opens it.
				if cat, ok := secretName(key); ok && opensEntry(text, i+1) {
					if out, next = settingValue(out, text, key, cat, i, sepEnd, f); next > i {
						i = next - 1
						continue
					}
				}
			}
		case c == ':' || sepEnd == i+1:
			if key, ok = operatorName(text, i); ok {
				literalOnly = !f.has(formatMake)
			} else if key, ok = declaredName(text, i, sepEnd); ok {
				literalOnly = true
			} else if key, ok = indexedName(text, i); ok && c == '=' {
				literalOnly, indexed = true, true
			} else if key, ok = nameAbove(text, i); ok && c == ':' && f.has(formatJSON) && classifyKey(key) == keyStrong {
				literalOnly = true
			} else {
				continue
			}
		default:
			continue
		}
		vs, ve, quoted, ok := valueAfter(text, optionLiteral(text, sepEnd), c == ':', f, &open)
		if !ok {
			continue
		}

		val := text[vs:ve]
		if indexed && (!quoted || !holdsSecret(key, val)) {
			continue
		}
		if literalOnly && !quoted && !(credentialLiteral(val) && hasLetterAndDigit(val) && strings.IndexByte(val, '(') < 0) {
			continue
		}
		if !quoted {
			// Trailing punctuation belongs to the surrounding syntax, not to
			// the value. Redacting the comma out of `Password: pwd,` would
			// produce text that no longer parses, and callers do feed our
			// output back through language tooling.
			val = strings.TrimRight(val, ",;)}]")
			ve = vs + len(val)
		}

		tail := text[ve:min(len(text), ve+maxTailLen)]
		if n := strings.IndexByte(tail, '\n'); n >= 0 {
			tail = tail[:n]
		}
		inString := false
		if !quoted && strings.IndexByte(val, '(') < 0 {
			inString = strings.IndexByte(val, '"') >= 0
			val = strings.TrimRight(val, ",;)}]\"'`\\") // and the string around it
			ve = vs + len(val)
		}

		// "=", ":=", "=>" and "==" are assignment or comparison against a
		// literal. A bare ":" is also how English writes a list, which is why
		// the two are held to different standards in plausibleValue.
		assigns := c == '=' || text[sepEnd-1] == '='
		if !quoted && isReference(text, i, sepEnd, val) {
			continue
		}
		if quoted && strings.Trim(val, "\\ \t\r\n") == "" {
			continue // a prompt's `:secret: " \`, continued on the next line
		}

		cat, ok := classifyAssignment(key, val, quoted, assigns, tail)
		if first := firstToken(val); !ok && first != val && hasLetterAndDigit(first) && credentialLiteral(first) {
			cat, ok = classifyAssignment(key, first, quoted, assigns, tail)
		}
		if cat == CategoryHighEntropy && inString && strings.IndexByte(strings.TrimRight(val, "="), '=') >= 0 {
			continue // "Key=smallType/Elem=int32", a name with settings in it
		}
		if ok {
			out = append(out, span{start: vs, end: ve, cat: cat})
			// Resume after the value: a secret must not also be read as a key.
			// Only on a hit — skipping a REJECTED value could step over a real
			// assignment nested inside it, e.g. `note: password=hunter2`.
			i = ve - 1
			if n := len(strings.TrimSuffix(val, ">")); !quoted && n > 1 && (val[n-1] == ':' || val[n-1] == '=') {
				i = vs + n - 2 // "a1b2,password: x": it ends in the name of the next
			}
		}
	}
	return out
}

// operatorName is the name before a '=' or ':' that an operator separates
// from it: `API_TOKEN ?= x`, `password ||= "x"`, `token+: "x"`.
func operatorName(text string, sep int) (string, bool) {
	j := sep
	for j > 0 && sep-j < 3 && strings.IndexByte("?+|:", text[j-1]) >= 0 {
		j--
	}
	if j == sep {
		return "", false
	}
	key, ok := keyBefore(text, j)
	if ok {
		_, ok = secretName(key)
	}
	return key, ok
}

// maxTypeLen bounds the type read between a name and its '='.
const maxTypeLen = 64

// declaredName is the name a declaration gives a type to before its '=':
// `password: String = "x"`, `password | String = "x"`, `password string = "x"`.
// Only a quoted value is looked at, so the walk back is rare.
func declaredName(text string, sep, sepEnd int) (string, bool) {
	if text[sep] != '=' {
		return "", false
	}
	if v := optionLiteral(text, sepEnd); v >= len(text) || strings.IndexByte(" \t\"'`", text[v]) < 0 {
		return "", false
	} else if v = skipBlanks(text, v, len(text)); v >= len(text) || strings.IndexByte("\"'`", text[v]) < 0 {
		return "", false
	}
	accept := func(j int) (string, bool) {
		key, ok := keyBefore(text, j)
		if !ok {
			return "", false
		}
		if _, ok = secretName(key); !ok {
			return "", false
		}
		// `case password: name = "x"` declares nothing.
		at := strings.LastIndex(text[:j], key)
		before := strings.TrimRight(text[max(0, at-maxTypeLen):at], " \t")
		word := before[strings.LastIndexAny(before, " \t\n({,;")+1:]
		return key, !statementWords[word]
	}
	j := sep
	for j > 0 && sep-j < maxTypeLen {
		c := text[j-1]
		if c == '|' && j > 1 && text[j-2] == '|' {
			break // `[ -z "$TOKEN" ] || header="x"`
		}
		if c == ':' || c == '|' {
			if key, ok := accept(j - 1); ok {
				return key, true
			}
		} else if !isKeyByte(c) && strings.IndexByte(" \t<>[]?&'*", c) < 0 {
			break
		}
		j--
	}
	if key, ok := keyBefore(text, sep); ok && key == "string" {
		at := strings.LastIndex(text[:sep], key)
		if at > 0 && (text[at-1] == ' ' || text[at-1] == '\t') {
			return accept(at)
		}
	}
	return "", false
}

var statementWords = wordSet("case", "if", "elif", "while", "when", "and", "or", "not", "in", "else")

// optionLiteral steps over the constructor a value may be wrapped in, when a
// quoted literal follows it: `Some("x")`, `Some "x"`, `Just "x"`.
func optionLiteral(text string, from int) int {
	i := skipBlanks(text, from, len(text))
	if i+5 >= len(text) || text[i] != 'S' && text[i] != 'J' {
		return from
	}
	if w := text[i : i+4]; w != "Some" && w != "Just" {
		return from
	}
	j := skipBlanks(text, i+4, len(text))
	if j < len(text) && text[j] == '(' {
		j = skipBlanks(text, j+1, len(text))
	} else if j == i+4 {
		return from
	}
	if j < len(text) && (text[j] == '"' || text[j] == '\'') {
		return j
	}
	return from
}

// isReference reports an unquoted word that names something else in the code:
// the other side of a comparison (`password == other`), Go's range clause, a
// CSS state (`.password:hover`).
func isReference(text string, sep, sepEnd int, val string) bool {
	val = strings.TrimRight(val, "\"'`") // code quoted in prose
	if sepEnd-sep == 2 && text[sepEnd-1] == '=' && text[sep] == '=' || sep > 0 && text[sep] == '=' && text[sep-1] == '!' {
		for i := 0; i < len(val); i++ {
			if c := val[i]; !isWordByte(c) || c >= '0' && c <= '9' {
				return false
			}
		}
		return true
	}
	if val == "range" {
		return text[sep] == ':' && sepEnd-sep == 2
	}
	if text[sep] == ':' && sepEnd == sep+1 && sepEnd < len(text) && !isSpaceByte(text[sepEnd]) {
		key, _ := keyBefore(text, sep)
		return key != "" && key[0] == '.'
	}
	return false
}

// appendNamedLiterals finds a credential passed BESIDE its name rather than
// assigned to it: two string literals on one line, the first naming a
// credential and a later one holding the value.
//
//	os.getenv("DB_PASSWORD", "hunter22")
//	settings.require("MINIO_SECRET_KEY", current, "dev_pass123")
//	headers.set("X-Api-Token", "4f9c2b7d1e")
//
// The assignment scanner cannot see these: there is no '=' or ':' between the
// name and the value, only a comma, and a default handed to getenv is exactly
// the literal that ends up equal to a real deployment value. The bar on the
// value is deliberately higher than for an assignment — six or more bytes, no
// whitespace, and letters mixed with digits or symbols — because a call can
// pass a credential's name next to ordinary strings ("password", "Password"
// as a label), and a label is not a secret.
func appendNamedLiterals(out []span, text string, f format) []span {
	for ls := 0; ls < len(text); {
		le := strings.IndexByte(text[ls:], '\n')
		if le < 0 {
			le = len(text)
		} else {
			le += ls
		}
		out = namedLiteralsInLine(out, text, ls, le, f)
		ls = le + 1
	}
	return out
}

// appendShellDefaults finds the default inside a shell or compose parameter
// expansion of a credential: ${DB_PASSWORD:-hunter22}, ${API_TOKEN=abc123}.
// The assignment scanner deliberately treats anything containing "${" as a
// template and leaves it alone, which is right for ${DB_PASSWORD} and wrong
// for the default after it: that default is a literal, and in scripts and
// compose files it is very often the real development value.
func appendShellDefaults(out []span, text string) []span {
	// Expansions nest: ${A:-${DB_PASSWORD:-hunter22}}. stack holds those that
	// are open, and from is where the text at hand began, past anything nested.
	type expansion struct {
		name string // "" when it has no default
		from int
	}
	var stack []expansion
	value := func(e expansion, end int) {
		if e.name == "" || e.from >= end {
			return
		}
		whole := text[e.from:end]
		val := strings.Trim(whole, "\"' \t")
		if len(val) < minValueLen || hasPlaceholder(val) || nonSecretWords[strings.ToLower(val)] || isTemplate(val) || isMessage(val) {
			return // a message ("must be set") is prose
		}
		start := e.from + strings.Index(whole, val)
		out = append(out, span{start: start, end: start + len(val), cat: categoryForKey(e.name)})
	}
	for i := 0; i < len(text); i++ {
		if len(stack) == 0 {
			n := strings.Index(text[i:], "${")
			if n < 0 {
				break
			}
			i += n
		}
		top := len(stack) - 1
		switch c := text[i]; {
		case c == '\\' && i+1 < len(text) && text[i+1] == '}':
			i++
		case c == '\n':
			// Cut before its '}': the word is all that is known to be in it.
			for _, e := range stack[top:] {
				value(e, skipWord(text, e.from, i))
			}
			stack = stack[:0]
		case c == '}':
			value(stack[top], i)
			if stack = stack[:top]; top > 0 {
				stack[top-1].from = i + 1
			}
		case c == '$' && i+1 < len(text) && text[i+1] == '{':
			if top >= 0 {
				value(stack[top], i)
			}
			j := i + 2
			for j < len(text) && j-i < maxKeyLen && isKeyByte(text[j]) && text[j] != '.' && text[j] != '-' {
				j++
			}
			e := expansion{from: j}
			k := j
			if k < len(text) && text[k] == ':' {
				k++
			}
			if name := text[i+2 : j]; k < len(text) && (text[k] == '-' || text[k] == '=') {
				if e.from = k + 1; classifyKey(name) == keyStrong {
					e.name = name
				}
			}
			stack = append(stack, e)
			i = e.from - 1
		}
	}
	if n := len(stack); n > 0 {
		value(stack[n-1], skipWord(text, stack[n-1].from, len(text)))
	}
	return out
}

// maxLiteralScan bounds the literals read on one line, so a minified file with
// a megabyte-long line costs a bounded amount.
const maxLiteralScan = 64

func namedLiteralsInLine(out []span, text string, ls, le int, f format) []span {
	named, single := false, false
	var cat Category
	seen, nameAt := 0, 0
	for i := ls; i < le && seen < maxLiteralScan; i++ {
		q := text[i]
		if q == '}' && f.has(formatJSON|formatYAML) {
			if n := skipBlanks(text, i+1, le); n < le && text[n] == ',' {
				named = false // what follows belongs to another object
			}
		}
		if q != '"' && q != '\'' && q != '`' {
			continue
		}
		j := i + 1
		for j < le && text[j] != q {
			if text[j] == '\\' {
				j++
			}
			j++
		}
		if j >= le {
			// Never closed: the rest of the line, if it can be a credential.
			if val := strings.TrimRight(text[i+1:le], " \t\r"); named && credentialLiteral(val) && hasLetterAndDigit(val) {
				out = append(out, span{start: i + 1, end: i + 1 + len(val), cat: cat})
			}
			return out
		}
		seen++
		val := text[i+1 : j]
		switch {
		case f.has(formatJSON|formatYAML) && val == "Secret":
			// the kind of a manifest, whose name follows
		case isCredentialName(val):
			named, cat = true, categoryForKey(val)
			nameAt = seen
			_, single = secretName(val)
			single = single && val[0] != '$' // "$TOKEN" is a use of it: a message may follow
		case named && (credentialLiteral(val) || single && seen == nameAt+1 && follows(text[ls:i]) && strings.ContainsAny(val, " \t0123456789") && holdsSecret("", val)) && (!f.has(formatXML) || holdsValue(text[ls:i])):
			out = append(out, span{start: i + 1, end: j, cat: cat})
		}
		i = j
	}
	return out
}

// follows reports that a literal opened after before is the argument, or the
// value, right after the last one. A phrase of plain words further along is a
// message.
func follows(before string) bool {
	before = strings.TrimRight(before, " \t")
	if before == "" || before[len(before)-1] != ',' {
		return false
	}
	before = strings.TrimRight(before[:len(before)-1], " \t")
	return before != "" && strings.IndexByte("\"'`", before[len(before)-1]) >= 0
}

// holdsValue reports whether a literal in markup, opened after before, may be
// the value that belongs to a name. One in an attribute that says what the
// element is, or which one (type="xs:string", ref="encoder1"), is not.
func holdsValue(before string) bool {
	attr, ok := strings.CutSuffix(strings.TrimRight(before, " \t"), "=")
	if !ok {
		return true
	}
	attr = strings.TrimRight(attr, " \t")
	i := len(attr)
	for i > 0 && (isKeyByte(attr[i-1]) || attr[i-1] == ':') {
		i--
	}
	attr = strings.ToLower(attr[i:])
	return !describingAttributes[attr] && !strings.HasPrefix(attr, "xmlns:")
}

var describingAttributes = wordSet("type", "ref", "class", "id", "for", "xmlns", "xsi:type", "xsi:schemalocation",
	"name", "style", "href", "src", "rel", "role", "lang", "xml:lang", "minoccurs", "maxoccurs", "use", "base",
	"autocomplete", "aria-label", "aria-describedby", "tabindex", "width", "height")

// isCredentialName is a literal that is the NAME of a credential: an
// identifier-shaped string behind a strong keyword ("DB_PASSWORD", "apiKey",
// "X-Auth-Token"). Prose ("token refreshed") has a space and is not one.
func isCredentialName(val string) bool {
	if len(val) < 3 || len(val) > maxKeyLen {
		return false
	}
	for i := 0; i < len(val); i++ {
		if !isKeyByte(val[i]) {
			return false
		}
	}
	return classifyKey(val) == keyStrong
}

// credentialLiteral is a literal that could be a credential value when it
// follows a credential's name on the line. See appendNamedLiterals.
func credentialLiteral(val string) bool {
	if len(val) < 6 || hasPlaceholder(val) || isTemplate(val) {
		return false
	}
	if nonSecretWords[strings.ToLower(val)] || dottedIdentRE.MatchString(val) || looksLikePath(val) {
		return false
	}
	if isPlainURL(val) {
		return false
	}
	var letter, digit, symbol bool
	for i := 0; i < len(val); i++ {
		c := val[i]
		switch {
		case isSpaceByte(c):
			return false
		case c >= '0' && c <= '9':
			digit = true
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			letter = true
		case c == '_', c == '-', c == '.':
		default:
			symbol = true
		}
	}
	return letter && (digit || symbol)
}

// maxKeyLen bounds the backward walk. A 200-character identifier is not a
// credential name, and the bound keeps the scan linear on hostile input.
const maxKeyLen = 80

func isKeyByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '_', c == '-', c == '.', c == '$':
		return true
	}
	return false
}

// keyBefore walks back from a separator to the name being assigned, stepping
// over the punctuation that different syntaxes put in between: a comparison
// operator (password != "x"), whitespace, and one closing quote or bracket
// ("password": x, config[:password] => x).
func keyBefore(text string, sep int) (string, bool) {
	j := sep
	if j > 0 && (text[j-1] == '!' || text[j-1] == '<' || text[j-1] == '>') {
		j--
	}
	for j > 0 && (text[j-1] == ' ' || text[j-1] == '\t') {
		j--
	}
	if j > 0 && (text[j-1] == '"' || text[j-1] == '\'' || text[j-1] == '`' || text[j-1] == ']') {
		j--
		for j > 0 && text[j-1] == '\\' { // JSON in a string: {\"password\": ...}
			j--
		}
	}
	end := j
	for j > 0 && isKeyByte(text[j-1]) && end-j < maxKeyLen {
		j--
	}
	if end == j {
		return "", false
	}
	// A placeholder from an earlier pass looks exactly like a key: the closer
	// walk steps over its ']' and the name walk reads its category, so
	// "pwd=[REDACTED:generic-password] =0001" would treat "generic-password" as
	// a key and redact the next value. FuzzRedact found this; it is the reason
	// idempotence has to be asserted rather than assumed.
	if strings.HasSuffix(text[:j], redactPrefix) && knownCategories[Category(text[j:end])] {
		return "", false
	}
	return text[j:end], true
}

// valueAfter reads the literal following a separator, by the rule in
// valueend.go. A quote that never closes opens a value that runs to the end of
// the line, since excerpts are cut anywhere, unless it is the quote that ends a
// message around the name (`"Password: "`). colon says the separator is one,
// which in YAML makes the value a scalar.
func valueAfter(text string, from int, colon bool, f format, open *quotes) (start, end int, quoted, ok bool) {
	j := from
	for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
		j++
	}
	if j >= len(text) {
		return 0, 0, false, false
	}
	if o := openingQuote(text, j, len(text)); o >= 0 {
		j = o
		q := text[j]
		if strings.HasPrefix(text[j+1:], string([]byte{q, q})) && !(q == '\'' && f.has(formatYAML)) {
			// Python's three quotes.
			end = trimmedLine(text, j+3, len(text))
			if n := strings.Index(text[j+3:end], text[j:j+3]); n >= 0 {
				end = j + 3 + n
			}
			return j + 3, end, true, end > j+3
		}
		if open.closes(text, j, f) {
			// "token=" + t, or `token:` in prose. What is between it and the
			// next quote is still a value if it looks like one.
			end = j + 1
			for end < len(text) && text[end] != q && text[end] != '\n' {
				end++
			}
			if end < len(text) && text[end] == q && !isMessage(text[j:end]) {
				return j + 1, end, true, true
			}
			start, end, quoted, ok = bareValue(text, j+1)
			return start, end, quoted, ok && hasLetterAndDigit(text[start:end])
		}
		read := closingQuote
		if colon && f.has(formatYAML) && opensEntry(text, from) {
			read = scalarEnd
		}
		end, closed := read(text, j, len(text), f)
		if closed && strings.IndexByte(text[j:end], '\n') < 0 {
			return j + 1, end, true, true
		}
		if closed {
			return j + 1, end, true, true // over an escaped line end
		}
		end = trimmedLine(text, j+1, len(text))
		if q == '`' {
			// The first line of a longer text, such as a file in a test.
			return bareValue(text, j+1)
		}
		return j + 1, end, true, end > j+1
	}
	return bareValue(text, j)
}

// bareValue is the word at i.
func bareValue(text string, i int) (start, end int, quoted, ok bool) {
	end = i
	for end < len(text) && !isSpaceByte(text[end]) {
		end++
	}
	return i, end, false, end > i
}

// opensEntry reports that nothing but a name, its dash and its quotes stands
// on the line before the colon at from-1.
func opensEntry(text string, from int) bool {
	i := from - 1
	for i > 0 && from-i < maxKeyLen && text[i-1] != '\n' {
		i--
	}
	if i > 0 && text[i-1] != '\n' {
		return false
	}
	name := strings.Trim(text[i:from-1], " -\"'")
	return name != "" && skipName(name, 0, len(name)) == len(name)
}

func isSpaceByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}
	return false
}

type keyClass int

const (
	keyNone keyClass = iota
	keyWeak
	keyStrong
)

// strongKeywords name things that only ever hold credentials. A literal behind
// one of these is redacted on sight.
var strongKeywords = []string{
	"password", "passwd", "passphrase", "pwd",
	"secret", "token", "credential",
	"apikey", "accesskey", "privatekey", "signingkey", "encryptionkey",
}

// weakKeywords name things that USUALLY hold something harmless — a map key, an
// auth strategy name, a session cookie name. These require entropy corroboration
// before anything is redacted, which is the only role entropy plays here.
var weakKeywords = []string{"key", "auth", "pass", "session", "signature", "cookie", "bearer"}

// keywordStart marks the bytes that begin some keyword above. Most names in
// real code begin no keyword at any offset, and one table lookup per byte
// retires them for the price of a fraction of one substring scan — worth having
// because classifyKey runs once per '=' or ':' in every file served.
var keywordStart = func() (t [256]bool) {
	for _, list := range [][]string{strongKeywords, weakKeywords} {
		for _, w := range list {
			t[w[0]] = true
			t[w[0]-('a'-'A')] = true
		}
	}
	return t
}()

func classifyKey(key string) keyClass {
	possible := false
	for i := 0; i < len(key) && !possible; i++ {
		possible = keywordStart[key[i]]
	}
	if !possible {
		return keyNone
	}
	for _, s := range strongKeywords {
		if keyContains(key, s) {
			return keyStrong
		}
	}
	for _, s := range weakKeywords {
		if keyContains(key, s) {
			return keyWeak
		}
	}
	return keyNone
}

func classifyAssignment(key, val string, quoted, assigns bool, tail string) (Category, bool) {
	class := classifyKey(key)
	if class == keyNone {
		return "", false
	}
	if !plausibleValue(key, val, quoted, assigns, tail) {
		return "", false
	}
	if class == keyStrong {
		return categoryForKey(key), true
	}
	// Weak name: entropy has to earn it, and only above a length floor. A short
	// high-entropy string is just an identifier.
	if len(val) >= minEntropyLen && looksEncoded(val) && shannonEntropy(val) >= entropyFloor {
		return CategoryHighEntropy, true
	}
	return "", false
}

func categoryForKey(key string) Category {
	switch {
	case keyContains(key, "password"), keyContains(key, "passwd"),
		keyContains(key, "passphrase"), keyContains(key, "pwd"):
		return CategoryPassword
	case keyContains(key, "apikey"), keyContains(key, "accesskey"):
		return CategoryAPIKey
	case keyContains(key, "token"):
		return CategoryToken
	default:
		return CategorySecret
	}
}

// keyContains reports whether needle (lower-case) appears in key, folding case
// and ignoring the separators people use interchangeably — so api_key, API-KEY,
// apiKey and api.key are all one thing.
//
// It compares in place rather than normalising into a new string because this
// runs once per '=' or ':' in every file served, and a per-separator allocation
// would put the garbage collector on the hot path.
func keyContains(key, needle string) bool {
	for i := 0; i < len(key); i++ {
		j, k := i, 0
		for ; j < len(key) && k < len(needle); j++ {
			c := key[j]
			if c == '_' || c == '-' || c == '.' || c == '$' {
				continue
			}
			if lowerASCII(c) != needle[k] {
				break
			}
			k++
		}
		if k == len(needle) {
			return true
		}
	}
	return false
}

// plausibleValue decides whether a literal is a credential or a piece of code
// that merely sits next to a credential-shaped name.
//
// This function is the reason the tool is usable. Without it, `password` as a
// struct field, a function parameter, a TypeScript type or a word in a comment
// all become redactions, the output turns to swiss cheese and someone disables
// redaction entirely — which is the actual failure we are guarding against. The
// bar is still deliberately low: when a rule below is a close call it lets the
// redaction happen.
func plausibleValue(key, val string, quoted, assigns bool, tail string) bool {
	if len(val) < minValueLen {
		return false
	}
	if hasPlaceholder(val) {
		return false // wholly or partly redacted already; idempotence
	}
	if isTemplate(val) {
		return false
	}
	if nonSecretWords[strings.ToLower(val)] {
		return false
	}
	// A URL with no "@" carries no credential and is architecture worth
	// showing. The credential-bearing form is caught by the connection-string
	// pattern, which redacts only the password inside it.
	if isPlainURL(val) {
		return false
	}
	if quoted {
		// A quoted literal behind a credential name is the classic secret. No
		// further structural excuse is accepted.
		return true
	}

	// Unquoted values are where code lives, so the checks are stricter.
	switch val[0] {
	case '{', '[', '(', '<', '&', '*', '|', '>':
		if strings.HasPrefix(val, redactPrefix) {
			return true // not one of ours, or hasPlaceholder had said so
		}
		return false // a structure, an expression or a YAML block indicator
	}
	if n := strings.IndexAny(val, "()"); n >= 0 && (val[n] == '(' || !hasLetterAndDigit(val)) {
		return false // a call: os.Getenv("PASSWORD"), config.get(...)
	}
	if dottedIdentRE.MatchString(val) {
		return false // a reference: process.env.PASSWORD, cfg.Password
	}
	if looksLikePath(val) {
		return false // PWD=/home/x, private_key_path=/etc/ssl/key.pem
	}
	if strings.EqualFold(lastSegment(key), val) {
		// `Password: password,` — a variable named after the field it fills.
		// A literal identical to its own key is idiomatic Go/JS/Python, and is
		// how struct literals and keyword arguments are written everywhere.
		return false
	}
	if assigns {
		// "PASSWORD=x" is assignment syntax and nothing else, so what follows
		// on the line is irrelevant — which is what catches command lines like
		// `java -Dpassword=pr0d -jar app.jar`, a genuine leak vector in READMEs
		// and CI config.
		return true
	}
	// A bare ":" is ambiguous with English. An unquoted scalar runs to the end
	// of its line in every format that has unquoted scalars (YAML, properties),
	// so if prose follows, this is prose: "password: must be at least 8
	// characters" is documentation. A trailing comment is still a value.
	return tailIsQuiet(tail)
}

// maxTailLen bounds what is read after a value to tell prose from a comment.
const maxTailLen = 256

func tailIsQuiet(tail string) bool {
	t := strings.TrimLeft(tail, " \t,;)}]")
	switch {
	case t == "":
		return true
	case strings.HasPrefix(t, "#"), strings.HasPrefix(t, "//"), strings.HasPrefix(t, "/*"),
		strings.HasPrefix(t, "--"), strings.HasPrefix(t, "<!--"):
		return true
	}
	return false
}

// isTemplate spots values that are shaped like a placeholder rather than a
// secret: ${DB_PASSWORD}, {{ .Values.password }}, $PASSWORD, <your-key-here>,
// ****, xxxxxxxx. These are what a repository contains INSTEAD of a secret, and
// redacting them hides the wiring while protecting nothing.
func isTemplate(val string) bool {
	if val == "" {
		return true
	}
	if isReferenceTo(val) {
		return true
	}
	if val[0] == '<' && val[len(val)-1] == '>' {
		return true
	}
	for i := 1; i < len(val); i++ {
		if val[i] != val[0] {
			return false
		}
	}
	return true // every byte identical: ****, xxxx, ......
}

// nonSecretWords are literals that appear behind credential names in every
// codebase and are never credentials: booleans, nulls, and the type names from
// schemas and interface declarations.
var nonSecretWords = func() map[string]bool {
	m := make(map[string]bool)
	for _, w := range []string{
		"true", "false", "null", "nil", "none", "nan", "undefined", "undef",
		"empty", "unset", "n/a", "na", "yes", "no", "on", "off", "auto",
		"required", "optional", "todo", "tbd", "fixme", "unknown",
		"string", "str", "text", "number", "int", "integer", "long", "float",
		"double", "bool", "boolean", "any", "object", "array", "list", "map",
		"dict", "varchar", "byte", "bytes", "char", "date", "datetime",
		"timestamp", "uuid", "guid", "void", "self", "this", "default",
		"example", "sample", "dummy", "placeholder", "redacted", "hidden",
		"masked", "omitted", "value", "input", "output", "type",
	} {
		m[w] = true
	}
	return m
}()

func looksLikePath(val string) bool {
	if strings.HasPrefix(val, "./") || strings.HasPrefix(val, "../") || strings.HasPrefix(val, "~/") {
		return true
	}
	// An absolute path with more than one component. A password could in
	// principle look like this; a filesystem path almost always does.
	return val[0] == '/' && strings.Count(val, "/") >= 2 && !strings.Contains(val, ":")
}

func lastSegment(key string) string {
	if i := strings.LastIndexAny(key, "._-$"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// looksEncoded reports whether val is drawn from an encoding alphabet — base64,
// base64url or hex — which every machine-generated credential is and most
// English words, paths and identifiers are not.
func looksEncoded(val string) bool {
	var letters, digits int
	for i := 0; i < len(val); i++ {
		c := val[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			letters++
		case c >= '0' && c <= '9':
			digits++
		case c == '+', c == '/', c == '=', c == '_', c == '-':
		default:
			return false
		}
	}
	// Both classes present: "supersecretpassphrase" is not an encoded blob, and
	// neither is a decimal literal.
	return letters > 0 && digits > 0
}

// shannonEntropy returns bits per byte. Uniform base64 sits near 5-6, hex near
// 4, English prose near 3-4 — which is precisely why this number is never
// allowed to decide anything on its own.
func shannonEntropy(s string) float64 {
	if s == "" {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	var h float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

// posTracker converts ascending byte offsets to 1-indexed line and 0-indexed
// column in a single amortised pass. Findings are sorted, so the scan never
// rewinds; the clean path never constructs one at all.
type posTracker struct {
	text      string
	off       int
	line      int
	lineStart int
}

func (p *posTracker) reset(text string) {
	p.text, p.off, p.line, p.lineStart = text, 0, 1, 0
}

func (p *posTracker) at(off int) (line, col int) {
	for ; p.off < off; p.off++ {
		if p.text[p.off] == '\n' {
			p.line++
			p.lineStart = p.off + 1
		}
	}
	return p.line, off - p.lineStart
}
