package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// A Perl package names its parents in a statement of its own, after the
// `package` line or inside its block:
//
//	use parent 'Animal';                use parent -norequire, 'A', 'B';
//	use base qw(Animal Pet);            use Mojo::Base 'Animal', -signatures;
//	our @ISA = ('Animal');              @ISA = qw(Animal);
//	push @ISA, 'Animal';
//
// Each name is a reference that extends it, declared for the package the
// statement is in (perlParents). An option (`-norequire`, `-base`) names no
// package. `use parent` was read as an import already (perlImport), which a
// call through SUPER:: follows; the relation itself had no edge.
func init() {
	treeSupertypeAdders["perl"] = perlParents
}

// perlParents walks the statements in source order, keeping the package each
// one is in.
func perlParents(root *ts.Node, lang *ts.Language, src []byte) ([]ts.Tag, map[uint32]string) {
	var tags []ts.Tag
	by := map[uint32]string{}
	var walk func(n *ts.Node, pkg string)
	walk = func(n *ts.Node, pkg string) {
		for _, st := range n.Children() {
			if st == nil {
				continue
			}
			switch st.Type(lang) {
			case "package_statement":
				name := perlPackageOf(st, lang, src)
				if block := perlBlockOf(st, lang); block != nil {
					walk(block, name)
				} else {
					pkg = name
				}
			case "block":
				walk(st, pkg)
			case "use_statement", "expression_statement":
				if pkg == "" {
					continue
				}
				for _, w := range perlParentWords(st, lang, src) {
					tags = append(tags, ts.Tag{Kind: "reference.extends", Name: w.text, Range: st.Range(), NameRange: w.at})
					by[w.at.StartByte] = pkg
				}
			}
		}
	}
	walk(root, "")
	return tags, by
}

type perlWord struct {
	text string
	at   ts.Range
}

// perlParentWords are the package names a statement gives as parents, or none
// when it is not one of the forms above.
func perlParentWords(st *ts.Node, lang *ts.Language, src []byte) []perlWord {
	var list *ts.Node
	switch st.Type(lang) {
	case "use_statement":
		head := st.NamedChild(0)
		if head == nil || head.Type(lang) != "package" {
			return nil
		}
		switch head.Text(src) {
		case "parent", "base", "Mojo::Base":
			list = st
		default:
			return nil
		}
	case "expression_statement":
		e := st.NamedChild(0)
		if e == nil {
			return nil
		}
		switch e.Type(lang) {
		case "assignment_expression":
			if left := e.NamedChild(0); left == nil || !perlIsISA(left, lang, src) {
				return nil
			}
			list = e
		case "ambiguous_function_call_expression", "function_call_expression":
			fn := e.ChildByFieldName("function", lang)
			if fn == nil || fn.Text(src) != "push" {
				return nil
			}
			args := e.NamedChild(1)
			if args == nil || args.NamedChildCount() == 0 || !perlIsISA(args.NamedChild(0), lang, src) {
				return nil
			}
			list = args
		default:
			return nil
		}
	default:
		return nil
	}
	var out []perlWord
	var collect func(n *ts.Node)
	collect = func(n *ts.Node) {
		switch n.Type(lang) {
		case "string_content", "autoquoted_bareword":
			out = append(out, perlWordsIn(n, src, perlParentName)...)
			return
		case "array", "variable_declaration", "package":
			return
		}
		for _, kid := range n.Children() {
			if kid != nil && kid.IsNamed() {
				collect(kid)
			}
		}
	}
	collect(list)
	return out
}

// perlIsISA reports whether a node is the array @ISA, declared with `our` or not.
func perlIsISA(n *ts.Node, lang *ts.Language, src []byte) bool {
	if n.Type(lang) == "variable_declaration" && n.NamedChildCount() > 0 {
		n = n.NamedChild(0)
	}
	return n.Type(lang) == "array" && strings.TrimSpace(n.Text(src)) == "@ISA"
}

// perlWordsIn splits a string's text into the words it holds that keep
// accepts, each with its own range: `qw(Animal Pet)` is two. A word keep
// refuses (an option such as `-norequire`) is left out.
func perlWordsIn(n *ts.Node, src []byte, keep func(string) bool) []perlWord {
	start := int(n.StartByte())
	text := n.Text(src)
	var out []perlWord
	for i := 0; i < len(text); {
		for i < len(text) && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r') {
			i++
		}
		j := i
		for j < len(text) && text[j] != ' ' && text[j] != '\t' && text[j] != '\n' && text[j] != '\r' {
			j++
		}
		if w := text[i:j]; j > i && keep(w) {
			from, to := start+i, start+j
			out = append(out, perlWord{text: w, at: ts.Range{StartByte: uint32(from), EndByte: uint32(to), StartPoint: pointAt(src, from), EndPoint: pointAt(src, to)}}) //nolint:gosec // G115: offsets inside a parsed source
		}
		i = j
	}
	return out
}

// perlParentName reports whether a word is written as a package name:
// identifier segments joined by `::`, the first one capitalised.
func perlParentName(w string) bool {
	if w == "" || w[0] < 'A' || w[0] > 'Z' {
		return false
	}
	for _, seg := range strings.Split(w, "::") {
		if seg == "" {
			return false
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i]
			if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}
