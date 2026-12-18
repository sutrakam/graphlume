package parse

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// headerCalls lists the calls of a Python source as "line name part".
func headerCalls(t *testing.T, src string) []string {
	t.Helper()
	part := map[model.HeaderPart]string{model.HeaderNone: "body", model.HeaderDecorator: "decorator", model.HeaderSignature: "signature"}
	var out []string
	for _, r := range parsePython(t, src).References {
		if !strings.Contains(r.Kind, "call") {
			continue
		}
		out = append(out, fmt.Sprintf("%d %s %s", r.Range.Start.Line, r.Name, part[r.Header]))
	}
	sort.Strings(out)
	return out
}

// TestPythonHeaderCallsAreMarked: Python runs a decorator expression, a
// parameter's default value and an annotation when the `def` statement runs,
// in the scope that holds the statement. The parser says which calls are
// written there, so the resolver can name that scope as their caller and not
// the function being defined.
func TestPythonHeaderCallsAreMarked(t *testing.T) {
	got := headerCalls(t, `import fastapi

@app.get("/items", dependencies=[Depends(verify)])
def read_items(q: Annotated[str, Query()] = default_value(), *, k=lambda: late()) -> make_type():
    return body_call(lambda: also_body())

@register(make_name())
class Decorated(base_factory()):
    attr = class_body()

    @fastapi.validator("x")
    async def method(self, x=method_default()):
        def inner(y=inner_default()):
            return inner_body()
        return x
`)
	want := []string{
		"11 validator decorator",
		"12 method_default signature",
		"13 inner_default signature",
		"14 inner_body body",
		"3 Depends decorator",
		"3 get decorator",
		"4 Query signature",
		"4 default_value signature",
		"4 late signature",
		"4 make_type signature",
		"5 also_body body",
		"5 body_call body",
		"7 make_name decorator",
		"7 register decorator",
		// A class's base list and its body stay with the class.
		"8 base_factory body",
		"9 class_body body",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("header calls:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
