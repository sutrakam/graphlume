package model

import "strings"

// # Swift argument labels
//
// Two Swift functions of one name and one parameter count are told apart by
// their argument labels: `write(_ closure:)` and `write(to url:)`. Both sides
// are kept as text in columns that already exist.
//
// A call's labels are in Reference.TypeArgs, which nothing else writes for a
// Swift call, as `labels(_:to:)`; trailing closures follow in braces, the
// first of them always unlabelled: `labels(_:){_:onFail:}`.
//
// A declaration's labels are read from its signature. Where the signature is
// cut before the parameter list ends, or cannot be read back, the parser
// appends them as a comment: `/* labels(_:method?:items*:) */`, where `?` marks
// a parameter with a default value and `*` a variadic one. What each parameter
// may hold follows (swiftclosures.go): `/* labels(_:done:) types(-:&:) */`.

const (
	swiftLabelsPrefix = "labels("
	swiftLabelsOpen   = " /* " + swiftLabelsPrefix
	swiftLabelsClose  = ") */"
	swiftTypesOpen    = ") types("
)

// SwiftParam is one parameter of a Swift declaration as a call sees it.
type SwiftParam struct {
	Label              string // external name, "_" for none
	Optional, Variadic bool
}

// SwiftParamLabels writes parameters as SymbolIndexEntry.SwiftLabels holds
// them: `(_:method?:items*:)`.
func SwiftParamLabels(params []SwiftParam) string {
	var b strings.Builder
	b.WriteByte('(')
	for _, p := range params {
		b.WriteString(strings.Trim(p.Label, "`"))
		switch {
		case p.Variadic:
			b.WriteByte('*')
		case p.Optional:
			b.WriteByte('?')
		}
		b.WriteByte(':')
	}
	b.WriteByte(')')
	return b.String()
}

// SwiftCallLabels writes a call's labels as Reference.TypeArgs holds them.
func SwiftCallLabels(args, trailing []string) string {
	var b strings.Builder
	b.WriteString(swiftLabelsPrefix)
	for _, l := range args {
		b.WriteString(strings.Trim(l, "`") + ":")
	}
	b.WriteByte(')')
	if len(trailing) > 0 {
		b.WriteByte('{')
		for _, l := range trailing {
			b.WriteString(strings.Trim(l, "`") + ":")
		}
		b.WriteByte('}')
	}
	return b.String()
}

// WithSwiftLabels returns sig carrying labels (SwiftParamLabels) and types
// (SwiftParamTypes): sig itself where both can be read back from it, else sig
// with them appended.
func WithSwiftLabels(sig, name, labels, types string) string {
	if labels == "" || SwiftLabelsOfSignature(sig, name) == labels && SwiftTypesOfSignature(sig, name) == types {
		return sig
	}
	return sig + swiftLabelsOpen + labels[1:len(labels)-1] + swiftTypesOpen + types + swiftLabelsClose
}

// swiftAppended is the labels and the types WithSwiftLabels appended to sig.
func swiftAppended(sig string) (labels, types string, ok bool) {
	i := strings.LastIndex(sig, swiftLabelsOpen)
	if i < 0 || !strings.HasSuffix(sig, swiftLabelsClose) {
		return "", "", false
	}
	labels, types, _ = strings.Cut(sig[i+len(swiftLabelsOpen):len(sig)-len(swiftLabelsClose)], swiftTypesOpen)
	return "(" + labels + ")", types, true
}

// SwiftLabelsOfSignature is the labels a Swift function's signature declares,
// or "" where they cannot be read.
func SwiftLabelsOfSignature(sig, name string) string {
	if labels, _, ok := swiftAppended(sig); ok {
		return labels
	}
	list, ok := swiftParameterList(sig, name)
	if !ok {
		return ""
	}
	var params []SwiftParam
	for _, item := range list {
		p, ok := swiftParameter(item)
		if !ok {
			return ""
		}
		params = append(params, p)
	}
	return SwiftParamLabels(params)
}

// swiftParameterList splits the parenthesised list after the declared name at
// its top-level commas. ok is false when the list does not close.
func swiftParameterList(sig, name string) ([]string, bool) {
	_, sig = swiftAttributes(sig)
	keyword := "func "
	if name == "init" {
		keyword = "init"
	}
	at := strings.Index(sig, keyword)
	if at < 0 || name == "" {
		return nil, false
	}
	at += len(keyword)
	if name != "init" {
		rest, ok := strings.CutPrefix(strings.ReplaceAll(sig[at:], "`", ""), name)
		if !ok {
			return nil, false
		}
		sig, at = rest, 0
	}
	open := strings.IndexByte(sig[at:], '(')
	if open < 0 {
		return nil, false
	}
	if lt := strings.IndexByte(sig[at:], '<'); lt >= 0 && lt < open {
		// `<T: P<(A, B)>>(`: the list opens after the type parameters.
		depth := 0
		open = -1
		for i := at + lt; i < len(sig); i++ {
			if sig[i] == '<' {
				depth++
			} else if sig[i] == '>' && sig[i-1] != '-' {
				if depth--; depth == 0 {
					open = strings.IndexByte(sig[i:], '(')
					if open >= 0 {
						open += i - at
					}
					break
				}
			}
		}
		if open < 0 {
			return nil, false
		}
	}
	start := at + open + 1
	var items []string
	depth, angle, quoted := 0, 0, false
	for i := start; i < len(sig); i++ {
		c := sig[i]
		if quoted {
			switch c {
			case '\\':
				i++
			case '"':
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '(', '[', '{':
			depth++
		case '<':
			angle++
		case '>':
			if sig[i-1] != '-' && angle > 0 {
				angle--
			}
		case ')', ']', '}':
			if depth == 0 {
				if last := strings.TrimSpace(sig[start:i]); last != "" {
					items = append(items, last)
				}
				return items, true
			}
			depth--
		case ',':
			if depth == 0 && angle == 0 {
				items = append(items, strings.TrimSpace(sig[start:i]))
				start = i + 1
			}
		}
	}
	return nil, false
}

// swiftParameter reads `to url: URL = x`: its first name is the label. An
// attribute (`@V to x: T`) is not read.
func swiftParameter(item string) (SwiftParam, bool) {
	names, typ, ok := strings.Cut(item, ":")
	words := strings.Fields(names)
	if !ok || len(words) == 0 || len(words) > 2 || strings.HasPrefix(words[0], "@") {
		return SwiftParam{}, false
	}
	p := SwiftParam{Label: words[0], Optional: strings.Contains(typ, "=")}
	p.Variadic = !p.Optional && strings.HasSuffix(strings.TrimSpace(typ), "...")
	return p, true
}

// SwiftLabelsKnown reports whether a call's labels were recorded in s
// (Reference.TypeArgs).
func SwiftLabelsKnown(s string) bool { return strings.HasPrefix(s, swiftLabelsPrefix) }

// SwiftLabelsMatch reports whether a call (SwiftCallLabels) can be to a
// declaration (SwiftParamLabels). Arguments fill parameters in order; a
// parameter with a default value or a variadic one may be left out, a variadic
// one takes the unlabelled arguments after its first, the first trailing
// closure fills a parameter of any label and each further one that of its own.
// It must be asked only where both sides are known.
func SwiftLabelsMatch(call, decl string) bool {
	return swiftCallFits(call, decl, "")
}

// swiftCallFits is SwiftLabelsMatch where, with holds not empty, a trailing
// closure fills only a parameter that can hold a function (SwiftClosuresFit).
func swiftCallFits(call, decl, holds string) bool {
	args, _, _ := strings.Cut(strings.TrimPrefix(call, swiftLabelsPrefix), ")")
	listed := len(splitLabels(args))
	labels := SwiftCallArguments(call)
	params := splitLabels(strings.Trim(decl, "()"))
	if len(holds) != len(params) {
		holds = ""
	}
	return swiftLabelsFit(labels, listed, params, holds)
}

// SwiftCallArguments is the labels of a call (SwiftCallLabels) in order, "_" for
// none and "" for a first trailing closure, which may fill any.
func SwiftCallArguments(call string) []string {
	args, trailing, _ := strings.Cut(strings.TrimPrefix(call, swiftLabelsPrefix), ")")
	labels := splitLabels(args)
	for i, l := range splitLabels(strings.Trim(trailing, "{}")) {
		if i == 0 {
			l = ""
		}
		labels = append(labels, l)
	}
	return labels
}

// SwiftDeclaredLabels is the labels of a declaration (SwiftParamLabels) in
// order, without the marks of defaults and variadics.
func SwiftDeclaredLabels(decl string) []string {
	labels := splitLabels(strings.Trim(decl, "()"))
	for i, l := range labels {
		labels[i] = strings.TrimRight(l, "?*")
	}
	return labels
}

func splitLabels(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, ":"), ":")
}

// swiftLabelsFit matches the arguments left against the parameters left.
// listed is how many of labels are in the parentheses; holds is a letter for
// each parameter, or empty when what they hold is not known.
func swiftLabelsFit(labels []string, listed int, params []string, holds string) bool {
	if len(params) == 0 {
		return len(labels) == 0
	}
	label := strings.TrimRight(params[0], "?*")
	variadic := strings.HasSuffix(params[0], "*")
	rest := ""
	if holds != "" {
		rest = holds[1:]
	}
	closureHere := listed > 0 || holds == "" || holds[0] == swiftHoldsFunction
	if len(labels) > 0 && closureHere && (labels[0] == label || labels[0] == "") {
		n := 1
		for variadic && n < listed && labels[n] == "_" {
			n++
		}
		if swiftLabelsFit(labels[n:], max(listed-n, 0), params[1:], rest) {
			return true
		}
	}
	return label != params[0] && swiftLabelsFit(labels, listed, params[1:], rest)
}
