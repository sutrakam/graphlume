package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// typeArgLanguages are the languages whose generic arguments are kept on a
// reference (Reference.TypeArgs). They are the ones whose interface dispatch
// can be narrowed by comparing arguments at query time; anywhere else the
// arguments are not read, so the field stays unknown.
var typeArgLanguages = map[string]bool{"java": true, "c_sharp": true, "typescript": true, "tsx": true}

// maxTypeArgs bounds the argument text kept on one reference.
const maxTypeArgs = 200

// typeArgumentsAfter reads the `<...>` written directly after a name ending
// at byte at (whitespace allowed before it) and returns its canonical
// argument list, or "" when there is none or it does not balance on one line.
func typeArgumentsAfter(src []byte, at int) string {
	i := at
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i >= len(src) || src[i] != '<' {
		return ""
	}
	end := balancedAngles(src, i)
	if end < 0 {
		return ""
	}
	return canonicalTypeArgs(string(src[i+1 : end]))
}

// typeArgumentsOf is the canonical argument list of a type written as text
// (`Repo<User>` -> "User"), or "" when it has none or does not balance.
func typeArgumentsOf(text string) string {
	i := strings.IndexByte(text, '<')
	if i <= 0 {
		return ""
	}
	end := balancedAngles([]byte(text), i)
	if end < 0 || strings.TrimSpace(text[end+1:]) != "" {
		return ""
	}
	return canonicalTypeArgs(text[i+1 : end])
}

// balancedAngles returns the index of the `>` that closes the `<` at open, or
// -1 when it does not close before a line break, a statement or a body.
func balancedAngles(src []byte, open int) int {
	depth := 0
	for j := open; j < len(src) && j-open <= maxTypeArgs; j++ {
		switch src[j] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return j
			}
		case '\n', '\r', ';', '{', '}', '(', ')', '=':
			return -1
		}
	}
	return -1
}

// canonicalTypeArgs splits an argument list at its top-level commas and joins
// the trimmed arguments with "," and no spaces, so two spellings of one list
// compare equal. "" for an empty argument.
func canonicalTypeArgs(inner string) string {
	var parts []string
	depth, start := 0, 0
	for i := 0; i <= len(inner); i++ {
		if i < len(inner) {
			switch inner[i] {
			case '<', '[', '(':
				depth++
				continue
			case '>', ']', ')':
				depth--
				continue
			case ',':
				if depth != 0 {
					continue
				}
			default:
				continue
			}
		}
		arg := strings.Join(strings.Fields(inner[start:i]), " ")
		arg = strings.NewReplacer(" <", "<", "< ", "<", " >", ">", ", ", ",", " ,", ",").Replace(arg)
		if arg == "" {
			return ""
		}
		parts = append(parts, arg)
		start = i + 1
	}
	return strings.Join(parts, ",")
}

// typeParameterNames is every generic parameter a file declares, on a type or
// on a method, in a language whose arguments are kept (nil otherwise).
//
// An argument written with one of these names is a type variable, not a
// declared type: `CrudRepository<T, ID>` inside `BaseService<T, ID>` says
// nothing about which implementation a call can reach. The set is the file's,
// not the enclosing declaration's: a name that is a parameter anywhere in the
// file is masked everywhere in it, which can only make an argument unknown,
// and an unknown argument never narrows a dispatch.
func typeParameterNames(root *ts.Node, lang *ts.Language, src []byte, language string) map[string]bool {
	if root == nil || !typeArgLanguages[language] {
		return nil
	}
	var out map[string]bool
	stack := []*ts.Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.Type(lang) == "type_parameter" {
			// Java, C# and TypeScript all spell the parameter's name as its
			// first identifier child; annotations, attributes and variance
			// come before it as other node types.
			for i := 0; i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c == nil {
					continue
				}
				if t := c.Type(lang); t == "identifier" || t == "type_identifier" {
					if out == nil {
						out = make(map[string]bool, 4)
					}
					out[string(src[c.StartByte():c.EndByte()])] = true
					break
				}
			}
			continue
		}
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			if c := kids[i]; c != nil && c.IsNamed() {
				stack = append(stack, c)
			}
		}
	}
	return out
}

var typeArgIdent = relazy.New(`[A-Za-z_$][A-Za-z0-9_$]*`)

// maskTypeParameters rewrites every argument name in a canonical list that is
// one of params to "?", the spelling no comparison treats as concrete.
func maskTypeParameters(args string, params map[string]bool) string {
	if args == "" || len(params) == 0 {
		return args
	}
	return typeArgIdent.ReplaceAllStringFunc(args, func(tok string) string {
		if params[tok] {
			return "?"
		}
		return tok
	})
}

// receiverEndsInTypeArgs reports whether the member access that ends at the
// name starting at byte at is written on a receiver that closes with type
// arguments: `Policy<int>.Handle` and `Policy<int> . Handle`, not
// `Policy.Handle` or `Make<int>().Handle`.
func receiverEndsInTypeArgs(src []byte, at int) bool {
	i := at - 1
	skip := func() {
		for i >= 0 && (src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n') {
			i--
		}
	}
	skip()
	if i < 0 || src[i] != '.' {
		return false
	}
	i--
	if i >= 0 && src[i] == '?' {
		i--
	}
	skip()
	return i >= 0 && src[i] == '>'
}
