package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestLuaCallOnOwnTable: `data.read()` in the file that declares `local data =
// {}` and `function data.read` binds to that function; with two functions of
// the name in the file, or no table of that name, nothing is chosen.
func TestLuaCallOnOwnTable(t *testing.T) {
	const f = "lua/pl/data.lua"
	tbl := def(1, "variable", f, "data", 20)
	read := def(2, "function", f, "read", 20)
	query := def(3, "function", f, "query", 20)
	query2 := def(4, "function", f, "query", 20)
	r := New(index(tbl, read, query, query2), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: f, Language: "lua", Symbols: within(90, f, "filter"),
		Refs: []registry.Reference{
			{ID: 1, Name: "read", Kind: "reference.call", Receiver: "data", ReceiverKind: model.ReceiverName, Line: 5},
			{ID: 2, Name: "query", Kind: "reference.call", Receiver: "data", ReceiverKind: model.ReceiverName, Line: 6},
			{ID: 3, Name: "read", Kind: "reference.call", Receiver: "other", ReceiverKind: model.ReceiverName, Line: 7},
		},
	})
	got := edgesByLine(edges)
	if b, ok := got[5]; !ok || b.dst != 2 || b.confidence != model.ConfidenceHigh {
		t.Errorf("data.read(): got %+v, want high to read", got[5])
	}
	if b, ok := got[6]; ok && b.confidence == model.ConfidenceHigh {
		t.Errorf("data.query() with two queries in the file: got %+v, want no high edge", b)
	}
	if b, ok := got[7]; ok && b.confidence == model.ConfidenceHigh {
		t.Errorf("other.read(): got %+v, want no high edge", b)
	}
}

// TestLuaSelfMethod: `self:set()` binds to the one method set of the file; a
// plain function of the name is not a method, and two methods choose nothing.
func TestLuaSelfMethod(t *testing.T) {
	const f = "lua/pl/Date.lua"
	set := def(1, "method", f, "set", 20)
	tz := def(2, "function", f, "tzone", 20)
	add1 := def(3, "method", f, "add", 20)
	add2 := def(4, "method", f, "add", 20)
	r := New(index(set, tz, add1, add2), Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: f, Language: "lua", Symbols: within(90, f, "add"),
		Refs: []registry.Reference{
			{ID: 1, Name: "set", Kind: "reference.call", Receiver: "self", ReceiverKind: model.ReceiverSelf, Line: 5},
			{ID: 2, Name: "tzone", Kind: "reference.call", Receiver: "self", ReceiverKind: model.ReceiverSelf, Line: 6},
			{ID: 3, Name: "add", Kind: "reference.call", Receiver: "self", ReceiverKind: model.ReceiverSelf, Line: 7},
		},
	})
	got := edgesByLine(edges)
	if b := got[5]; b.dst != 1 || b.confidence != model.ConfidenceHigh {
		t.Errorf("self:set(): got %+v, want high to set", b)
	}
	for _, l := range []int{6, 7} {
		if b, ok := got[l]; ok && b.confidence == model.ConfidenceHigh {
			t.Errorf("line %d: got %+v, want no high edge", l, b)
		}
	}
}
