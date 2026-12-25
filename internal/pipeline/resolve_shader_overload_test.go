package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestShaderOverloads: a shader function is overloaded by its parameters. The
// argument count picks one, and where it does not the first is a guess.
func TestShaderOverloads(t *testing.T) {
	const body = `
float ov(float a) { return a; }
float ov(VEC a, VEC b) { return a.x; }
float same(float a) { return a; }
float same(VEC a) { return a.x; }
float one(float a) { return a; }
void none(void) { }
void pair() { ov(VEC(1.0), VEC(2.0)); }
void single() { ov(1.0); }
void guess() { same(VEC(1.0)); }
void plain() { one(1.0); none(); }
`
	src := func(vec string) string { return strings.ReplaceAll(body, "VEC", vec) }
	want := []string{"guess > %s:same low", "plain > %s:one", "plain > %s:none"}
	for _, c := range []struct{ file, src string }{{"a.glsl", src("vec3")}, {"a.hlsl", src("float3")}} {
		edges := langEdges(t, map[string]string{c.file: c.src})
		lines := map[string]int{}
		for _, e := range edges {
			if e.Dst == c.file+":ov" {
				lines[strings.TrimPrefix(e.Src, c.file+":")] = e.DstLine
				if e.Confidence != model.ConfidenceHigh {
					t.Errorf("%s: %s > ov is %s, want high", c.file, e.Src, e.Confidence)
				}
			}
		}
		if lines["pair"] != 3 || lines["single"] != 2 {
			t.Errorf("%s: calls of ov reach the definitions on lines %v, want pair 3 and single 2", c.file, lines)
		}
		var rest []string
		for _, w := range want {
			rest = append(rest, fmt.Sprintf(w, c.file))
		}
		rest = append(rest, "pair > "+c.file+":ov", "single > "+c.file+":ov")
		runScopeCases(t, []scopeCase{{name: c.file, in: c.file, files: map[string]string{c.file: c.src}, want: rest}})
	}
}

// TestHLSLQualifiedCall: a call written with a namespace or a struct in front.
func TestHLSLQualifiedCall(t *testing.T) {
	runScopeCases(t, []scopeCase{{name: "hlsl", in: "a.hlsl", files: map[string]string{
		"lib.hlsl": "namespace Util {\n  float Half(float x) { return x * 0.5; }\n  namespace Deep { float Third(float x) { return x / 3; } }\n}\n",
		"a.hlsl": `#include "lib.hlsl"
struct T { static float make(float x) { return x; } };
float a(float x) { return Util::Half(x); }
float b(float x) { return Util::Deep::Third(x); }
float c(float x) { return T::make(x); }
float d(float x) { return Missing::Half(x); }
`}, want: []string{"a > lib.hlsl:Half", "b > lib.hlsl:Third", "c > a.hlsl:T.make"}}})
}
