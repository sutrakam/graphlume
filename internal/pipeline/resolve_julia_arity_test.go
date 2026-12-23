package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Julia dispatches on the positional arguments of a call: `nrow(df)` and
// `nrow(df, col)` are two methods of one function, and a call passing two
// reaches the second. A keyword argument (after `;`, or written `k=v` in a
// call) takes no part in dispatch, a positional default (`b=2`) makes a method
// take a range of counts, and a splat an open tail. Where the count leaves one
// method, the call binds it, also when the module's own method of the name
// takes another count and the one that fits is in an included file; where it
// leaves several (they differ by type), the binding stays low.
func TestJuliaCallsChooseTheMethodByPositionalCount(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Project.toml": "name = \"Frames\"\nuuid = \"5b0d5d1c-0000-0000-0000-000000000002\"\n",
		"src/Frames.jl": `module Frames

include("one.jl")
include("two.jl")

width(df) = 0

function run(df)
    nrow(df, 2)
    nrow(df; skip=true)
    pad(df)
    pad(df, 1, 2)
    gather(df, 1, 2, 3)
    kind(df, 1)
    width(df, 1)
end

end
`,
		"src/one.jl": `function nrow(df; skip=false)
    0
end

pad(df, n=1) = df

gather(df) = df

kind(df, x::Int) = 1
kind(df, x::String) = 2
`,
		"src/two.jl": `function nrow(df, col)
    1
end

pad(df, a, b) = df

gather(df, rest...) = df

width(df, c) = c
`,
	})
	run := "src/Frames.jl:Frames.run"
	type dst struct {
		fqn  string
		line int
	}
	edges := map[dst]langEdge{}
	for _, e := range got {
		if e.Src == run && e.Kind == model.EdgeCalls {
			edges[dst{e.Dst, e.DstLine}] = e
		}
	}
	for _, w := range []dst{
		{"src/two.jl:nrow", 1},   // nrow(df, 2): two positional
		{"src/one.jl:nrow", 1},   // nrow(df; skip=true): one positional
		{"src/one.jl:pad", 5},    // pad(df): the default fills n
		{"src/two.jl:pad", 5},    // pad(df, 1, 2)
		{"src/two.jl:gather", 7}, // gather(df, 1, 2, 3): the splat takes the rest
		{"src/two.jl:width", 9},  // width(df, 1): the module's own width takes one
	} {
		e, ok := edges[w]
		if !ok {
			t.Errorf("no call to %s:%d; calls: %v", w.fqn, w.line, edges)
			continue
		}
		if e.Confidence == model.ConfidenceLow {
			t.Errorf("%s:%d at low, the count chose it: %+v", w.fqn, w.line, e)
		}
	}
	for _, wrong := range []dst{{"src/one.jl:gather", 7}} {
		if e, ok := edges[wrong]; ok {
			t.Errorf("gather(df, 1, 2, 3) reached the one-argument method: %+v", e)
		}
	}
	for d, e := range edges {
		if d.fqn == "src/one.jl:kind" && e.Confidence != model.ConfidenceLow {
			t.Errorf("kind has two methods of the count, told apart by type: want low, got %+v", e)
		}
	}
}
