package security

import "strings"

// Credentials that YAML and JSON put beside their name instead of behind it:
// Kubernetes' `name: DB_PASSWORD` with a sibling `value:`, and every entry of
// a Secret's data and stringData, whose names need not say anything.

// manifestSecret reports text that may hold a Kubernetes Secret.
func manifestSecret(text string) bool {
	return strings.Contains(text, "Secret") && strings.Contains(text, "kind")
}

// manifestPair reports text with a `value:` entry, quoted or not.
func manifestPair(text string) bool {
	return strings.Contains(text, "alue") && containsAny(text, "alue:", `alue":`, "alue':", `alue" :`)
}

// yamlLine is one line of block YAML: where its text begins, the column of
// the mapping it belongs to (past any "- "), and its key and value.
type yamlLine struct {
	start, end     int // the line without its indentation and terminator
	raw            int // columns of white space before the text
	indent         int // the column after "- "
	item           bool
	blank          bool // empty or a comment
	key            string
	valueAt        int // where the value starts; end when there is none
	documentMarker bool
}

func yamlLines(text string) []yamlLine {
	lines := make([]yamlLine, 0, strings.Count(text, "\n")+1)
	for ls := 0; ls < len(text); {
		le, next := lineAt(text, ls)
		i := ls
		for i < le && text[i] == ' ' {
			i++
		}
		l := yamlLine{start: i, end: le, raw: i - ls, valueAt: le}
		switch {
		case i == le || text[i] == '#':
			l.blank = true
		case strings.HasPrefix(text[i:le], "---") && i == ls:
			l.documentMarker = true
		default:
			for i+1 < le && text[i] == '-' && text[i+1] == ' ' {
				l.item = true
				for i++; i < le && text[i] == ' '; {
					i++
				}
			}
			l.key, l.valueAt = yamlKey(text, i, le)
		}
		l.indent = i - ls
		lines = append(lines, l)
		ls = next
	}
	return lines
}

// yamlKey reads `key:` or `"key":` at i.
func yamlKey(text string, i, le int) (key string, valueAt int) {
	s := i
	var e int
	if i < le && (text[i] == '"' || text[i] == '\'') {
		n := strings.IndexByte(text[i+1:le], text[i])
		if n < 0 {
			return "", le
		}
		s, e = i+1, i+1+n
		i = e + 1
	} else {
		for i < le && text[i] != ':' && text[i] != ' ' && text[i] != '{' && text[i] != ',' {
			i++
		}
		e = i
	}
	if i >= le || text[i] != ':' || i+1 < le && text[i+1] != ' ' && text[i+1] != '\t' {
		return "", le
	}
	return text[s:e], skipBlanks(text, i+1, le)
}

// scalar is the value of a line: without quotes, a trailing comma or comment,
// a tag or an anchor. block says the value is on the lines that follow.
func (l yamlLine) scalar(text string) (vs, ve int, block, quoted bool) {
	i := l.valueAt
	for i < l.end && (text[i] == '!' || text[i] == '&') {
		i = skipBlanks(text, skipWord(text, i, l.end), l.end)
	}
	if i >= l.end {
		return i, i, false, false
	}
	switch text[i] {
	case '|', '>':
		return i, i, true, false
	case '*':
		return i, i, false, false
	case '"', '\'':
		e, closed := scalarEnd(text, i, l.end, formatYAML)
		if closed {
			return i + 1, e, false, true
		}
		return i + 1, trimmedLine(text, i+1, l.end), true, true
	}
	e := l.end
	for j := i + 1; j < e; j++ {
		if text[j] == '#' && isSpaceByte(text[j-1]) {
			e = j
		}
	}
	return i, i + len(strings.TrimRight(text[i:e], " \t,")), false, false
}

// appendManifests reads block YAML, and the JSON-like flow maps inside it.
func appendManifests(out []span, text string, f format) []span {
	secret, pair := manifestSecret(text), manifestPair(text)
	if !secret && !pair {
		return out
	}
	lines := yamlLines(text)
	done, doneCol := -1, -1 // the last Secret's lines, so it is read once
	for i, l := range lines {
		if l.key == "" {
			continue
		}
		if secret && l.key == "kind" {
			if s, e, _, _ := l.scalar(text); text[s:e] == "Secret" && (i > done || l.indent != doneCol) {
				out, done = secretManifest(out, text, lines, i)
				doneCol = l.indent
			}
			continue
		}
		if pair && (isPairName(l.key) || strings.EqualFold(l.key, "key")) {
			s, e, _, _ := l.scalar(text)
			if name := text[s:e]; isCredentialName(name) {
				if _, ok := secretName(name); ok {
					out = pairedValue(out, text, lines, i, name, f)
				}
			}
		}
	}
	if f.has(formatYAML) {
		for ls := 0; ls < len(text); {
			le, next := lineAt(text, ls)
			if n := strings.IndexByte(text[ls:le], '{'); n >= 0 && pair && manifestPair(text[ls:le]) {
				out = appendObjects(out, text, ls+n, le, false, formatYAML)
			}
			ls = next
		}
	}
	return out
}

// mapping is the lines of the block mapping line at belongs to, at most reach
// lines away from it.
func mapping(lines []yamlLine, at, reach int) (first, last int) {
	col := lines[at].indent
	inside := func(l yamlLine) bool {
		return l.blank || !l.documentMarker && l.indent >= col && (!l.item || l.raw >= col)
	}
	first, last = at, at
	for !lines[first].item || lines[first].indent != col {
		if first == 0 || at-first >= reach {
			break
		}
		// The mapping's first line is the one that carries its dash.
		if up := lines[first-1]; !inside(up) && (up.documentMarker || !up.item || up.indent != col) {
			break
		}
		first--
	}
	for last+1 < len(lines) && last-at < reach && inside(lines[last+1]) {
		last++
	}
	return first, last
}

// secretManifest redacts every value under data and stringData of the Secret
// whose kind is on line at, and returns the last line of its mapping.
func secretManifest(out []span, text string, lines []yamlLine, at int) ([]span, int) {
	first, last := mapping(lines, at, len(lines))
	col := lines[at].indent
	for i := first; i <= last; i++ {
		l := lines[i]
		if l.blank || l.indent != col || l.key != "data" && l.key != "stringData" {
			continue
		}
		if l.valueAt < l.end && text[l.valueAt] == '{' {
			out = appendObjects(out, text, l.valueAt, flowEnd(text, l.valueAt), true, formatYAML)
			continue
		}
		entries := -1
		for i++; i <= last; i++ {
			c := lines[i]
			if c.blank && (entries < 0 || c.raw <= entries) {
				continue
			}
			if !c.blank && c.raw <= col {
				break
			}
			if entries < 0 {
				entries = c.raw
			}
			if c.raw > entries || c.key == "" {
				out = appendManifestValue(out, text, c.start, c.end)
				continue
			}
			s, e, _, _ := c.scalar(text)
			out = appendManifestValue(out, text, s, e)
		}
		i--
	}
	return out, last
}

// appendManifestValue redacts one line's part of a Secret's value whatever it
// looks like. A template's expression, and what an earlier pass left, stay.
func appendManifestValue(out []span, text string, vs, ve int) []span {
	val := strings.TrimRight(text[vs:ve], " \t")
	if hasPlaceholder(val) {
		return appendAround(out, text, vs, vs+len(val), CategorySecret)
	}
	if val == "" || isWhollyReference(val) {
		return out
	}
	return append(out, span{start: vs, end: vs + len(val), cat: CategorySecret, structured: true})
}

// pairedValue redacts the `value:` beside the name on line at.
func pairedValue(out []span, text string, lines []yamlLine, at int, name string, f format) []span {
	first, last := mapping(lines, at, maxPairDistance)
	col := lines[at].indent
	for i := first; i <= last; i++ {
		l := lines[i]
		if l.blank || l.indent != col || !isPairValue(l.key) {
			continue
		}
		s, e, block, quoted := l.scalar(text)
		val := text[s:e]
		if block && !quoted {
			// value: |
			//   hunter2
			for j := i + 1; j <= last && (lines[j].blank || lines[j].raw > col); j++ {
				body := strings.TrimRight(text[lines[j].start:lines[j].end], " \t")
				if configValue(name, body) {
					out = append(out, span{start: lines[j].start, end: lines[j].start + len(body), cat: categoryForKey(name), structured: true})
				}
			}
			continue
		}
		if !pairValueAccepted(name, val, quoted, f) {
			continue
		}
		out = append(out, span{start: s, end: e, cat: categoryForKey(name), structured: true})
	}
	return out
}

// maxPairDistance is how many lines apart a name and its value may be.
const maxPairDistance = 16

// pairValueAccepted holds a value to configValue, and one with no quotes, in
// text not known to be configuration, to looking like a credential: it may be
// a variable.
func pairValueAccepted(name, val string, quoted bool, f format) bool {
	if !configValue(name, val) {
		return false
	}
	if quoted {
		return true
	}
	return plausibleValue(name, val, false, true, "") && (f.has(formatYAML|formatJSON) || credentialLiteral(val))
}

// flowEnd is the offset after the bracket that closes the flow collection at
// open, quotes respected, or the text's end.
func flowEnd(text string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(text); i++ {
		switch c := text[i]; {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// objectFrame is one open object or array while JSON is read.
type objectFrame struct {
	parentKey string // the key this value stands behind
	key       string // the key read last
	name      string // the credential a name entry names
	value     span
	quoted    bool
	secret    bool   // kind: Secret
	values    []span // the frame's own string values, kept while it may be data
	data      []span // what its data and stringData held
}

// appendObjects reads JSON, JSON5 and YAML flow maps in text[from:to] for the
// two forms above. all redacts every value: a Secret's data written inline.
// f says how a single quote is
// escaped. It is a tokenizer, not a parser: text cut anywhere still reads.
func appendObjects(out []span, text string, from, to int, all bool, f format) []span {
	stack := []objectFrame{{}}
	top := func() *objectFrame { return &stack[len(stack)-1] }
	closeFrame := func() {
		f := *top()
		stack = stack[:len(stack)-1]
		if f.name != "" && f.value.end > f.value.start &&
			pairValueAccepted(f.name, text[f.value.start:f.value.end], f.quoted, formatJSON) {
			f.value.cat = categoryForKey(f.name)
			out = append(out, f.value)
		}
		if f.secret {
			for _, s := range f.data {
				out = appendManifestValue(out, text, s.start, s.end)
			}
		}
		if len(stack) > 0 && isSecretData(f.parentKey) {
			top().data = append(top().data, f.values...)
		}
	}
	scalar := func(s span, quoted bool) {
		f := top()
		val := text[s.start:s.end]
		if all {
			out = appendManifestValue(out, text, s.start, s.end)
			return
		}
		if isSecretData(f.parentKey) {
			f.values = append(f.values, s)
		}
		switch {
		case f.key == "kind":
			f.secret = f.secret || val == "Secret"
		case isPairName(f.key) || strings.EqualFold(f.key, "key"):
			if _, ok := secretName(val); ok && isCredentialName(val) {
				f.name = val
			}
		case isPairValue(f.key):
			s.structured = true
			f.value, f.quoted = s, quoted
		}
	}
	for i := from; i < to; {
		c := text[i]
		switch {
		case c == '[' && strings.HasPrefix(text[i:to], redactPrefix):
			// What an earlier pass left where a bare value was.
			if end, _, ok := placeholderAt(text[:to], i); ok {
				i = end
				continue
			}
			i++
			continue
		case c == '{' || c == '[':
			stack = append(stack, objectFrame{parentKey: top().key})
			i++
			continue
		case c == '}' || c == ']':
			if len(stack) > 1 {
				closeFrame()
			}
			i++
			continue
		case c == ',':
			top().key = ""
			i++
			continue
		case c == ':' || isSpaceByte(c):
			i++
			continue
		case c == '/' && i+1 < to && text[i+1] == '/':
			i, _ = lineAt(text[:to], i)
			continue
		}
		s, quoted := span{start: i, end: i}, false
		if c == '"' || c == '\'' {
			j := i + 1
			for j < to && text[j] != '\n' {
				if text[j] == '\\' && (c == '"' || !f.has(formatYAML)) {
					j++
				} else if text[j] == c {
					if c != '\'' || j == i+1 || j+1 >= to || text[j+1] != c {
						break
					}
					j++ // YAML's doubled quote
				}
				j++
			}
			j = min(j, to)
			s, quoted = span{start: i + 1, end: j}, true
			i = min(j+1, to)
		} else {
			for i < to && strings.IndexByte(",}]\n", text[i]) < 0 && (text[i] != ':' || i+1 < to && !isSpaceByte(text[i+1]) && text[i+1] != '"') {
				i++
			}
			s.end = s.start + len(strings.TrimRight(text[s.start:i], " \t\r"))
			i = max(i, s.start+1)
		}
		k := i
		for k < to && isSpaceByte(text[k]) {
			k++
		}
		if k < to && text[k] == ':' && top().key == "" {
			top().key = text[s.start:s.end]
			i = k + 1
			continue
		}
		scalar(s, quoted)
	}
	for len(stack) > 0 {
		closeFrame()
	}
	return out
}

func isSecretData(key string) bool { return key == "data" || key == "stringData" }
