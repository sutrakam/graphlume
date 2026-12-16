package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// `os.proc(cmd).call()`: the producing call constructs a class (a Scala case
// class called without `new`), so what it returns is that class, and `call` is
// its member, not another `call` of the repository.
func TestACallOnAConstructionIsAMemberOfTheConstructedClass(t *testing.T) {
	idx := index(
		def(8, "class", "os/src/ProcessOps.scala", "proc", 16),
		def(9, "function", "os/src/ProcessOps.scala", "proc.call", 16),
		def(10, "function", "os/src/Other.scala", "Other.call", 17),
	)
	file := "os/test/src/TestUtil.scala"
	r := New(idx, Options{Layout: NewLayout([]string{"os/src/ProcessOps.scala", "os/src/Other.scala", file}, nil)})
	producer := registry.Reference{ID: 1, Name: "proc", Kind: "reference.call", ReceiverKind: model.ReceiverName, Receiver: "os", Line: 5, Col: 8}
	use := registry.Reference{ID: 2, Name: "call", Kind: "reference.call", ReceiverKind: model.ReceiverExpr, Receiver: model.OpaqueReceiver, Line: 5, Col: 30, ValueLine: 5, ValueCol: 8}
	es, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 99, Path: file, Language: "scala", Symbols: within(90, file, "TestUtil.isInstalled"),
		Refs: []registry.Reference{producer, use},
	})
	var got []int64
	for _, e := range es {
		got = append(got, e.DstID)
	}
	if len(got) != 2 || got[0] != 8 || got[1] != 9 {
		t.Errorf("os.proc(x).call(): got %v, want [8 9]", got)
	}
}
