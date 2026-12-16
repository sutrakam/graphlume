package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Go fields a call may be made through
//
// `res.Request.RetryDelayStrategy(res, err)` calls the field
// RetryDelayStrategy, of a func type, and not the method of that name another
// type declares. Without the type checker the receiver's type is not known,
// and the resolver would bind the call to that method as "the only member of
// this name". A field the call may reach is flagged (model.SymbolFlagCallable)
// so that it is not.
//
// Flagged: a field whose declared type is a function type, and one whose type
// is a plain name of the same package that is not a predeclared type (which
// may be a `type F func(...)` declared in another file). Not flagged: a
// pointer, slice, map, array, channel, struct or interface type, a predeclared
// type, and a type of another package (`time.Duration`), which is mostly not
// a function type and whose declaration the repository does not hold.

// goCallableFields returns, keyed by the start of each field's name, the flag
// of every Go struct field a call may be made through.
func goCallableFields(tree *ts.Tree, lang *ts.Language, src []byte, tags []ts.Tag) (out map[uint32]int) {
	if tree == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			RecoveredPanics.Add(1)
			out = nil
		}
	}()
	root := tree.RootNode()
	byRange := newDescIndex(root)
	for _, tag := range tags {
		if tag.Kind != "definition.field" {
			continue
		}
		name := byRange.named(tag.NameRange.StartByte, tag.NameRange.EndByte)
		if name == nil {
			continue
		}
		decl := name.Parent()
		if decl == nil || decl.Type(lang) != "field_declaration" {
			continue
		}
		typ := decl.ChildByFieldName("type", lang)
		if typ == nil || !goMayBeFunc(typ, lang, src) {
			continue
		}
		if out == nil {
			out = make(map[uint32]int, 8)
		}
		out[tag.NameRange.StartByte] |= model.SymbolFlagCallable
	}
	return out
}

// goMayBeFunc reports whether a field of this declared type may be called.
func goMayBeFunc(typ *ts.Node, lang *ts.Language, src []byte) bool {
	switch typ.Type(lang) {
	case "function_type":
		return true
	case "type_identifier":
		return !goPredeclared[strings.TrimSpace(typ.Text(src))]
	case "parenthesized_type":
		if inner := typ.NamedChild(0); inner != nil {
			return goMayBeFunc(inner, lang, src)
		}
	}
	return false
}
