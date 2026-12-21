package parse

import (
	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// swiftLabelFacts is the argument labels of a Swift file's calls and
// declarations, by the byte the name starts at (model/swiftlabels.go says how
// they are written). For every other language the visitors are nil and the
// maps empty.
type swiftLabelFacts struct {
	called, declared  map[uint32]string
	call, declaration func(name, list *ts.Node)
}

func swiftLabelReader(language string, lang *ts.Language, src []byte) swiftLabelFacts {
	if language != "swift" {
		return swiftLabelFacts{}
	}
	f := swiftLabelFacts{called: map[uint32]string{}, declared: map[uint32]string{}}
	f.call = func(name, list *ts.Node) {
		if labels, ok := swiftArgumentLabels(list, lang, src); ok {
			f.called[name.StartByte()] = labels
		}
	}
	f.declaration = func(name, list *ts.Node) {
		if labels, ok := swiftDeclaredLabels(list, lang, src); ok {
			f.declared[name.StartByte()] = labels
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
// protocol requirement, whose nodes are the declaration's own children.
func swiftDeclaredLabels(decl *ts.Node, lang *ts.Language, src []byte) (string, bool) {
	var params []model.SwiftParam
	kids := decl.Children()
	for i, kid := range kids {
		if kid == nil || kid.IsExtra() || kid.Type(lang) != "parameter" {
			continue
		}
		p := model.SwiftParam{}
		for _, c := range kid.Children() {
			if c != nil && c.Type(lang) == "simple_identifier" {
				p.Label = c.Text(src)
				break
			}
		}
		if p.Label == "" {
			return "", false
		}
		p.Optional, p.Variadic = swiftParamForm(kids, i, lang, src)
		params = append(params, p)
	}
	return model.SwiftParamLabels(params), true
}
