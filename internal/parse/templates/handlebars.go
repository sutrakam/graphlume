package templates

import "bytes"

var hbsKeywords = keywordSet("else this true false null undefined as")

// Handlebars reads the names a Handlebars mustache uses: `{{title}}`,
// `{{#each items}}`, `{{formatDate created "short"}}`, `{{#if user.admin}}`.
// The first word of a mustache that has arguments, or of a block opener, is a
// helper call; every other path is a read of the context, and only the first
// segment of a path names data (`user.name` reads user). Comments, partials,
// closing tags, string literals, `@data` variables and hash keys are not
// names. The context type is chosen where the template is rendered, so a use
// has no owner.
func Handlebars(_ string, src []byte) []Use {
	var out []Use
	for i := 0; i+1 < len(src); i++ {
		if src[i] != '{' || src[i+1] != '{' {
			continue
		}
		start := i + 2
		for start < len(src) && src[start] == '{' {
			start++
		}
		end := bytes.Index(src[start:], []byte("}}"))
		if end < 0 {
			break
		}
		body := src[start : start+end]
		i = start + end + 1
		n := 0
		for n < len(body) && (body[n] == '~' || body[n] == ' ' || body[n] == '\t' || body[n] == '\r' || body[n] == '\n') {
			n++
		}
		block := false
		if n < len(body) {
			switch body[n] {
			case '!', '>', '/':
				continue // comment, partial, closing tag
			case '#', '^':
				block = true
				n++
				if n < len(body) && body[n] == '>' {
					continue // partial block
				}
			case '&':
				n++
			}
		}
		word := 0
		for j := n; j < len(body); j++ {
			c := body[j]
			switch {
			case c == '"' || c == '\'':
				j++
				for j < len(body) && body[j] != c {
					if body[j] == '\\' {
						j++
					}
					j++
				}
			case c == '(' || c == ')' || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '~':
				// separators; a sub-expression's head is a helper too
				if c == '(' {
					word = 0
				}
			case isIdentStart(c) && (j == 0 || !isIdentByte(body[j-1])) && (j == 0 || (body[j-1] != '.' && body[j-1] != '@')):
				k := j
				for k < len(body) && (isIdentByte(body[k]) || body[k] == '-') {
					k++
				}
				name := string(body[j:k])
				// Hash key (`key=value`) is not a name.
				if k < len(body) && body[k] == '=' {
					j = k
					continue
				}
				// Skip the rest of a dotted path.
				e := k
				for e+1 < len(body) && (body[e] == '.' || body[e] == '/') && isIdentStart(body[e+1]) {
					e++
					for e < len(body) && isIdentByte(body[e]) {
						e++
					}
				}
				j = e - 1
				word++
				if hbsKeywords[name] {
					continue
				}
				kind := KindMember
				if word == 1 && (block || hasArgs(body, e)) {
					kind = KindCall
				}
				l, cc := lineCol(src, start+k-len(name))
				out = append(out, Use{Name: name, Kind: kind, Line: l, Col: cc})
			}
		}
	}
	return out
}

// hasArgs reports whether anything but a closing paren follows off in body.
func hasArgs(body []byte, off int) bool {
	rest := bytes.TrimSpace(body[min(off, len(body)):])
	rest = bytes.TrimRight(rest, "~) \t\r\n")
	return len(rest) > 0
}
