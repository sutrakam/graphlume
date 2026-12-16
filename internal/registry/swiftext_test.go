package registry

import "testing"

func TestSwiftExtensionDecl(t *testing.T) {
	for sig, want := range map[string]bool{
		"extension Data":                      true,
		"public extension Protected":          true,
		"fileprivate extension Array where E": true,
		"public struct Protected<T>":          false,
		"final class Session":                 false,
		"enum extension":                      false,
	} {
		if got := SwiftExtensionDecl(sig); got != want {
			t.Errorf("%q: got %v want %v", sig, got, want)
		}
	}
}
