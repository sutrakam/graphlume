package suspect

import (
	"strings"
	"testing"
)

func edge(kind, conf, srcFile, srcLang, dstFile, dstLang string) Edge {
	return Edge{Kind: kind, Confidence: conf, Src: srcFile + "::s", Dst: dstFile + "::d",
		SrcFile: srcFile, DstFile: dstFile, SrcLang: srcLang, DstLang: dstLang, Line: 3}
}

func TestSuspectEdgesCrossLanguage(t *testing.T) {
	var in []Edge
	// Two dense Go files and two dense Python files: two communities.
	for i := 0; i < 4; i++ {
		in = append(in,
			edge("CALLS", "high", "a.go", "go", "b.go", "go"),
			edge("CALLS", "high", "b.go", "go", "a.go", "go"),
			edge("CALLS", "high", "x.py", "python", "y.py", "python"),
			edge("CALLS", "high", "y.py", "python", "x.py", "python"))
	}
	in = append(in,
		edge("CALLS", "low", "a.go", "go", "x.py", "python"),    // crosses language and community
		edge("CALLS", "low", "a.go", "go", "b.go", "go"),        // same language, same community: not suspect
		edge("CALLS", "medium", "b.go", "go", "y.py", "python"), // not low tier: ignored
	)
	got, total, err := Rank(t.Context(), in, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || total != 1 {
		t.Fatalf("want exactly the cross-language low edge, got %+v", got)
	}
	s := got[0]
	if s.Edge.DstFile != "x.py" {
		t.Fatalf("wrong edge ranked: %+v", s)
	}
	joined := strings.Join(s.Reasons, "; ")
	if !strings.Contains(joined, "crosses languages") || !strings.Contains(joined, "crosses communities") {
		t.Fatalf("reasons missing: %q", joined)
	}
}

func TestSuspectEdgesRankedAndLimited(t *testing.T) {
	var in []Edge
	for i := 0; i < 4; i++ {
		in = append(in,
			edge("CALLS", "high", "a.go", "go", "b.go", "go"),
			edge("CALLS", "high", "b.go", "go", "a.go", "go"),
			edge("CALLS", "high", "c.go", "go", "d.go", "go"),
			edge("CALLS", "high", "d.go", "go", "c.go", "go"))
	}
	in = append(in,
		edge("CALLS", "low", "a.go", "go", "c.go", "go"), // community only
		edge("CALLS", "low", "a.go", "go", "q.py", "python"))
	got, total, err := Rank(t.Context(), in, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Edge.DstFile != "q.py" {
		t.Fatalf("cross-language edge should rank first and limit apply: %+v", got)
	}
	if total != 2 {
		t.Fatalf("total counts every candidate before the limit, got %d", total)
	}
}
