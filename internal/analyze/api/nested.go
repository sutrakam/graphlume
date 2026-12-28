package api

import (
	"sort"
	"strings"
)

// Source text comes from any repository, so what is read from it is bounded:
// a path that is composed longer than maxRoutePath is shown as unread, and an
// expression longer than maxPathExpr is not evaluated.
const (
	maxRoutePath = 4 << 10
	maxPathExpr  = 8 << 10
	// maxPathDepth is how many constants may be defined through one another,
	// and how deep parentheses and templates in a path may nest.
	maxPathDepth = 32
	// maxBodyGap is the longest text read between a function's parameters and
	// its body: a return type, a where clause.
	maxBodyGap = 4 << 10
)

// nestedSpans answers which of a file's functions, types or blocks an offset
// is in without comparing it with every one of them.
type nestedSpans struct {
	spans []scanArg // by start
	outer []int     // the span each one is written in, -1 for none
}

// newNestedSpans takes spans in any order; at gives indexes into the result's
// spans.
func newNestedSpans(spans []scanArg) nestedSpans {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	n := nestedSpans{spans: spans, outer: make([]int, len(spans))}
	open := -1
	for i, s := range spans {
		for open >= 0 && spans[open].End <= s.Start {
			open = n.outer[open]
		}
		n.outer[i], open = open, i
	}
	return n
}

// at is the innermost span holding an offset, or -1.
func (n nestedSpans) at(off int) int {
	i := sort.Search(len(n.spans), func(i int) bool { return n.spans[i].Start > off }) - 1
	for i >= 0 && n.spans[i].End <= off {
		i = n.outer[i]
	}
	return i
}

// bodyOpen is the offset of the first of stops after a function's parameters,
// or -1.
func bodyOpen(code string, params int, stops string) int {
	if i := strings.IndexAny(code[params:min(len(code), params+maxBodyGap)], stops); i >= 0 {
		return params + i
	}
	return -1
}

// firsts is, for each call, the first call of the chain it is written in.
func (v *codeView) firsts() []int {
	v.build()
	out := make([]int, len(v.calls))
	for i, c := range v.calls {
		out[i] = i
		if c.Prev >= 0 && c.Prev < i {
			out[i] = out[c.Prev]
		}
	}
	return out
}
