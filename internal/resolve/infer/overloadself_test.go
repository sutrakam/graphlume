package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// `format(String s)` calls `format(s, DEFAULT)` where the parser did not count
// the arguments: both overloads of Fmt.format allow the call, the earliest
// (the one the call is written in) was taken, and an overload calling its own
// name is far more often delegating than recursing.
func TestAnUndecidedOverloadIsNeverTheOneTheCallSitsIn(t *testing.T) {
	file := "src/Fmt.java"
	self := def(1, "method", file, "Fmt.format", 10)
	self.Line, self.ParamCount = 3, model.KnownArity(1)
	other := def(2, "method", file, "Fmt.format", 10)
	other.Line, other.ParamCount = 8, model.KnownArity(2)
	idx := index(self, other, def(3, "class", file, "Fmt", 10))
	fr := registry.FileRefs{
		FileID: 10, Path: file, Language: "java",
		Symbols: []registry.EnclosingSymbol{
			{ID: 3, Name: "Fmt", StartLine: 1, EndLine: 20, FQN: file + ":Fmt", Kind: "class"},
			{ID: 1, Name: "format", StartLine: 3, EndLine: 5, FQN: file + ":Fmt.format", Kind: "method"},
		},
		Refs: []registry.Reference{callRef(1, "format", model.ReceiverBare, "", 4)},
	}
	edges, _, _ := resolveOne(t, New(idx, Options{}), fr)
	got, ok := edgesByLine(edges)[4]
	if !ok {
		t.Fatalf("no edge; edges %+v", edges)
	}
	if got.dst == 1 {
		t.Errorf("format(...) inside format(String) bound to itself (%+v); the other overload allows the call", got)
	}
	if got.confidence == model.ConfidenceHigh {
		t.Errorf("bound at high (%+v); the argument count did not single one out", got)
	}
}
