package security

import "strings"

// Credentials in XML and HTML: the text of an element named for one, the text
// or the value attribute of an element that names one in an attribute, and
// the value that follows a name in a pair of elements.

// maxTagLen bounds the text read for the end of a tag.
const maxTagLen = 1 << 16

// appendElements finds <password>hunter2</password> in text of any kind. It
// starts from the closing tags, which are rare outside markup.
func appendElements(out []span, text string) []span {
	gt, lt := -1, -1 // the last '>' before p, and the last '<' before that
	cdata := -1      // the last CDATA mark before p
	for base := 0; ; {
		p := strings.Index(text[base:], "</")
		if p < 0 {
			return out
		}
		p += base
		if n := strings.LastIndexByte(text[base:p], '>'); n >= 0 {
			gt = base + n
			lt = strings.LastIndexByte(text[:gt], '<')
		}
		from := max(0, base-len(cdataOpen))
		if n := strings.LastIndex(text[from:p], cdataOpen); n >= 0 {
			cdata = from + n
		}
		base = p + 2
		e := base
		for e < len(text) && e-base < maxKeyLen && (isKeyByte(text[e]) || text[e] == ':') {
			e++
		}
		tag := text[base:e]
		cat, ok := secretName(localName(tag))
		if !ok {
			continue
		}
		if gt < 0 {
			continue
		}
		open, vs := gt, gt+1
		from = lt
		if strings.HasSuffix(text[:p], "]]>") {
			if cdata <= 0 || text[cdata-1] != '>' {
				continue
			}
			open, vs = cdata-1, cdata
			from = strings.LastIndexByte(text[:open], '<')
		}
		if from < 0 || !strings.HasPrefix(text[from+1:open+1], tag) {
			continue
		}
		if s, ok := elementText(text, vs, p, localName(tag), false); ok {
			s.cat = cat
			out = append(out, s)
		}
	}
}

const cdataOpen = "<![CDATA["

// elementText is the credential text[vs:ve] holds, without the white space
// and the CDATA mark around it. labelled
// is for an element that translations are written in
// (<string name="password">Passwort</string>): one word then has to look like
// a credential.
func elementText(text string, vs, ve int, name string, labelled bool) (span, bool) {
	body := strings.TrimSpace(text[vs:ve])
	vs += strings.Index(text[vs:ve], body)
	if rest, ok := strings.CutPrefix(body, cdataOpen); ok {
		body = strings.TrimSuffix(rest, "]]>")
		vs += len(cdataOpen)
	}
	if body == "" || strings.ContainsAny(body, "\r\n<") || !holdsSecret(name, body) {
		return span{}, false
	}
	if body[0] == '{' && body[len(body)-1] == '}' && !strings.ContainsAny(body, "=/+") {
		return span{}, false // {password}: a component's expression
	}
	if strings.ContainsAny(body, " \t") {
		return span{start: vs, end: vs + len(body), structured: true}, true
	}
	if strings.ContainsAny(body, "()") || isCodeName(body) {
		return span{}, false
	}
	if labelled && (!credentialLiteral(strings.TrimRight(body, ":?!.*")) || !hasLetterAndDigit(body) && !isASCII(body)) {
		return span{}, false
	}
	return span{start: vs, end: vs + len(body), structured: true}, true
}

// isCodeName is a dotted name such as process.env.PASSWORD. With a digit in it
// it could as well be a password with a dot.
func isCodeName(s string) bool { return dottedIdentRE.MatchString(s) && !hasLetterAndDigit(s) }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func localName(tag string) string {
	return tag[strings.LastIndexByte(tag, ':')+1:]
}

// appendMarkup reads a markup file tag by tag, for the forms that need more
// than the element's own name:
//
//	<string name="api_token">x</string>
//	<add key="ApiToken" value="x"/>
//	<property><name>db.password</name><value>x</value></property>
//	<key>Password</key><string>x</string>
func appendMarkup(out []span, text string) []span {
	var named string // the credential the open element's attribute names
	var last string  // the credential the last <name> or <key> element named
	var tag string
	textFrom := -1
	for i := 0; i < len(text); {
		lt := strings.IndexByte(text[i:], '<')
		if lt < 0 {
			break
		}
		lt += i
		if strings.HasPrefix(text[lt:], "<!--") {
			n := strings.Index(text[lt:], "-->")
			if n < 0 {
				break
			}
			i, textFrom = lt+n+3, -1
			continue
		}
		if strings.HasPrefix(text[lt:], cdataOpen) {
			n := strings.Index(text[lt:], "]]>")
			if n < 0 {
				break
			}
			i = lt + n + 3
			continue // still inside the element's text
		}
		end := tagEnd(text, lt)
		if end < 0 {
			i = lt + 1
			continue
		}
		i = end
		if closing := text[lt+1] == '/'; closing {
			if textFrom >= 0 {
				body := strings.TrimSpace(text[textFrom:lt])
				switch {
				case isPairName(tag) || strings.EqualFold(tag, "key"):
					last = ""
					if _, ok := secretName(body); ok && isCredentialName(body) {
						last = body
					}
				case named != "":
					out = appendElementText(out, text, textFrom, lt, named, strings.EqualFold(tag, "string") || strings.EqualFold(tag, "item"))
				case last != "" && (strings.EqualFold(tag, "value") || strings.EqualFold(tag, "string")):
					out = appendElementText(out, text, textFrom, lt, last, false)
					last = ""
				}
			}
			textFrom = -1
			if !strings.EqualFold(tag, "value") {
				named = ""
			}
			continue
		}
		e := lt + 1
		for e < end && (isKeyByte(text[e]) || text[e] == ':') {
			e++
		}
		opened := localName(text[lt+1 : e])
		name, value := pairAttributes(text, e, end)
		// <property name="password"><value>x</value></property>
		if name == "" && strings.EqualFold(opened, "value") {
			name = named
		}
		if tag, named = opened, name; name != "" && value.end > value.start &&
			!strings.ContainsAny(text[value.start:value.end], "\r\n()") &&
			!isCodeName(text[value.start:value.end]) && holdsSecret(name, text[value.start:value.end]) {
			value.cat = categoryForKey(name)
			out = append(out, value)
		}
		textFrom = end
		if text[end-2] == '/' {
			textFrom, named = -1, ""
		}
	}
	return out
}

func appendElementText(out []span, text string, vs, ve int, name string, labelled bool) []span {
	if s, ok := elementText(text, vs, ve, name, labelled); ok {
		s.cat = categoryForKey(name)
		out = append(out, s)
	}
	return out
}

// tagEnd is the offset after the '>' that closes the tag at lt, or -1 when
// what follows '<' is not a tag.
func tagEnd(text string, lt int) int {
	if lt+1 >= len(text) || !isWordByte(text[lt+1]) && text[lt+1] != '/' {
		return -1
	}
	var quote byte
	for i := lt + 1; i < len(text) && i-lt < maxTagLen; i++ {
		switch c := text[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		case c == '<':
			return -1
		}
	}
	return -1
}

func isPairName(name string) bool {
	switch strings.ToLower(name) {
	case "name", "parametername", "parameterkey":
		return true
	}
	return false
}

func isPairValue(name string) bool {
	switch strings.ToLower(name) {
	case "value", "parametervalue":
		return true
	}
	return false
}

// pairAttributes reads a tag's attributes for one that names a credential and
// for the value beside it.
func pairAttributes(text string, i, end int) (name string, value span) {
	for i < end {
		for i < end && !isKeyByte(text[i]) {
			i++
		}
		ns := i
		i = skipName(text, i, end)
		attr := text[ns:i]
		for i < end && isSpaceByte(text[i]) {
			i++
		}
		if i >= end || text[i] != '=' {
			continue
		}
		i++
		for i < end && isSpaceByte(text[i]) {
			i++
		}
		if i >= end || text[i] != '"' && text[i] != '\'' {
			continue
		}
		n := strings.IndexByte(text[i+1:end], text[i])
		if n < 0 {
			break
		}
		vs, ve := i+1, i+1+n
		i = ve + 1
		switch {
		case isPairName(attr), strings.EqualFold(attr, "key"), strings.EqualFold(attr, "id"):
			if _, ok := secretName(text[vs:ve]); ok && isCredentialName(text[vs:ve]) {
				name = text[vs:ve]
			}
		case isPairValue(attr):
			value = span{start: vs, end: ve, structured: true}
		}
	}
	return name, value
}
