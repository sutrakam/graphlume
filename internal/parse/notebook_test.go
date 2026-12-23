package parse

import (
	"context"
	"strings"
	"testing"
)

// TestNotebookDefinitionsAreAtTheNotebooksLines: a notebook is parsed as the
// Python in its code cells, and each definition is reported at the line of the
// .ipynb file that holds it.
func TestNotebookDefinitionsAreAtTheNotebooksLines(t *testing.T) {
	t.Parallel()
	src := `{
 "cells": [
  {
   "cell_type": "markdown",
   "source": ["def in_markdown(): pass"]
  },
  {
   "cell_type": "code",
   "outputs": [],
   "source": [
    "import math\n",
    "def area(r):\n",
    "    return math.pi * r * r"
   ]
  }
 ]
}`
	p := NewRegistry().ForFile("analysis/report.ipynb")
	if p == nil || p.Language() != "python" {
		t.Fatalf("a notebook is not parsed as Python (parser %v)", p)
	}
	res, err := p.Parse(context.Background(), "analysis/report.ipynb", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, "def area") {
			want = i + 1
		}
	}
	found := false
	for _, s := range res.Symbols {
		if s.Name == "in_markdown" {
			t.Error("a markdown cell was parsed as code")
		}
		if s.Name == "area" {
			found = true
			if s.Range.Start.Line != want {
				t.Errorf("area is at line %d, the notebook has it at %d", s.Range.Start.Line, want)
			}
		}
	}
	if !found {
		t.Fatalf("no definition of area (status %s, %v)", res.Status, res.Err)
	}
}
