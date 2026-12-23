package parse

import (
	"fmt"
	"strings"
	"testing"
)

// A Dart function-typed parameter, written either way (`T Function() f` or
// `T f()`), positional or named, is a value: calling it calls no method of the
// same name the class or file declares.
func TestDartCallOfAFunctionTypedParameterIsIndirect(t *testing.T) {
	res := parse(t, "a.dart", `class A {
  R when<R>({required R Function(int v) boolean, required R orElse()}) {
    if (x) return boolean(1);
    return orElse();
  }
  R pos<R>(R Function() object, void cb(int a)) { cb(1); return object(); }
  R boolean(int v) => v;
  R other() { boolean(2); return object(); }
}
`)
	var got []string
	for _, r := range res.References {
		if strings.HasPrefix(r.Kind, "reference.call") && (r.Name == "boolean" || r.Name == "orElse" || r.Name == "object" || r.Name == "cb") {
			got = append(got, fmt.Sprintf("%d %s %s", r.Range.Start.Line, r.Name, strings.TrimPrefix(r.Kind, "reference.call")))
		}
	}
	wantList(t, "calls", got, []string{
		"3 boolean " + IndirectCallSuffix,
		"4 orElse " + IndirectCallSuffix,
		"6 cb " + IndirectCallSuffix,
		"6 object " + IndirectCallSuffix,
		"8 boolean ",
		"8 object ",
	})
}
