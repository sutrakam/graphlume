package security

import "strings"

// maskHCLValues replaces every value literal in HCL text — a quoted string's
// literal text, a heredoc's body, a number — with ValuePlaceholder, and
// reports how many it replaced.
//
// What is kept is what says what the configuration IS, never what it is set
// to: block keywords and their labels (`resource "aws_instance" "web"`),
// attribute and object keys (`DB_PASSWORD =`, `"Content-Type" =`),
// references and function calls (`var.region`, `jsonencode(...)`), the
// interpolations inside a template (`"${local.prefix}-sg"` keeps
// `${local.prefix}`), true, false and null, comments, and a traversal index
// (`aws_instance.web[0]`).
//
// One pass, no backtracking beyond finding where a string ends, and every
// line of the input is a line of the output, so line numbers in the index are
// the file's. Nesting (a string inside an interpolation inside a string) is
// tracked on an explicit stack, never by recursion, so hostile input cannot
// exhaust the goroutine stack.
func maskHCLValues(src string) (string, int) {
	m := &hclMasker{src: src}
	m.out.Grow(len(src))
	m.run()
	return m.out.String(), m.masked
}

type hclMasker struct {
	src    string
	out    strings.Builder
	masked int
}

// hclFrame is one context the lexer is inside. The bottom frame is the file's
// top level; a quoted template being masked pushes a string frame, and an
// interpolation inside it pushes a code frame.
type hclFrame struct {
	str bool
	// depth counts the braces opened inside an interpolation since it began,
	// so its closing brace can be told from an object's.
	depth int
	// lit is true while a string frame's current run of literal text has had
	// its placeholder written.
	lit bool
}

func (m *hclMasker) run() {
	src := m.src
	stack := []hclFrame{{}}
	// brackets is the top level's open { [ (, for telling an object key from
	// a value.
	var brackets []byte
	// lineStart: nothing but space since the last newline. header: every
	// token on this line so far has been an identifier or a label, so a string
	// here is a block label. elemStart: the next token begins an element of
	// the innermost bracket, which is where an object key is written.
	lineStart, header, elemStart := true, false, true

	for i := 0; i < len(src); {
		c := src[i]
		if c == '\n' {
			// HCL ends a quoted template at the line; so does this lexer, from
			// any depth, which keeps every line its own.
			stack = stack[:1]
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = true, false, true
			continue
		}
		top := &stack[len(stack)-1]

		if top.str {
			switch {
			case c == '"':
				m.out.WriteByte(c)
				stack = stack[:len(stack)-1]
				i++
			case (c == '$' || c == '%') && strings.HasPrefix(src[i+1:], string(c)+"{"):
				m.literal(top) // $${ and %%{ are a literal ${ and %{
				i += 3
			case (c == '$' || c == '%') && strings.HasPrefix(src[i+1:], "{"):
				m.out.WriteString(src[i : i+2])
				top.lit = false
				stack = append(stack, hclFrame{})
				i += 2
			case c == '\\' && i+1 < len(src) && src[i+1] != '\n':
				m.literal(top)
				i += 2
			default:
				m.literal(top)
				i++
			}
			continue
		}

		inInterp := len(stack) > 1
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			m.out.WriteByte(c)
			i++
			continue
		case !inInterp && (c == '#' || (c == '/' && strings.HasPrefix(src[i:], "//"))):
			// Not inside an interpolation: there a `#` is read as text, the way
			// hclStringEnd reads it, so the two agree on where a string ends.
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			m.out.WriteString(src[i : i+end])
			i += end
			continue
		case !inInterp && c == '/' && strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				m.out.WriteString(src[i:])
				return
			}
			m.out.WriteString(src[i : i+2+end+2])
			i += 2 + end + 2
			continue
		case c == '"':
			end := hclStringEnd(src, i)
			keep := !inInterp && (header ||
				(elemStart && len(brackets) > 0 && brackets[len(brackets)-1] == '{' && hclKeyFollows(src, end)))
			if keep {
				m.out.WriteString(src[i:end])
				i = end
			} else {
				m.out.WriteByte(c)
				stack = append(stack, hclFrame{str: true})
				i++
			}
			lineStart, elemStart = false, false
			continue
		case c == '<' && !inInterp && strings.HasPrefix(src[i:], "<<"):
			if tag, body, ok := hclHeredocOpen(src, i); ok {
				m.out.WriteString(src[i:body])
				i = m.heredoc(tag, body)
				lineStart, header, elemStart = true, false, true
				continue
			}
		case c >= '0' && c <= '9' && !hclInWord(src, i) && !hclIndex(src, i):
			m.out.WriteString(`"` + ValuePlaceholder + `"`)
			m.masked++
			i = hclNumberEnd(src, i)
			lineStart, header, elemStart = false, false, false
			continue
		case hclIdentStart(c):
			j := i + 1
			for j < len(src) && hclIdentByte(src[j]) {
				j++
			}
			m.out.WriteString(src[i:j])
			if lineStart && !inInterp {
				header = true
			}
			i = j
			lineStart, elemStart = false, false
			continue
		case c == '{' || c == '[' || c == '(':
			if inInterp {
				if c == '{' {
					top.depth++
				}
			} else {
				brackets = append(brackets, c)
			}
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, true
			continue
		case c == '}' && inInterp && top.depth == 0:
			m.out.WriteByte(c)
			stack = stack[:len(stack)-1] // back into the template
			i++
			continue
		case c == '}' || c == ']' || c == ')':
			if inInterp {
				if c == '}' {
					top.depth--
				}
			} else if len(brackets) > 0 {
				brackets = brackets[:len(brackets)-1]
			}
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, false
			continue
		case c == ',':
			m.out.WriteByte(c)
			i++
			lineStart, header, elemStart = false, false, true
			continue
		}
		m.out.WriteByte(c)
		i++
		lineStart, header, elemStart = false, false, false
	}
}

// literal writes the placeholder for a string frame's run of literal text,
// once per run.
func (m *hclMasker) literal(f *hclFrame) {
	if f.lit {
		return
	}
	f.lit = true
	m.out.WriteString(ValuePlaceholder)
	m.masked++
}

// heredoc masks the body of a heredoc that starts at body, keeping its
// terminator line, and returns the index after it. The body's lines stay
// lines: the first carries the placeholder, the rest are left empty.
func (m *hclMasker) heredoc(tag string, body int) int {
	src := m.src
	first := true
	for pos := body; pos < len(src); {
		end := strings.IndexByte(src[pos:], '\n')
		next := len(src)
		if end >= 0 {
			end += pos
			next = end + 1
		} else {
			end = len(src)
		}
		line := src[pos:end]
		if strings.TrimSpace(line) == tag {
			m.out.WriteString(src[pos:next])
			return next
		}
		if first && strings.TrimSpace(line) != "" {
			m.out.WriteString(ValuePlaceholder)
			m.masked++
			first = false
		}
		if strings.HasSuffix(line, "\r") {
			m.out.WriteByte('\r')
		}
		if next > end {
			m.out.WriteByte('\n')
		}
		pos = next
	}
	return len(src)
}

// hclStringEnd is the index just past the quoted template opening at i,
// following the interpolations inside it, which may hold strings of their
// own. A template that does not close ends at its line.
func hclStringEnd(src string, i int) int {
	type level struct {
		str   bool
		depth int
	}
	stack := []level{{str: true}}
	for j := i + 1; j < len(src); j++ {
		c := src[j]
		if c == '\n' {
			return j
		}
		top := &stack[len(stack)-1]
		if top.str {
			switch {
			case c == '\\':
				j++
			case (c == '$' || c == '%') && strings.HasPrefix(src[j+1:], string(c)+"{"):
				j += 2
			case (c == '$' || c == '%') && strings.HasPrefix(src[j+1:], "{"):
				j++
				stack = append(stack, level{})
			case c == '"':
				stack = stack[:len(stack)-1]
				if len(stack) == 0 {
					return j + 1
				}
			}
			continue
		}
		switch c {
		case '"':
			stack = append(stack, level{str: true})
		case '{':
			top.depth++
		case '}':
			if top.depth == 0 {
				stack = stack[:len(stack)-1]
			} else {
				top.depth--
			}
		}
	}
	return len(src)
}

// hclKeyFollows reports an `=` (not `==` or `=>`) or a `:` after a string:
// the string was an object key.
func hclKeyFollows(src string, end int) bool {
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	if end >= len(src) {
		return false
	}
	switch src[end] {
	case ':':
		return true
	case '=':
		return end+1 >= len(src) || (src[end+1] != '=' && src[end+1] != '>')
	}
	return false
}

// hclHeredocOpen reads `<<TAG` or `<<-TAG` ending its line, and returns the
// tag and where the body starts.
func hclHeredocOpen(src string, i int) (tag string, body int, ok bool) {
	j := i + 2
	if j < len(src) && src[j] == '-' {
		j++
	}
	start := j
	for j < len(src) && hclIdentByte(src[j]) && src[j] != '-' {
		j++
	}
	if j == start || j-start > 64 {
		return "", 0, false
	}
	tag = src[start:j]
	for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r') {
		j++
	}
	if j >= len(src) || src[j] != '\n' {
		return "", 0, false
	}
	return tag, j + 1, true
}

// hclInWord: a digit inside an identifier or a legacy traversal (`t3`,
// `gen_0`, `aws_instance.web.0`) is part of a name.
func hclInWord(src string, i int) bool {
	return i > 0 && (hclIdentByte(src[i-1]) || src[i-1] == '.')
}

// hclIndex: a number written as a traversal index, `x[0]`, is not a value.
func hclIndex(src string, i int) bool {
	j := i - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j < 1 || src[j] != '[' {
		return false
	}
	p := src[j-1]
	return hclIdentByte(p) || p == ']' || p == ')' || p == '"'
}

func hclNumberEnd(src string, i int) int {
	j := i
	for j < len(src) && src[j] >= '0' && src[j] <= '9' {
		j++
	}
	if j+1 < len(src) && src[j] == '.' && src[j+1] >= '0' && src[j+1] <= '9' {
		j++
		for j < len(src) && src[j] >= '0' && src[j] <= '9' {
			j++
		}
	}
	if j < len(src) && (src[j] == 'e' || src[j] == 'E') {
		k := j + 1
		if k < len(src) && (src[k] == '+' || src[k] == '-') {
			k++
		}
		if k < len(src) && src[k] >= '0' && src[k] <= '9' {
			for k < len(src) && src[k] >= '0' && src[k] <= '9' {
				k++
			}
			j = k
		}
	}
	return j
}

func hclIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func hclIdentByte(c byte) bool {
	return hclIdentStart(c) || c == '-' || (c >= '0' && c <= '9')
}
