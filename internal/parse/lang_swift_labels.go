package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// swiftLabelFacts is the argument labels of a Swift file's calls and
// declarations, by the byte the name starts at (model/swiftlabels.go says how
// they are written). For every other language the visitors are nil and the
// maps empty.
type swiftLabelFacts struct {
	called, declared  map[uint32]string
	types             map[uint32]string // of declared (model.SwiftParamTypes)
	selectors         map[uint32]string // that `@objc(...)` states (model/swiftobjcname.go)
	call, declaration func(name, list *ts.Node)
}

func swiftLabelReader(language string, lang *ts.Language, src []byte) swiftLabelFacts {
	if language != "swift" {
		return swiftLabelFacts{}
	}
	f := swiftLabelFacts{called: map[uint32]string{}, declared: map[uint32]string{}, types: map[uint32]string{}, selectors: map[uint32]string{}}
	f.call = func(name, list *ts.Node) {
		if labels, ok := swiftArgumentLabels(list, lang, src); ok {
			f.called[name.StartByte()] = labels
		}
	}
	f.declaration = func(name, list *ts.Node) {
		if sel := swiftStatedSelector(list, lang, src); sel != "" {
			f.selectors[name.StartByte()] = sel
		}
		if labels, types, ok := swiftDeclaredLabels(list, lang, src); ok {
			f.declared[name.StartByte()], f.types[name.StartByte()] = labels, types
		}
	}
	return f
}

// swiftArgumentLabels reads a call_suffix: the arguments in parentheses, then
// the trailing closures, each further one after its label. ok is false for
// anything else.
func swiftArgumentLabels(suffix *ts.Node, lang *ts.Language, src []byte) (string, bool) {
	var args, trailing []string
	next := "_"
	for _, c := range suffix.Children() {
		if c == nil || c.IsExtra() || !c.IsNamed() {
			continue
		}
		switch c.Type(lang) {
		case "value_arguments":
			for _, a := range c.Children() {
				if a == nil || a.IsExtra() || !a.IsNamed() {
					continue
				}
				if a.Type(lang) != "value_argument" {
					return "", false
				}
				label := ""
				for _, l := range a.Children() {
					if l != nil && l.Type(lang) == "value_argument_label" {
						if label != "" {
							return "", false
						}
						label = l.Text(src)
					}
				}
				if label == "" {
					label = "_"
				}
				args = append(args, label)
			}
		case "simple_identifier":
			next = c.Text(src)
		case "lambda_literal":
			trailing = append(trailing, next)
			next = "_"
		default:
			return "", false
		}
	}
	return model.SwiftCallLabels(args, trailing), true
}

// swiftDeclaredLabels reads the parameters of a function, an initialiser or a
// protocol requirement, whose nodes are the declaration's own children: their
// labels, and what each may hold.
func swiftDeclaredLabels(decl *ts.Node, lang *ts.Language, src []byte) (labels, types string, ok bool) {
	var params []model.SwiftParam
	var stated []string
	kids := decl.Children()
	for i, kid := range kids {
		if kid == nil || kid.IsExtra() || kid.Type(lang) != "parameter" {
			continue
		}
		p := model.SwiftParam{}
		typ := ""
		for _, c := range kid.Children() {
			if c == nil {
				continue
			}
			if p.Label == "" && c.Type(lang) == "simple_identifier" {
				p.Label = c.Text(src)
			}
			if c.Type(lang) == ":" {
				typ = string(src[c.EndByte():kid.EndByte()])
				break
			}
		}
		if p.Label == "" {
			return "", "", false
		}
		p.Optional, p.Variadic = swiftParamForm(kids, i, lang, src)
		params = append(params, p)
		stated = append(stated, typ)
	}
	return model.SwiftParamLabels(params), model.SwiftParamTypes(stated), true
}

// swiftStatedSelector is the selector an `@objc(...)` attribute among a
// declaration's own modifiers states, or "" for none.
func swiftStatedSelector(decl *ts.Node, lang *ts.Language, src []byte) string {
	for _, mods := range decl.Children() {
		if mods == nil || mods.Type(lang) != "modifiers" {
			continue
		}
		for _, a := range mods.Children() {
			if a == nil || a.Type(lang) != "attribute" {
				continue
			}
			var name, sel strings.Builder
			into := &name
			for _, c := range a.Children() {
				if c == nil || c.IsExtra() {
					continue
				}
				switch c.Type(lang) {
				case "@", ")":
				case "(":
					into = &sel
				default:
					into.WriteString(c.Text(src))
				}
			}
			if name.String() == "objc" && sel.Len() > 0 {
				return strings.Join(strings.Fields(sel.String()), "")
			}
		}
	}
	return ""
}
