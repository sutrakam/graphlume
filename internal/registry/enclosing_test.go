package registry

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// callerSymbols is a Python file as FileSymbols returns it:
//
//	 1 @route(make())            endpoint GET /x stands on this line
//	 2 def handler(x=dep()):
//	 3     return make()
//	 5 def outer():
//	 6     @route(make())
//	 7     def inner(x=dep()):
//	 8         return make()
//	10 class C:
//	11     @route(make())
//	12     def m(self, x=dep()):
//	13         return make()
func callerSymbols() []EnclosingSymbol {
	s := []EnclosingSymbol{
		{ID: 1, Kind: "endpoint", Name: "GET /x", StartLine: 1, EndLine: 1},
		{ID: 2, Kind: "function", Name: "handler", StartLine: 2, EndLine: 3, EndCol: 17},
		{ID: 3, Kind: "function", Name: "outer", StartLine: 5, EndLine: 8, EndCol: 21},
		{ID: 4, Kind: "function", Name: "inner", StartLine: 7, StartCol: 4, EndLine: 8, EndCol: 21},
		{ID: 5, Kind: "class", Name: "C", StartLine: 10, EndLine: 13, EndCol: 21},
		{ID: 6, Kind: "function", Name: "m", StartLine: 12, StartCol: 4, EndLine: 13, EndCol: 21},
	}
	SortEnclosing(s)
	return s
}

func TestHeaderScopeIsTheScopeTheDefinitionIsWrittenIn(t *testing.T) {
	syms := callerSymbols()
	for _, c := range []struct {
		line, col int
		part      model.HeaderPart
		want      int64 // 0: the file's own code
	}{
		{1, 1, model.HeaderDecorator, 0},  // not the endpoint on the line
		{2, 14, model.HeaderSignature, 0}, // handler's default: the module
		{6, 5, model.HeaderDecorator, 3},  // inner's decorator: outer
		{7, 16, model.HeaderSignature, 3}, // inner's default: outer
		{11, 5, model.HeaderDecorator, 5}, // m's decorator: the class body
		{12, 18, model.HeaderSignature, 5},
	} {
		got, found := HeaderScope(syms, c.line, c.col, c.part)
		if got != c.want || found != (c.want != 0) {
			t.Errorf("HeaderScope(%d:%d, %d) = %d, %v; want %d", c.line, c.col, c.part, got, found, c.want)
		}
	}
}

func TestCallerAtIsByPositionAndNeverAnEndpoint(t *testing.T) {
	syms := callerSymbols()
	for _, c := range []struct {
		line, col int
		want      int64
	}{{1, 1, 0}, {3, 11, 2}, {8, 15, 4}, {6, 5, 3}, {13, 15, 6}, {11, 5, 5}, {9, 0, 0}} {
		if got, _ := CallerAt(syms, c.line, c.col); got != c.want {
			t.Errorf("CallerAt(%d:%d) = %d, want %d", c.line, c.col, got, c.want)
		}
	}
	if !IsStandIn(syms, 1) || IsStandIn(syms, 2) {
		t.Errorf("only the endpoint is a stand-in")
	}
	// An extractor that records no columns: by lines.
	plain := []EnclosingSymbol{{ID: 7, Kind: "function", StartLine: 1, EndLine: 9}, {ID: 8, Kind: "function", StartLine: 3, EndLine: 5}}
	if got, _ := CallerAt(plain, 4, 0); got != 8 {
		t.Errorf("CallerAt without columns = %d, want 8", got)
	}
}

func TestNestedInNarrowsOnlyInward(t *testing.T) {
	syms := callerSymbols()
	if got, ok := NestedIn(syms, 3, 8, 15); !ok || got != 4 {
		t.Errorf("NestedIn(outer, a line of inner) = %d, %v; want inner", got, ok)
	}
	if _, ok := NestedIn(syms, 4, 8, 15); ok {
		t.Errorf("inner is already the innermost")
	}
	if _, ok := NestedIn(syms, 2, 8, 15); ok {
		t.Errorf("inner is not written inside handler")
	}
	if inside, known := HoldsLine(syms, 2, 1); inside || !known {
		t.Errorf("handler's lines do not hold its decorator's line")
	}
	if _, known := HoldsLine(syms, 1, 1); known {
		t.Errorf("an endpoint has no span to hold a line")
	}
}

// TestTwinInScope: two functions `index`, each with a nested `generate`. A
// use inside the first reaches the first's.
func TestTwinInScope(t *testing.T) {
	syms := []EnclosingSymbol{
		{ID: 1, Kind: "function", Name: "index", StartLine: 1, EndLine: 4, EndCol: 21},
		{ID: 2, Kind: "function", Name: "generate", StartLine: 2, StartCol: 4, EndLine: 3, EndCol: 16},
		{ID: 3, Kind: "function", Name: "index", StartLine: 6, EndLine: 9, EndCol: 21},
		{ID: 4, Kind: "function", Name: "generate", StartLine: 7, StartCol: 4, EndLine: 8, EndCol: 16},
	}
	SortEnclosing(syms)
	if got, ok := TwinInScope(syms, []int64{2, 4}, 4, 11); !ok || got != 2 {
		t.Errorf("a use in the first index reaches generate %d, %v; want 2", got, ok)
	}
	if got, ok := TwinInScope(syms, []int64{2, 4}, 9, 11); !ok || got != 4 {
		t.Errorf("a use in the second index reaches generate %d, %v; want 4", got, ok)
	}
	// A recursive use inside a twin reaches that twin.
	if got, ok := TwinInScope(syms, []int64{2, 4}, 3, 8); !ok || got != 2 {
		t.Errorf("a use inside the first generate reaches %d, %v; want 2", got, ok)
	}
	// Two definitions at the top level are not told apart by scope.
	if _, ok := TwinInScope(syms, []int64{1, 3}, 20, 0); ok {
		t.Errorf("top-level twins must be left to the compiler's choice")
	}
}
