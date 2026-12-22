package registry

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// longText is a text just over FTSChunkBytes, so of two pieces, that starts
// with the line first and ends with the line last.
func longText(first, last string) string {
	var b strings.Builder
	b.WriteString(first + "\n")
	for i := 0; b.Len() < FTSChunkBytes+100; i++ {
		fmt.Fprintf(&b, "filler_%d = %d\n", i, i)
	}
	b.WriteString(last + "\n")
	return b.String()
}

func seedTexts(t *testing.T, files map[string]string) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		id, err := w.AddFile(ctx, &model.File{Path: p, Language: "text", ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.IndexFileText(ctx, id, p, files[p]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return r, run.ID
}

// A full-text query is matched one files_fts row at a time, and a file over
// 1 MiB is several rows. A search is about files: it judges such a file whole.
func TestSearchJudgesALongFileWhole(t *testing.T) {
	ctx := context.Background()
	r, _ := seedTexts(t, map[string]string{
		"data/big.py":  longText("alphaword handlePayment", "omegaword closing_marker"),
		"data/half.py": longText("alphaword", "nothing"),
		"a/small.py":   "alphaword omegaword\n",
		"a/alpha.py":   "alphaword\n",
		"a/omega.py":   "omegaword\n",
	})
	for _, c := range []struct {
		query string
		want  []string
	}{
		{`"alphaword" "omegaword"`, []string{"a/small.py", "data/big.py"}},
		{`"alphaword" AND "omegaword"`, []string{"a/small.py", "data/big.py"}},
		{`alphaword omegaword`, []string{"a/small.py", "data/big.py"}},
		{`"alphaw"* "closing marker"`, []string{"data/big.py"}},
		{`"payment" "omegaword"`, []string{"data/big.py"}}, // expanded holds payment
		{`"alphaword" "omegaword" "filler"`, []string{"data/big.py"}},
		{`"big" "alphaword" "omegaword"`, []string{"data/big.py"}}, // big is in the path
		{`content : "big" AND content : "alphaword"`, nil},
		{`content : "alphaword" AND (content : "nowhere" OR content : "omegaword")`, []string{"a/small.py", "data/big.py"}},
		{`"nowhere" OR "alphaword" "omegaword"`, []string{"a/small.py", "data/big.py"}},
		{`"alphaword" "nowhere"`, nil},
		// NOT is about the file too: one piece without omegaword does not
		// make big.py a file without it.
		{`"alphaword" NOT "omegaword"`, []string{"a/alpha.py", "data/half.py"}},
		{`"alphaword" NOT "omegaword" "closing"`, []string{"a/alpha.py", "a/small.py", "data/half.py"}},
		{`"alphaword" OR "omegaword"`, []string{"a/alpha.py", "a/omega.py", "a/small.py", "data/big.py", "data/half.py"}},
	} {
		hits, err := r.SearchFiles(ctx, c.query, 50)
		if err != nil {
			t.Errorf("%s: %v", c.query, err)
			continue
		}
		var got []string
		for _, h := range hits {
			got = append(got, h.Path)
			if h.Score >= 0 {
				t.Errorf("%s: %s scores %v, want a bm25 score below zero", c.query, h.Path, h.Score)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.query, got, c.want)
		}
	}

	// Ranked with the others: the short file that is about the two words comes
	// first, and the limit holds.
	hits, err := r.SearchFiles(ctx, `"alphaword" "omegaword"`, 1)
	if err != nil || len(hits) != 1 || hits[0].Path != "a/small.py" {
		t.Errorf("the best one: %+v %v, want a/small.py", hits, err)
	}
	if _, err := r.SearchFiles(ctx, `"alphaword" AND`, 5); err == nil {
		t.Error("a malformed query is no longer an error")
	}
}

// Which files are stored in pieces is remembered per write position, so an
// edit of the committed run is seen by the next search.
func TestSearchSeesAFileThatGrowsIntoPieces(t *testing.T) {
	ctx := context.Background()
	r, runID := seedTexts(t, map[string]string{"a.txt": "alphaword\n", "b.txt": "other\n"})
	search := func() int {
		t.Helper()
		hits, err := r.SearchFiles(ctx, `"alphaword" "omegaword"`, 5)
		if err != nil {
			t.Fatal(err)
		}
		return len(hits)
	}
	if n := search(); n != 0 {
		t.Fatalf("%d hits before the edit, want 0", n)
	}
	long := longText("alphaword", "omegaword")
	f := &model.File{Path: "a.txt", Language: "text", ContentHash: "new"}
	if err := r.ReplaceFile(ctx, runID, f, nil, nil, WithContent(long), AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	if n := search(); n != 1 {
		t.Errorf("%d hits after the file grew, want 1", n)
	}
	f.ContentHash = "newer"
	if err := r.ReplaceFile(ctx, runID, f, nil, nil, WithContent("alphaword\n"), AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	if n := search(); n != 0 {
		t.Errorf("%d hits after the file shrank, want 0", n)
	}
}

// The Ktor and Laravel passes ask FilesMatchingSuffix for files that hold
// several words.
func TestFilesMatchingSuffixJudgesALongFileWhole(t *testing.T) {
	ctx := context.Background()
	r, runID := seedTexts(t, map[string]string{
		"src/App.kt":   longText("fun Application.module() {}", "install(Authentication)"),
		"src/Other.kt": longText("fun Application.module() {}", "nothing"),
		"src/Small.kt": "fun Application.module() { install(Auth) }\n",
	})
	got, err := r.FilesMatchingSuffix(ctx, runID, `content : "install" AND content : "Application"`, []string{".kt"})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range got {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"src/App.kt", "src/Small.kt"}) {
		t.Errorf("files: %v, want App.kt and Small.kt once each", paths)
	}
}

// Matching a query phrase by phrase gives what the engine gives when every
// file is one row: the operators bind as the engine binds them, and the scores
// of a query with no OR and no NOT are the engine's.
func TestWholeFileMatchingAgreesWithTheEngine(t *testing.T) {
	ctx := context.Background()
	words := []string{"aa", "bb", "cc", "dd"}
	files := map[string]string{}
	for m := 0; m < 1<<len(words); m++ {
		text := "common"
		for i, w := range words {
			if m>>i&1 == 1 {
				text += strings.Repeat(" "+w, i+1)
			}
		}
		files[fmt.Sprintf("f%02d.txt", m)] = text + "\n"
	}
	r, _ := seedTexts(t, files)
	var all []int64
	hits, err := r.SearchFiles(ctx, "common", 100)
	if err != nil || len(hits) != len(files) {
		t.Fatalf("%d files, %v", len(hits), err)
	}
	for _, h := range hits {
		all = append(all, h.FileID)
	}

	var queries []string
	ops := []string{" ", " AND ", " OR ", " NOT "}
	for _, x := range ops {
		for _, y := range ops {
			for _, z := range ops {
				queries = append(queries, `"aa"`+x+`bb`+y+`content : "cc"`+z+`"d"*`)
				if x != " " && y != " " && z != " " {
					queries = append(queries, `aa`+x+`(bb`+y+`cc)`+z+`dd`, `(aa`+x+`bb)`+y+`(cc`+z+`dd)`)
				}
			}
		}
	}
	for _, q := range queries {
		e := parseFTS(q)
		if e == nil {
			t.Errorf("%s: not parsed", q)
			continue
		}
		got, err := e.eval(func(p string) (map[int64]float64, error) { return r.phraseScores(ctx, p, jsonIDs(all)) })
		if err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		want, err := r.phraseScores(ctx, q, jsonIDs(all))
		if err != nil {
			t.Errorf("%s: the engine: %v", q, err)
			continue
		}
		if len(got) != len(want) {
			t.Errorf("%s: %d files, the engine finds %d", q, len(got), len(want))
			continue
		}
		for id, s := range want {
			g, ok := got[id]
			if !ok {
				t.Errorf("%s: file %d is missing", q, id)
			} else if !strings.Contains(q, "OR") && !strings.Contains(q, "NOT") && math.Abs(g-s) > 1e-9 {
				t.Errorf("%s: file %d scores %v, the engine's is %v", q, id, g, s)
			}
		}
	}

	for _, q := range []string{"", `NEAR(aa bb)`, `aa + bb`, `^aa bb`, `{path content} : aa`, `aa AND`, `AND aa`,
		`(aa bb`, `"aa`, `aa-bb cc`, `"..." aa`, `aa NOT`, `* aa`, `content : AND`} {
		if e := parseFTS(q); e != nil {
			t.Errorf("%q is parsed; it is the engine's to answer or refuse", q)
		}
	}
}
