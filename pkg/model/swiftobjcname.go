package model

import "strings"

// # The selector a Swift method states for Objective-C
//
// `@objc(pay:note:) func pay(_ cart: Cart, tip: Int)` is pay:note: to an
// Objective-C caller, whatever its labels say. A signature starts at the line
// of the name, so an attribute above it is written back in front, where the
// source has it (WithSwiftSelector), and read from there.

// WithSwiftSelector returns a Swift function's signature with the attribute
// that states its selector in front, unless it shows one already.
func WithSwiftSelector(sig, selector string) string {
	if sig == "" || selector == "" || SwiftSelectorOfSignature(sig) != "" {
		return sig
	}
	return "@objc(" + selector + ") " + sig
}

// SwiftSelectorOfSignature is the selector the `@objc(...)` before a Swift
// function's keyword states, or "" for none. Text that only mentions one, in a
// comment, a string or a default value, is not it.
func SwiftSelectorOfSignature(sig string) string {
	selector, _ := swiftAttributes(sig)
	return selector
}

// swiftAttributes reads the attributes, comments and modifiers in front of a
// Swift declaration: the selector `@objc` states, and the signature from after
// the last attribute or comment on.
func swiftAttributes(sig string) (selector, rest string) {
	rest = sig
	for at := sig; ; {
		at = strings.TrimSpace(at)
		if comment, ok := strings.CutPrefix(at, "/*"); ok {
			_, after, closed := strings.Cut(comment, "*/")
			if !closed {
				return selector, rest
			}
			at, rest = after, after
			continue
		}
		attribute := strings.HasPrefix(at, "@")
		word := strings.TrimPrefix(at, "@")
		n := strings.IndexFunc(word, func(r rune) bool {
			return r != '_' && r != '.' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
		})
		if n <= 0 {
			return selector, rest
		}
		word, at = word[:n], word[n:]
		if !attribute {
			if word == "func" || word == "init" {
				return selector, rest
			}
			continue
		}
		if args := strings.TrimSpace(at); strings.HasPrefix(args, "(") {
			end := swiftClosing(args)
			if end < 0 {
				return selector, rest
			}
			if word == "objc" {
				selector = strings.Join(strings.Fields(args[1:end]), "")
			}
			at = args[end+1:]
		}
		rest = at
	}
}

// swiftClosing is where the bracket that opens s closes, or -1.
func swiftClosing(s string) int {
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}
