package model

import "strings"

// # Swift parameters that can hold a closure
//
// `store.write { ... }` passes a function, so of `write(to url: URL)` and
// `write(_ closure: (Int) -> Void)` it can only be the second: the first
// trailing closure says nothing of its parameter's label, and the types do.
// A declaration's types are kept as text beside its labels (swiftlabels.go),
// one for each parameter and a colon after each: `&` a function type, `-` a
// type that is none, `?` one that could not be read, and the last part of its
// name for a named type, which is a function type only where a typealias of
// that name is one.

const (
	swiftFunctionType = "&"
	swiftOtherType    = "-"
	swiftUnreadType   = "?"

	swiftHoldsFunction = 'f' // in SwiftParamsHold's answer
	swiftHoldsOther    = '-'
)

// swiftValueTypes are the standard library's types no typealias stands for.
var swiftValueTypes = map[string]bool{"Int": true, "Int8": true, "Int16": true, "Int32": true, "Int64": true,
	"UInt": true, "UInt8": true, "UInt16": true, "UInt32": true, "UInt64": true, "Double": true, "Float": true,
	"Bool": true, "String": true, "Substring": true, "Character": true, "Void": true, "Never": true, "Any": true,
	"AnyObject": true, "Array": true, "Dictionary": true, "Set": true}

// SwiftParamTypes writes the types of a parameter list, as the source states
// them, in the form above.
func SwiftParamTypes(types []string) string {
	var b strings.Builder
	for _, t := range types {
		b.WriteString(swiftType(t) + ":")
	}
	return b.String()
}

// SwiftTypesOfSignature is SwiftParamTypes for the parameters a Swift
// function's signature declares, or "" where they cannot be read.
func SwiftTypesOfSignature(sig, name string) string {
	if _, types, ok := swiftAppended(sig); ok {
		return types
	}
	list, ok := swiftParameterList(sig, name)
	if !ok {
		return ""
	}
	types := make([]string, 0, len(list))
	for _, item := range list {
		if _, ok := swiftParameter(item); !ok {
			return ""
		}
		_, t, _ := strings.Cut(item, ":")
		types = append(types, t)
	}
	return SwiftParamTypes(types)
}

// SwiftTypesNameOne reports whether SwiftParamTypes' text names a type, so
// that what it holds depends on the typealiases.
func SwiftTypesNameOne(types string) bool {
	for _, t := range splitLabels(types) {
		if t != swiftFunctionType && t != swiftOtherType && t != swiftUnreadType {
			return true
		}
	}
	return false
}

// SwiftParamsHold reads SwiftParamTypes' text as one letter for each
// parameter: `f` where it can hold a function, `-` where it cannot.
// functionAliases is SwiftFunctionAliases. A generic parameter counts as one
// that cannot: Swift prefers an overload that states a function type.
func SwiftParamsHold(types string, functionAliases map[string]bool) string {
	var b strings.Builder
	for _, t := range splitLabels(types) {
		if t == swiftFunctionType || t == swiftUnreadType || functionAliases[t] {
			b.WriteByte(swiftHoldsFunction)
		} else {
			b.WriteByte(swiftHoldsOther)
		}
	}
	return b.String()
}

// SwiftFunctionAliases is the typealiases that can stand for a function type,
// given each name's declarations (`typealias Done = (Int) -> Void`), through
// the typealiases they name in turn. One whose type cannot be read can.
func SwiftFunctionAliases(declared map[string][]string) map[string]bool {
	out := make(map[string]bool, len(declared))
	named := map[string][]string{} // alias -> the types it stands for by name
	for name, sigs := range declared {
		for _, sig := range sigs {
			_, t, ok := strings.Cut(sig, "=")
			if !ok {
				// An associatedtype is a type parameter; a typealias is cut.
				if !strings.Contains(sig, "associatedtype") {
					out[name] = true
				}
				continue
			}
			switch t := swiftType(t); t {
			case swiftFunctionType, swiftUnreadType:
				out[name] = true
			case swiftOtherType:
			default:
				named[name] = append(named[name], t)
			}
		}
	}
	for moved := true; moved; {
		moved = false
		for name, types := range named {
			for _, t := range types {
				if out[t] && !out[name] {
					out[name], moved = true, true
				}
			}
		}
	}
	return out
}

// SwiftClosuresFit is SwiftLabelsMatch where each trailing closure must also
// fill a parameter that can hold a function (SwiftParamsHold).
func SwiftClosuresFit(call, decl, holds string) bool { return swiftCallFits(call, decl, holds) }

// swiftType reads one stated type, with a default value after it or not.
func swiftType(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	if i := swiftTopLevel(t, "="); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(t)
	for {
		word, rest, more := strings.Cut(t, " ")
		switch {
		case strings.HasPrefix(word, "@autoclosure"), word == "inout" && more:
			return swiftOtherType // an expression or a variable is passed
		case strings.HasPrefix(word, "@"):
			if i := strings.IndexByte(word, '('); i >= 0 {
				end := strings.IndexByte(t, ')') // `@convention(c) () -> Void`
				if end < 0 {
					return swiftUnreadType
				}
				rest = t[end+1:]
			}
		case more && (word == "sending" || word == "isolated" || word == "borrowing" || word == "consuming" ||
			word == "__owned" || word == "__shared" || word == "some" || word == "any"):
		default:
			return swiftBareType(t)
		}
		t = strings.TrimSpace(rest)
	}
}

// swiftBareType is swiftType of a type with no attribute, modifier or default.
func swiftBareType(t string) string {
	if swiftTopLevel(t, "->") >= 0 {
		return swiftFunctionType
	}
	t = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(strings.TrimSuffix(t, "...")), "?!"))
	switch {
	case t == "":
		return swiftUnreadType
	case t[0] == '[':
		return swiftOtherType
	case t[0] == '(':
		if t[len(t)-1] != ')' {
			return swiftUnreadType
		}
		inner := t[1 : len(t)-1]
		if strings.TrimSpace(inner) == "" || swiftTopLevel(inner, ",") >= 0 {
			return swiftOtherType // a tuple
		}
		return swiftType(inner)
	}
	name, args, generic := strings.Cut(t, "<")
	name = strings.TrimSpace(name)
	if generic && (name == "Optional" || name == "Swift.Optional") {
		return swiftType(strings.TrimSuffix(strings.TrimSpace(args), ">"))
	}
	if swiftTopLevel(t, "&") >= 0 {
		return swiftOtherType // protocols composed
	}
	name = strings.Trim(name[strings.LastIndexByte(name, '.')+1:], "`")
	switch {
	case swiftValueTypes[name]:
		return swiftOtherType
	case name == "" || strings.ContainsAny(name, " :()[]{},*/&?-"):
		return swiftUnreadType
	}
	return name
}

// swiftTopLevel is where tok first stands outside every bracket of t, or -1.
func swiftTopLevel(t, tok string) int {
	depth := 0
	for i := 0; i < len(t); i++ {
		if depth == 0 && strings.HasPrefix(t[i:], tok) {
			return i
		}
		switch t[i] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if i == 0 || t[i-1] != '-' {
				depth--
			}
		}
	}
	return -1
}
