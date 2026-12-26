package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # Items written inside a macro
//
// `proptest! { fn holds(x in any::<u8>()) { .. } }`, a project's own
// `job! { pub struct Input { .. } }` and the body of a macro_rules! rule are
// token trees: the grammar has the words but no function_item or struct_item,
// so what they define was in no index, though the compiler reports it. The
// tokens say it plainly: a keyword, a name, and what must follow the name.
//
// A name that is a macro's parameter (`fn $name()`) is not a name, and the
// pattern side of a rule is not code. The quote! family is left out: what it
// writes is defined in the crate that uses the macro, not here.

// rustItemKinds are the item keywords read in a token tree.
var rustItemKinds = map[string]string{
	"fn":     "definition.function",
	"struct": "definition.struct",
	"enum":   "definition.enum",
	"trait":  "definition.interface",
}

// rustQuoteMacros write code for another crate to compile, or none.
var rustQuoteMacros = map[string]bool{
	"quote": true, "quote_spanned": true, "parse_quote": true, "parse_quote_spanned": true, "stringify": true,
}

// tokenWord is the text of a token, or the first byte of one too long to be a
// word: a tree's text is all it holds, and copying it at every level it is
// nested in costs its size each time.
func tokenWord(t *ts.Node, src []byte) string {
	if start := t.StartByte(); t.EndByte()-start > 32 && int(start) < len(src) {
		return string(src[start : start+1])
	}
	return t.Text(src)
}

// rustTokenItem reports whether toks[i] is the keyword of an item with a
// name of its own, and the tag of it.
func rustTokenItem(toks []*ts.Node, i int, lang *ts.Language, src []byte) (ts.Tag, bool) {
	kind := rustItemKinds[toks[i].Type(lang)]
	if kind == "" || i+2 >= len(toks) || toks[i+1].Type(lang) != "identifier" {
		return ts.Tag{}, false
	}
	name, next := toks[i+1], tokenWord(toks[i+2], src)
	opens := func(set string) bool { return next != "" && strings.ContainsRune(set, rune(next[0])) }
	switch toks[i].Type(lang) {
	case "fn":
		if !opens("(<") {
			return ts.Tag{}, false
		}
	case "trait":
		if !opens("{<:") && next != "where" {
			return ts.Tag{}, false
		}
	default:
		// `struct Flags: u32 {` is how bitflags! writes one.
		if !opens("{(<;:") && next != "where" {
			return ts.Tag{}, false
		}
	}
	// The item starts at its visibility and qualifiers, as a parsed one does.
	first := i
	for first > 0 {
		prev := toks[first-1]
		text := tokenWord(prev, src)
		if text == "const" || text == "async" || text == "unsafe" || text == "extern" || text == "pub" ||
			strings.HasPrefix(text, `"`) && first > 1 && tokenWord(toks[first-2], src) == "extern" ||
			strings.HasPrefix(text, "(") && first > 1 && tokenWord(toks[first-2], src) == "pub" {
			first--
			continue
		}
		break
	}
	// It ends with its body or its semicolon, whichever comes first, and before
	// the next item: no token is read for two items. A function pointer type,
	// `fn(u8)`, has no name and starts none.
	last := toks[i+2]
	for j := i + 2; j < len(toks); j++ {
		t := toks[j]
		if rustItemKinds[t.Type(lang)] != "" && j+1 < len(toks) && toks[j+1].Type(lang) == "identifier" {
			break
		}
		last = t
		if text := tokenWord(t, src); text == ";" || strings.HasPrefix(text, "{") {
			break
		}
	}
	start, end := toks[first], last
	return ts.Tag{
		Kind: kind, Name: name.Text(src), NameRange: name.Range(),
		Range: ts.Range{
			StartByte: start.StartByte(), EndByte: end.EndByte(),
			StartPoint: start.StartPoint(), EndPoint: end.EndPoint(),
		},
	}, true
}

// rustQuotes reports whether toks[i] is the argument of a quote! macro.
func rustQuotes(toks []*ts.Node, i int, src []byte) bool {
	return i >= 2 && tokenWord(toks[i-1], src) == "!" && rustQuoteMacros[tokenWord(toks[i-2], src)]
}

// rustMacroMembers makes a function written in an `impl` or `trait` block
// inside a macro a method, owned by the type when the block names one.
func rustMacroMembers(root *ts.Node, lang *ts.Language, _ string, src []byte, tags []ts.Tag) map[uint32]definitionFix {
	var fixes map[uint32]definitionFix
	byRange := newDescIndex(root)
	// What each block is, and where each token of a tree stands in it, are
	// found once: a block can hold any number of functions, and a tree any
	// number of blocks.
	type block struct {
		owner  string
		member bool
	}
	blocks := map[*ts.Node]block{}
	places := map[*ts.Node]map[*ts.Node]int{}
	for _, tag := range tags {
		if tag.Kind != "definition.function" {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		body := name.Parent()
		if body == nil || body.Type(lang) != "token_tree" {
			continue
		}
		outer := body.Parent()
		if outer == nil || outer.Type(lang) != "token_tree" {
			continue
		}
		b, known := blocks[body]
		if !known {
			toks := byRange.children(outer)
			at := places[outer]
			if at == nil {
				at = make(map[*ts.Node]int, len(toks))
				for i, t := range toks {
					at[t] = i
				}
				places[outer] = at
			}
			if i, ok := at[body]; ok {
				b.owner, b.member = rustTokenOwner(toks, i, lang, src)
			}
			blocks[body] = b
		}
		if !b.member {
			continue
		}
		if fixes == nil {
			fixes = map[uint32]definitionFix{}
		}
		fixes[tag.NameRange.StartByte] = definitionFix{kind: "definition.method", owner: b.owner}
	}
	return fixes
}

// rustTokenOwner reads the words before the block toks[at], back to the end of
// the block or statement before it: whether they open an impl or a trait, and the name of its type ("" for a macro's
// parameter, `impl $name`).
func rustTokenOwner(toks []*ts.Node, at int, lang *ts.Language, src []byte) (owner string, member bool) {
	if !strings.HasPrefix(tokenWord(toks[at], src), "{") {
		return "", false
	}
	head := -1
	for i := at - 1; i >= 0; i-- {
		text := tokenWord(toks[i], src)
		if text == ";" || strings.HasPrefix(text, "{") {
			break
		}
		if text == "impl" || text == "trait" {
			head = i
		}
	}
	if head < 0 {
		return "", false
	}
	if tokenWord(toks[head], src) == "trait" {
		if toks[head+1].Type(lang) == "identifier" {
			owner = toks[head+1].Text(src)
		}
		return owner, true
	}
	from, depth := head+1, 0
	for i := head + 1; i < at; i++ {
		switch tokenWord(toks[i], src) {
		case "<":
			depth++
		case ">":
			depth--
			if depth == 0 && owner == "" && i+1 < at {
				from = i + 1 // past the block's own generics
			}
		case "for":
			if depth == 0 && tokenWord(toks[i+1], src) != "<" {
				from, owner = i+1, ""
			}
		case "where":
			if depth == 0 {
				at = i
			}
		default:
			if depth == 0 && i >= from {
				switch toks[i].Type(lang) {
				case "identifier":
					owner = toks[i].Text(src)
				case "metavariable":
					owner = ""
				}
			}
		}
	}
	return owner, true
}
