package parse

import (
	"bytes"
	"strings"
)

// Authzed (the SpiceDB schema language). The inferred query only finds call
// expressions, so a schema yields no definitions; this adds to it.
//
// What is a definition: each `definition` (class), each `caveat` (function:
// it is a named, parameterised expression), and inside a definition each
// `relation` (field) and each `permission` (method: a computed relation).
// Subject types, `with` caveat references and names used inside permission
// expressions are uses, not definitions.
//
// The grammar lexes the name in `relation admin: user` together with the
// colon, giving "admin:". The name fix below removes it.
//
// Three things the grammar cannot read, each of which left the rest of the file
// unread, are overwritten before the parse (authzedReadable): a string in single
// quotes, a digit in a name and the parameter type `ipaddress`.
func init() {
	registerReadable("authzed", authzedReadable)
	registerDefinitions("authzed", `
(definition . (definition_literal) . (identifier) @name) @definition.class
(caveat . (caveat_literal) . (identifier) @name) @definition.function
(relation . (relation_literal) . (identifier) @name) @definition.field
(permission . (permission_literal) . (identifier) @name) @definition.method
`, false)
	registerNameFix("authzed", func(name string) string {
		return strings.TrimSpace(strings.TrimSuffix(name, ":"))
	})
}

// authzedReadable writes a single-quoted string with double quotes, each digit of
// a name as a letter, and the type `ipaddress` as `string`.
func authzedReadable(src []byte) []byte {
	out := bytes.Clone(src)
	for i := 0; i < len(src); {
		if src[i] != '\'' {
			i++
			if src[i-1] == '"' {
				i = skipQuoted(src, i-1)
			} else if src[i-1] == '/' && i < len(src) && src[i] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else if src[i-1] == '/' && i < len(src) && src[i] == '*' {
				end := bytes.Index(src[i+1:], []byte("*/"))
				if end < 0 {
					return out
				}
				i += end + 3
			}
			continue
		}
		end := skipQuoted(src, i)
		if end-i >= 2 && src[end-1] == '\'' {
			for j := i + 1; j < end-1; j++ {
				if src[j] == '"' || src[j] == '\\' {
					out[j] = ' '
				}
			}
			out[i], out[end-1] = '"', '"'
		}
		i = end
	}
	cLikeCode(src, false, func(start, end int) {
		if string(src[start:end]) == "ipaddress" && start > 0 && (src[start-1] == ' ' || src[start-1] == '<') {
			copy(out[start:end], "string   ")
			return
		}
		for i := start; i < end; i++ {
			if src[i] >= '0' && src[i] <= '9' {
				out[i] = 'd'
			}
		}
	})
	return out
}
