package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestSearchFindsALongFileWhoseWordsAreFarApart: a file over 1 MiB is indexed
// in pieces, and a search whose words must all match finds it when they are in
// different ones, listed once with the lines that hold them.
func TestSearchFindsALongFileWhoseWordsAreFarApart(t *testing.T) {
	parallelTest(t)
	var b strings.Builder
	b.WriteString("alphaword = 1\n")
	lines := 1
	for ; b.Len() < registry.FTSChunkBytes+100; lines++ {
		fmt.Fprintf(&b, "filler_%d = %d\n", lines, lines)
	}
	b.WriteString("omegaword = 2\n")
	text := b.String()
	sess := newTestServer(t, func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		f := model.File{Path: "data/big.py", Language: "python", ContentHash: "h", ParseStatus: "ok"}
		id, err := w.AddFile(ctx, &f)
		if err != nil {
			panic(err)
		}
		if err := w.IndexFileText(ctx, id, f.Path, text); err != nil {
			panic(err)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
	})
	for _, args := range []map[string]any{
		{"query": "alphaword omegaword"},
		{"query": "omegaword AND alphaword", "within": "data"},
	} {
		got, res := answer(t, sess, "search", args)
		if res.IsError {
			t.Fatal(got)
		}
		if n := rowCount(got); n != 1 || !strings.Contains(got, "data/big.py") {
			t.Errorf("%v: %d files, want data/big.py once:\n%s", args, n, got)
		}
		for _, want := range []string{"1: alphaword = 1", fmt.Sprintf("%d: omegaword = 2", lines+1)} {
			if !strings.Contains(got, want) {
				t.Errorf("%v: the answer lacks line %q:\n%s", args, want, got)
			}
		}
	}
	if got, _ := answer(t, sess, "search", map[string]any{"query": "alphaword NOT omegaword"}); strings.Contains(got, "data/big.py") {
		t.Errorf("a file that holds the excluded word is listed:\n%s", got)
	}
	expanded, _ := answer(t, sess, "search", map[string]any{"query": "alphaword omegaword", "expand": []string{"unrelatedName"}})
	if !strings.Contains(expanded, "data/big.py") {
		t.Errorf("search with expand terms misses the file:\n%s", expanded)
	}
}
