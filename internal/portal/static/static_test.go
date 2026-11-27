package static

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

// hostile is a label built to break out of every context it lands in.
const hostile = "</title><script>alert(1)</script>\x00\x1b\"' onload=x https://evil.example/a & <img class=pwn>"

func hostileDoc(l Layout) *Doc {
	return &Doc{
		Title: hostile, Revision: hostile, Facts: [][2]string{{hostile, hostile}}, Notes: []string{hostile},
		Withheld: 2, Layout: l, Columns: []string{hostile, "B"},
		Nodes: []Node{
			{ID: "a" + hostile, Label: hostile, Tag: hostile, Path: hostile, Line: 3},
			{ID: "b", Label: "b", Col: 1, Group: "a" + hostile},
			{ID: "c", Label: "c", Col: 2},
		},
		Edges: []Edge{
			{From: "a" + hostile, To: "b", Kind: hostile, Confidence: "exact", Count: 3, Seq: 2, Label: hostile},
			{From: "b", To: "c", Kind: "CALLS", Confidence: "bogus", Seq: 1},
			{From: "c", To: "c", Kind: "CALLS", Confidence: "low", Seq: 3},
			{From: "c", To: "a" + hostile, Kind: "CALLS", Confidence: "medium"},
			{From: "missing", To: "c", Kind: "CALLS", Confidence: "high"},
		},
		Sections: []Section{{Title: hostile, Header: []string{hostile}, Rows: [][]string{{hostile}}, Note: hostile}},
	}
}

func TestEveryLayoutEscapesAndStaysWellFormed(t *testing.T) {
	for _, l := range []Layout{Layered, Radial, Clusters, Sequence} {
		var page, svg bytes.Buffer
		if err := WriteHTML(&page, hostileDoc(l)); err != nil {
			t.Fatal(err)
		}
		if err := WriteSVG(&svg, hostileDoc(l)); err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{page.String(), svg.String()} {
			for _, bad := range []string{"<script>alert", "<img", "https://", "\x00", "\x1b", "' onload=x", "\" onload=x"} {
				if strings.Contains(out, bad) {
					t.Errorf("layout %d: the output carries %q unescaped", l, bad)
				}
			}
		}
		if strings.Count(page.String(), "<script>") != 1 {
			t.Errorf("layout %d: the page has a script besides its own", l)
		}
		dec := xml.NewDecoder(bytes.NewReader(svg.Bytes()))
		for {
			_, err := dec.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("layout %d: the SVG is not well-formed: %v", l, err)
			}
		}
		if !strings.Contains(page.String(), "2 items from secret-bearing paths were left out") {
			t.Errorf("layout %d: the withheld count is not stated", l)
		}
	}
}

func TestCSPAllowsOnlyThePagesOwnBlocks(t *testing.T) {
	p := CSP()
	for _, want := range []string{"default-src 'none'", "script-src " + hashSource(Script()), "style-src " + hashSource(pageCSS), "connect-src 'none'"} {
		if !strings.Contains(p, want) {
			t.Errorf("the policy lacks %q: %s", want, p)
		}
	}
	if strings.Contains(p, "unsafe") || strings.Contains(p, "*") || strings.Contains(p, "http") {
		t.Errorf("the policy allows more than the page: %s", p)
	}
}

func TestAssignLayersFollowsEdgesAndSurvivesCycles(t *testing.T) {
	nodes := []Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "x"}, {ID: "y"}}
	edges := []Edge{{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "a", To: "c"}, {From: "x", To: "y"}, {From: "y", To: "x"}}
	AssignLayers(nodes, edges)
	got := map[string]int{}
	for _, n := range nodes {
		got[n.ID] = n.Col
	}
	want := map[string]int{"a": 0, "b": 1, "c": 1, "x": 0, "y": 1}
	for id, col := range want {
		if got[id] != col {
			t.Errorf("%s: column %d, want %d (all: %v)", id, got[id], col, got)
		}
	}
}

func TestMissingRevisionIsSaid(t *testing.T) {
	var b bytes.Buffer
	if err := WriteHTML(&b, &Doc{Title: "t"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "not recorded") {
		t.Error("an index with no revision does not say so")
	}
}
