package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestNestedTypeNamedWithItsOuterType: `Option.Builder b; b.build()` in Java
// names the Builder declared inside Option, not any type called Builder. With
// two nested Builders in the repository, the bare name alone cannot choose.
func TestNestedTypeNamedWithItsOuterType(t *testing.T) {
	idx := index(
		def(1, "class", "a/Option.java", "Option", 10),
		def(2, "class", "a/Option.java", "Option.Builder", 10),
		def(3, "method", "a/Option.java", "Option.Builder.build", 10),
		def(4, "class", "a/Help.java", "Help", 11),
		def(5, "class", "a/Help.java", "Help.Builder", 11),
		def(6, "method", "a/Help.java", "Help.Builder.build", 11),
	)
	r := New(idx, Options{})
	edges, _, _ := resolveOne(t, r, registry.FileRefs{
		FileID: 20, Path: "a/Main.java", Language: "java",
		Symbols: within(99, "a/Main.java", "Main.run"),
		Refs: []registry.Reference{
			callRef(1, "build", model.ReceiverType, "Option.Builder", 5),
			callRef(2, "build", model.ReceiverType, "Help.Builder", 6),
		},
	})
	got := edgesByLine(edges)
	if got[5].dst != 3 || got[5].confidence != model.ConfidenceHigh {
		t.Errorf("Option.Builder b; b.build() bound as %+v, want Option.Builder.build at high", got[5])
	}
	if got[6].dst != 6 || got[6].confidence != model.ConfidenceHigh {
		t.Errorf("Help.Builder b; b.build() bound as %+v, want Help.Builder.build at high", got[6])
	}
}
