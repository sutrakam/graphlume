package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// DataFrames.jl writes `function Base.length(itr::Iterators.PartitionIterator{...})`
// (src/abstractdataframe/abstractdataframe.jl:2986): one more method of Base's
// length, which runs only for that argument type. Every `length(v)` in the
// module, `length(Set(col))` (:836) among them, was bound high to it. A
// function the module defines on its own name stays high.
func TestJuliaAMethodAddedToBaseIsNoHighBindingOfTheName(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/Frames.jl": `module Frames

struct Parts
    n::Int
end

function Base.length(p::Parts)
    return p.n
end

Base.size(p::Parts) = (p.n,)

function count_unique(col)
    return length(Set(col))
end

function ncols(p)
    return size(p)
end

function own(x)
    return x
end

function uses_own(x)
    return own(x)
end

end
`,
	})
	seen := map[string]bool{}
	for _, e := range got {
		if e.Kind != model.EdgeCalls {
			continue
		}
		switch {
		case strings.HasSuffix(e.Dst, ".length"), strings.HasSuffix(e.Dst, ".size"):
			seen[e.Dst] = true
			if e.Confidence == model.ConfidenceHigh {
				t.Errorf("%s -> %s bound %s (%s); a method added to Base's function is at most medium", e.Src, e.Dst, e.Confidence, e.Reason)
			}
		case strings.HasSuffix(e.Dst, ".own"):
			seen[e.Dst] = true
			if e.Confidence != model.ConfidenceHigh {
				t.Errorf("%s -> %s bound %s; the module's own function is high", e.Src, e.Dst, e.Confidence)
			}
		}
	}
	if !seen["src/Frames.jl:Frames.own"] {
		t.Errorf("no call of own; edges: %+v", got)
	}
}
