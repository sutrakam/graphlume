package registry

import "strings"

// SwiftExtensionDecl reports whether a Swift type record's signature is an
// extension (`extension Data`, `public extension Protected where T: Sendable`)
// rather than the type's own declaration. The signature starts after any
// attributes; modifiers may precede the keyword.
func SwiftExtensionDecl(sig string) bool {
	sig, _, _ = strings.Cut(sig, "\n")
	for _, w := range strings.Fields(sig) {
		switch w {
		case "extension":
			return true
		case "public", "internal", "private", "fileprivate", "open", "package":
			continue
		}
		return false
	}
	return false
}

// swiftExtensionInitMark is appended to a Swift extension's signature, on a
// line of its own, by the candidate query when the extension declares an
// initialiser: `extension HTTPURLResponse { convenience init(statusCode:) }`.
const swiftExtensionInitMark = "declares init"

// SwiftExtensionInit reports whether the candidate query marked a Swift
// extension as declaring an initialiser, so that a call written as the type's
// name may construct through it.
func SwiftExtensionInit(sig string) bool {
	return strings.HasSuffix(sig, "\n"+swiftExtensionInitMark)
}
