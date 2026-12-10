package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func excerptFixture(t *testing.T, text string) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := w.AddFile(ctx, &model.File{Path: "a/a.go", Language: "go", ContentHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, id, "a/a.go", text); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return r, run.ID
}

func TestFileExcerptsDecodesOncePerFile(t *testing.T) {
	r, run := excerptFixture(t, "l1\nl2\nl3\nl4\nl5\n")
	n := 0
	fileTextDecoded = func(string) { n++ }
	t.Cleanup(func() { fileTextDecoded = nil })
	spans := []Span{{"a/a.go", 1, 2}, {"a/a.go", 3, 1}, {"a/a.go", 5, 3}}
	got, err := r.FileExcerpts(context.Background(), run, spans)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("decoded %d times, want 1", n)
	}
	if got[spans[0]] != "l1\nl2" || got[spans[1]] != "l3" || got[spans[2]] != "l5\n" {
		t.Fatalf("got %v", got)
	}
}

func TestExcerptsUnchanged(t *testing.T) {
	text := "a\nb\nc\n"
	for _, tc := range []struct{ start, lines int }{{1, 1}, {2, 5}, {0, 2}, {-3, 1}, {3, 1}, {4, 1}, {9, 1}, {1, 0}, {1, 3}} {
		all := strings.Split(text, "\n")
		start := tc.start - 1
		if start < 0 {
			start = 0
		}
		ln := tc.lines
		if ln <= 0 {
			ln = 20
		}
		want := ""
		if start < len(all) {
			end := min(start+ln, len(all))
			want = strings.Join(all[start:end], "\n")
		}
		if got := lineWindow(text, tc.start, tc.lines); got != want {
			t.Errorf("lineWindow(%d,%d) = %q, want %q", tc.start, tc.lines, got, want)
		}
	}
}
