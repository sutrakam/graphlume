package registry

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func TestFTSChunksBoundEachPieceAndKeepTheText(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := 0; b.Len() < 3*FTSChunkBytes; i++ {
		fmt.Fprintf(&b, "line_%d = value_%d\n", i, i)
	}
	text := b.String()
	pieces := ftsChunks(text)
	if len(pieces) < 3 {
		t.Fatalf("%d pieces for %d bytes", len(pieces), len(text))
	}
	for i, p := range pieces {
		if len(p) > FTSChunkBytes {
			t.Errorf("piece %d holds %d bytes", i, len(p))
		}
		if i < len(pieces)-1 && !strings.HasSuffix(p, "\n") {
			t.Errorf("piece %d does not end at a line: %q", i, p[len(p)-20:])
		}
	}
	if strings.Join(pieces, "") != text {
		t.Error("the pieces do not make up the text")
	}
	if got := ftsChunks("short\n"); len(got) != 1 || got[0] != "short\n" {
		t.Errorf("a short text is one piece: %q", got)
	}
	// One long line: cut after a separator, never inside a word.
	long := strings.Repeat("abcdefg ", FTSChunkBytes/4)
	for i, p := range ftsChunks(long) {
		if len(p) > FTSChunkBytes || (i == 0 && !strings.HasSuffix(p, " ")) {
			t.Errorf("piece %d of one long line: %d bytes, ends %q", i, len(p), p[len(p)-3:])
		}
	}
}

// CLI end-to-end IN-D3: one file's text was one files_fts row, and FTS5 held
// every distinct word of it in memory at once (a 16 MB file of distinct
// identifiers took 1 GB). A long text is now several rows; every reader still
// answers one file, once.
func TestALongFileIsSeveralRowsAndOneAnswer(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("first_marker alphaword\n")
	for i := 0; b.Len() < 2*FTSChunkBytes+100; i++ {
		fmt.Fprintf(&b, "filler_%d = %d\n", i, i)
	}
	b.WriteString("omegaword closing_marker\n")
	long := b.String()
	longID, err := w.AddFile(ctx, &model.File{Path: "data/big.py", Language: "python", ContentHash: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	shortID, err := w.AddFile(ctx, &model.File{Path: "a/small.py", Language: "python", ContentHash: "h2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, longID, "data/big.py", long); err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, shortID, "a/small.py", "alphaword omegaword first_marker\n"); err != nil {
		t.Fatal(err)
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

	rowsOf := func(id int64) int {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts_map WHERE file_id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rowsOf(longID); n != 3 {
		t.Fatalf("the long file has %d files_fts rows, want 3", n)
	}
	if n := rowsOf(shortID); n != 1 {
		t.Fatalf("the short file has %d rows, want 1", n)
	}

	hits, err := r.SearchFiles(ctx, "filler", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Path != "data/big.py" {
		t.Errorf("search for a word in every piece: %+v, want data/big.py once", hits)
	}
	if text, ok, err := r.FileText(ctx, run.ID, "data/big.py"); err != nil || !ok || text != long {
		t.Errorf("FileText: ok=%v err=%v, %d bytes of %d", ok, err, len(text), len(long))
	}
	ms, _, err := r.IdentifierMentions(ctx, run.ID, "first_marker")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Errorf("mentions of first_marker: %+v, want one per file", ms)
	}

	// The two words sit in the first and the last piece: no one row holds
	// both, and the file must still not be ruled out.
	ids, ok, err := r.FilesHoldingWords(ctx, run.ID, [][]string{{"alphaword", "omegaword"}})
	if err != nil || !ok {
		t.Fatalf("FilesHoldingWords: %v %v", ok, err)
	}
	if _, in := ids[longID]; !in {
		t.Errorf("a file whose words are in different pieces was ruled out: %v", ids)
	}
	if _, in := ids[shortID]; !in {
		t.Errorf("the one-row file was ruled out: %v", ids)
	}
	ids, _, err = r.FilesHoldingWords(ctx, run.ID, [][]string{{"alphaword", "nowhereword"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("a word no file holds still kept %v", ids)
	}

	// Rewriting the stored text keeps it in pieces, and leaves no stale row.
	changes, err := r.StoredFileTextChanges(ctx, func(path, text string) string {
		return strings.ReplaceAll(text, "alphaword", "betaword")
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("%d changed files, want 2 (one entry per file)", len(changes))
	}
	if err := r.RewriteStoredFileText(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if n := rowsOf(longID); n != 3 {
		t.Errorf("after the rewrite the long file has %d rows, want 3", n)
	}
	if hits, err := r.SearchFiles(ctx, "alphaword", 10); err != nil || len(hits) != 0 {
		t.Errorf("the old word is still found: %+v %v", hits, err)
	}
	if hits, err := r.SearchFiles(ctx, "betaword", 10); err != nil || len(hits) != 2 {
		t.Errorf("the new word: %+v %v, want both files", hits, err)
	}
	var orphans int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'filler' AND rowid NOT IN (SELECT fts_rowid FROM files_fts_map)`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Errorf("%d files_fts rows map to no file after the rewrite", orphans)
	}
}

// The text readers the route passes use (PHP mounts, ASP.NET conventions, the
// route guard pass) return a long file once, though several of its files_fts
// rows match, and the PHP mount finder judges its words across pieces.
func TestRouteTextReadersAnswerALongFileOnce(t *testing.T) {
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
	long := func(first, last, line string) string {
		var b strings.Builder
		b.WriteString(first + "\n")
		for i := 0; b.Len() < 2*FTSChunkBytes+100; i++ {
			fmt.Fprintf(&b, line+"\n", i)
		}
		b.WriteString(last + "\n")
		return b.String()
	}
	files := map[string]string{
		"routes/web.php":  long("$r->resource('a');", "$r->group(['prefix' => 'x']);", "// withRouting %d"),
		"src/Startup.cs":  long("// conventions", "// conventions", "// conventions %d"),
		"app/settings.py": long("MIDDLEWARE = []", "MIDDLEWARE += []", "# MIDDLEWARE %d"),
	}
	for path, text := range files {
		id, err := w.AddFile(ctx, &model.File{Path: path, Language: "text", ContentHash: path})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.IndexFileText(ctx, id, path, text); err != nil {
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
	once := func(name string, got []FileText, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 1 || got[0].Path != want || got[0].Content != files[want] {
			paths := make([]string, len(got))
			for i, f := range got {
				paths[i] = f.Path
			}
			t.Errorf("%s: %v, want %s once with its whole text", name, paths, want)
		}
	}
	php, err := r.PHPMountFiles(ctx, run.ID)
	once("PHPMountFiles", php, err, "routes/web.php")
	cs, err := r.CSharpFilesMatching(ctx, run.ID, `content : "conventions"`)
	once("CSharpFilesMatching", cs, err, "src/Startup.cs")
	py, err := r.FilesMatchingSuffix(ctx, run.ID, `content : "MIDDLEWARE"`, []string{".py"})
	once("FilesMatchingSuffix", py, err, "app/settings.py")

	// resource and prefix sit only in the first and the last piece of the
	// PHP file, withRouting in every piece: the file is found by the pair too.
	only, err := r.chunkedFilesHolding(ctx, run.ID, [][]string{{"resource", "prefix"}})
	if err != nil || len(only) != 1 {
		t.Errorf("the pair across pieces: %v %v, want the PHP file", only, err)
	}
}
