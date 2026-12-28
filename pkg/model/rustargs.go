package model

import "strings"

// # Rust argument types
//
// `impl From<&[u8]> for Blob` and `impl From<Vec<u8>> for Blob` declare two
// `from` of one type, one name and one parameter count, told apart only by the
// type of the argument. Both sides are kept as text in columns that already
// exist, as Swift's labels are (swiftlabels.go).
//
// A call's argument types are in Reference.TypeArgs, which nothing else writes
// for a Rust call, as `args(&[u8],_)`: one key per argument, `_` where the
// source does not state the type. A declaration's are read from its signature.
//
// A key is a type with its lifetimes and its type arguments left out:
// `&'static [u8]` is `&[u8]` and `Vec<u8>` is `Vec`. Two types that differ only
// in what was left out share a key, so an equal key is evidence only where no
// other declaration has it.

const rustArgsPrefix = "args("

// RustCallArguments writes a call's argument keys as Reference.TypeArgs holds
// them, or "" where none is known.
func RustCallArguments(keys []string) string {
	known := false
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k
		if k == "" {
			out[i] = "_"
		} else {
			known = true
		}
	}
	if !known {
		return ""
	}
	return rustArgsPrefix + strings.Join(out, ",") + ")"
}

// RustArgumentKeys reads what RustCallArguments wrote, "" for an argument
// whose type is not known. ok is false for any other text.
func RustArgumentKeys(typeArgs string) (keys []string, ok bool) {
	inner, ok := strings.CutPrefix(typeArgs, rustArgsPrefix)
	if !ok {
		return nil, false
	}
	keys = strings.Split(strings.TrimSuffix(inner, ")"), ",")
	for i, k := range keys {
		if k == "_" {
			keys[i] = ""
		}
	}
	return keys, true
}

// RustTypeKey is the key of a type as written, or "" for one that names no
// single type: a type parameter, `Self` or a path from it, `impl Trait`, a
// trait object, a tuple, a pointer or a function type.
func RustTypeKey(text string) string {
	t := strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(t, "&"); ok {
		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, "'") {
			i := strings.IndexAny(rest, " \t\n")
			if i < 0 {
				return ""
			}
			rest = strings.TrimSpace(rest[i:])
		}
		ref := "&"
		if after, ok := strings.CutPrefix(rest, "mut "); ok {
			ref, rest = "&mut ", after
		}
		inner := RustTypeKey(rest)
		if inner == "" {
			return ""
		}
		return ref + inner
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		elem, size, array := strings.Cut(t[1:len(t)-1], ";")
		if strings.ContainsAny(size, "[];") {
			return ""
		}
		inner := RustTypeKey(elem)
		switch {
		case inner == "":
			return ""
		case array:
			return "[" + inner + ";]"
		}
		return "[" + inner + "]"
	}
	name, args, generic := strings.Cut(t, "<")
	if generic && !strings.HasSuffix(args, ">") {
		return ""
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), "::")
	segs := strings.Split(name, "::")
	for i, s := range segs {
		s = strings.TrimSpace(s)
		if !isRustIdent(s) && (i != 0 || s != "") {
			return ""
		}
		if s == "Self" || isRustTypeParameter(s) {
			return ""
		}
	}
	last := strings.TrimSpace(segs[len(segs)-1])
	if last == "_" {
		return ""
	}
	return last
}

func isRustIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

// isRustTypeParameter reports a name written the way type parameters are: `T`,
// `K2`, `RHS`. The parameters of an impl are not in its functions' signatures,
// so a name of that form is taken for one.
func isRustTypeParameter(s string) bool {
	return len(s) > 0 && len(s) <= 3 && s[0] >= 'A' && s[0] <= 'Z' && strings.ToUpper(s) == s
}

// RustParameterKeys is the keys of the parameters a Rust function's signature
// declares, its receiver left out and "" for one whose type names no single
// type. ok is false where the list cannot be read.
func RustParameterKeys(sig, name string) (keys []string, ok bool) {
	at := strings.Index(sig, "fn "+name)
	if at < 0 {
		return nil, false
	}
	rest := strings.TrimSpace(sig[at+len("fn "+name):])
	own := map[string]bool{}
	if strings.HasPrefix(rest, "<") {
		end := rustClose(rest)
		if end < 0 {
			return nil, false
		}
		for _, g := range rustSplit(rest[1:end]) {
			g, _, _ = strings.Cut(g, ":")
			own[strings.TrimSpace(g)] = true
		}
		rest = strings.TrimSpace(rest[end+1:])
	}
	if !strings.HasPrefix(rest, "(") {
		return nil, false
	}
	end := rustClose(rest)
	if end < 0 {
		return nil, false
	}
	keys = []string{}
	for i, p := range rustSplit(rest[1:end]) {
		pattern, typ, typed := strings.Cut(p, ":")
		if pattern = strings.TrimSpace(pattern); i == 0 && (!typed || pattern == "self" || pattern == "mut self") {
			continue
		}
		if !typed || strings.HasPrefix(typ, ":") {
			return nil, false
		}
		k := RustTypeKey(typ)
		if own[strings.TrimLeft(strings.TrimPrefix(k, "&mut "), "&")] {
			k = ""
		}
		keys = append(keys, k)
	}
	return keys, true
}

// RustParametersOfSignature is the types of the parameters a Rust function's
// signature declares, written as RustCallArguments writes a call's, or "" where
// none is known.
func RustParametersOfSignature(sig, name string) string {
	keys, ok := RustParameterKeys(sig, name)
	if !ok {
		return ""
	}
	return RustCallArguments(keys)
}

// RustArgumentsSelect reports whether a call's argument types (RustCallArguments)
// are those of a declaration's parameters: one at least is known on both sides,
// and none that is known on both differs. RustArgumentsRuleOut reports that one
// known on both sides differs.
func RustArgumentsSelect(args, params string) bool {
	same, differ := rustCompare(args, params)
	return same && !differ
}

// RustArgumentsRuleOut: see RustArgumentsSelect.
func RustArgumentsRuleOut(args, params string) bool {
	_, differ := rustCompare(args, params)
	return differ
}

func rustCompare(args, params string) (same, differ bool) {
	a, ok := RustArgumentKeys(args)
	p, known := RustArgumentKeys(params)
	if !ok || !known || len(a) != len(p) {
		return false, false
	}
	for i := range a {
		switch {
		case a[i] == "" || p[i] == "":
		case a[i] == p[i]:
			same = true
		default:
			differ = true
		}
	}
	return same, differ
}

// rustClose is the index of the bracket that closes the one s begins with, or
// -1. The `>` of `->` and `=>` closes nothing.
func rustClose(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '<', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if i > 0 && (s[i-1] == '-' || s[i-1] == '=') {
				continue
			}
			depth--
		}
		if depth == 0 {
			return i
		}
	}
	return -1
}

// rustSplit splits a list at its top-level commas and drops empty items.
func rustSplit(s string) []string {
	var out []string
	depth, from := 0, 0
	add := func(item string) {
		if strings.TrimSpace(item) != "" {
			out = append(out, item)
		}
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '<', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if i > 0 && (s[i-1] == '-' || s[i-1] == '=') {
				continue
			}
			depth--
		case ',':
			if depth == 0 {
				add(s[from:i])
				from = i + 1
			}
		}
	}
	add(s[from:])
	return out
}
