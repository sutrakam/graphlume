package scipimport

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// headerJoin finds the indexed definition whose header holds a compiler
// definition written below its first line. The two sides place an annotated
// declaration on different lines:
//
//	@Override
//	public void send(Event e) {
//
// The parser's definition starts at the annotation, the compiler's at the name.
// The same goes for an attribute in C# and a return type on a line of its own
// in C. The name alone cannot join them once the file has an overload.
//
// The answer is a fact, not a guess, because the source is read: from the
// definition's start to the compiler's line there is nothing but what comes
// before a declared name, so the name on that line is the one it declares. It
// keeps the last file it read, since a document's definitions come together.
type headerJoin struct {
	text func(path string) (string, bool)

	path  string
	lines []int // the offset each line starts at
	src   string
}

// headerLanguages are the extensions of the languages inHeader reads,
// true for the ones with a preprocessor.
var headerLanguages = map[string]bool{
	".java": false, ".kt": false, ".kts": false, ".scala": false, ".cs": false,
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".c++": true,
	".hh": true, ".hpp": true, ".hxx": true, ".ipp": true, ".inl": true,
}

// named returns the one definition of name in the file at p whose header, begun
// on an earlier line, declares the name on this line.
func (h *headerJoin) named(tb *tables, p, name string, line int) (int64, bool) {
	preprocessed, ok := headerLanguages[strings.ToLower(path.Ext(p))]
	if !ok || name == "" {
		return 0, false
	}
	ids := tb.table.byPathName[p+"\x00"+name]
	if len(ids) == 0 {
		return 0, false
	}
	var found int64
	for _, s := range tb.spans[p] {
		if s.Name != name || s.StartLine >= line || s.EndLine < line {
			continue
		}
		if !h.declares(p, s, line, preprocessed) {
			continue
		}
		if found != 0 {
			return 0, false
		}
		found = s.ID
	}
	return found, found != 0
}

// declares reports whether the header that starts with s names s on line.
func (h *headerJoin) declares(p string, s registry.EnclosingSymbol, line int, preprocessed bool) bool {
	if h.path != p {
		h.path, h.lines, h.src = p, nil, ""
		if src, ok := h.text(p); ok {
			h.src, h.lines = src, []int{0}
			for i := 0; i < len(src); i++ {
				if src[i] == '\n' {
					h.lines = append(h.lines, i+1)
				}
			}
		}
	}
	if s.StartLine < 1 || line > len(h.lines) {
		return false
	}
	at := h.lines[line-1]
	end := len(h.src)
	if line < len(h.lines) {
		end = h.lines[line]
	}
	start := h.lines[s.StartLine-1] + s.StartCol
	return start <= at && hasWord(h.src[at:end], s.Name) && inHeader(h.src[start:at], preprocessed)
}

// hasWord reports whether name stands in text as a whole identifier.
func hasWord(text, name string) bool {
	word := func(i int) bool {
		if i < 0 || i >= len(text) {
			return false
		}
		c := text[i]
		return c == '_' || c == '$' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		i += from
		if !word(i-1) && !word(i+len(name)) {
			return true
		}
		from = i + 1
	}
}

// inHeader reports whether text, the source from a declaration's start, stops
// still inside its header and between tokens: annotations, attributes,
// modifiers, types and comments, with no body, end or value begun.
func inHeader(text string, preprocessed bool) bool {
	depth := 0
	for i := 0; i < len(text); i++ {
		rest := text[i:]
		switch c := text[i]; {
		case strings.HasPrefix(rest, "//") || (preprocessed && c == '#' && strings.TrimSpace(text[strings.LastIndexByte(text[:i], '\n')+1:i]) == ""):
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				return false
			}
			i += n
		case strings.HasPrefix(rest, "/*"):
			n := strings.Index(rest, "*/")
			if n < 0 {
				return false
			}
			i += n + 1
		case strings.HasPrefix(rest, `"""`):
			n := strings.Index(rest[3:], `"""`)
			if n < 0 {
				return false
			}
			i += n + 5
		case c == '"' || c == '\'':
			verbatim := i > 0 && text[i-1] == '@' // C#: no escapes
			for i++; i < len(text) && text[i] != c; i++ {
				if text[i] == '\\' && !verbatim {
					i++
				}
			}
			if i >= len(text) {
				return false
			}
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth > 0:
		case c == '{' || c == '}' || c == ';' || (c == '=' && !preprocessed):
			return false
		}
	}
	return depth == 0
}
