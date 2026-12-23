package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestCSharpGenericTwinIsToldByTypeArguments: `Options` and `Options<T>` are two
// classes that happen to share a name and a directory. `new Options { }` names
// the non-generic one and `new Options<int>()` the generic one; neither is a
// part of the other.
func TestCSharpGenericTwinIsToldByTypeArguments(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Options.cs":         "public class Options : Options<object>\n{\n}\n",
		"Options.TResult.cs": "public class Options<TResult>\n{\n    public int N;\n}\n",
		"Use.cs": `class U
{
    void Plain() { var o = new Options { }; }
    void Generic() { var o = new Options<int>(); }
}
`})
	atLeastHigh := model.ConfidenceHigh
	requireEdge(t, got, "Use.cs:U.Plain", "Options.cs:Options", atLeastHigh)
	forbidEdge(t, got, "Use.cs:U.Plain", "Options.TResult.cs:Options")
	requireEdge(t, got, "Use.cs:U.Generic", "Options.TResult.cs:Options", atLeastHigh)
	forbidEdge(t, got, "Use.cs:U.Generic", "Options.cs:Options")
}
