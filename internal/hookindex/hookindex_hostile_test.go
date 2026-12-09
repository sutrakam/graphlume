package hookindex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

type fixture struct {
	t    *testing.T
	db   *store.DB
	root string
	run  int64
	ids  map[string]int64
}

// newFixture opens an in-memory store with one committed run and a repository
// directory. Files written through add exist both on disk and in the index.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	res, err := db.Writer().ExecContext(context.Background(),
		`INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 1, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	run, _ := res.LastInsertId()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, db: db, root: root, run: run, ids: map[string]int64{}}
}

func (f *fixture) add(rel, body string) {
	f.t.Helper()
	f.write(rel, body)
	f.index(rel, []byte(body))
}

func (f *fixture) write(rel, body string) {
	f.t.Helper()
	p := filepath.Join(f.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) index(rel string, indexed []byte) {
	f.t.Helper()
	r, err := f.db.Writer().ExecContext(context.Background(),
		`INSERT INTO files (index_run_id, path, language, content_hash, size_bytes) VALUES (?,?,?,?,?)`,
		f.run, rel, "go", fs.HashBytes(indexed), len(indexed))
	if err != nil {
		f.t.Fatal(err)
	}
	f.ids[rel], _ = r.LastInsertId()
}

func (f *fixture) sym(id int64, rel, name, kind string, start, end int) {
	f.t.Helper()
	_, err := f.db.Writer().ExecContext(context.Background(), `
		INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn, start_line, end_line, exported, confidence, source)
		VALUES (?,?,?,?,?,?,?,?,1,'high','source_code')`,
		id, f.run, f.ids[rel], kind, name, rel+"#"+name, start, end)
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) call(src, dst int64, evidenceFile string, line int) {
	f.t.Helper()
	_, err := f.db.Writer().ExecContext(context.Background(), `
		INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		VALUES (?,?,?,'CALLS','high',?,?,0,'source_code')`, f.run, src, dst, evidenceFile, line)
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) index_() *Index {
	f.t.Helper()
	x, err := New(context.Background(), f.db, f.root)
	if err != nil || x == nil {
		f.t.Fatalf("New = %v, %v", x, err)
	}
	return x
}

const goSrc = "package a\n\nfunc Charge() {}\n\nfunc Refund() {\n\tCharge()\n}\n"

func TestHookindexHostileNoCommittedRunIsNil(t *testing.T) {
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	x, err := New(context.Background(), db, t.TempDir())
	if x != nil || err != nil {
		t.Fatalf("New on an empty store = %v, %v; want nil, nil", x, err)
	}
}

func TestHookindexHostileRelRefusesEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, p := range []string{"../x", "a/../../x", outside, filepath.Join(outside, "f.go")} {
		if rel, ok := Rel(root, p); ok && !strings.Contains(p, "link") {
			t.Errorf("Rel(%q) = %q, true; want outside", p, rel)
		}
	}
	if rel, ok := Rel(root, "a/b.go"); !ok || rel != "a/b.go" {
		t.Errorf("Rel inside = %q, %v", rel, ok)
	}
	if rel, ok := Rel(root, filepath.Join(root, "a", "b.go")); !ok || rel != "a/b.go" {
		t.Errorf("Rel abs inside = %q, %v", rel, ok)
	}
	// A name that merely begins with two dots is inside, not an escape.
	if rel, ok := Rel(root, "..hidden/x.go"); !ok || rel != "..hidden/x.go" {
		t.Errorf("Rel(..hidden) = %q, %v", rel, ok)
	}
}

func TestHookindexHostileFileOutsideRepoIsNotKnown(t *testing.T) {
	f := newFixture(t)
	f.add("a.go", goSrc)
	x := f.index_()
	got, err := x.File(context.Background(), filepath.Join(t.TempDir(), "a.go"))
	if got != nil || err != nil {
		t.Fatalf("File outside root = %v, %v", got, err)
	}
	if o, err := x.Outline(context.Background(), "../a.go"); o != nil || err != nil {
		t.Fatalf("Outline outside root = %v, %v", o, err)
	}
}

func TestHookindexHostileFileAnswersOnlyWhenBytesMatch(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.add("a.go", goSrc)
	f.sym(1, "a.go", "Charge", "function", 3, 3)
	f.sym(2, "a.go", "Refund", "function", 5, 7)
	f.sym(3, "a.go", "Heading", "heading", 1, 1)
	x := f.index_()

	got, err := x.File(ctx, "a.go")
	if err != nil || got == nil {
		t.Fatalf("File = %v, %v", got, err)
	}
	if got.Lines != 7 || len(got.Symbols) != 2 {
		t.Fatalf("File = %+v, want 7 lines and the 2 code definitions (heading excluded)", got)
	}

	// The file changes after it was indexed: no answer, never a wrong line.
	f.write("a.go", "// new line\n"+goSrc)
	if got, err := x.File(ctx, "a.go"); got != nil || err != nil {
		t.Fatalf("stale file answered: %v, %v", got, err)
	}
	if s, _, err := x.Enclosing(ctx, "a.go", 6); s != nil || err != nil {
		t.Fatalf("stale file enclosing: %v, %v", s, err)
	}
	// Outline is the one answer that does not require the bytes to match.
	if o, err := x.Outline(ctx, "a.go"); err != nil || o == nil || len(o.Symbols) != 2 {
		t.Fatalf("Outline = %+v, %v", o, err)
	}
}

func TestHookindexHostileUnreadableAndSecretFilesAreNotKnown(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.index("missing.go", []byte(goSrc)) // indexed, deleted from disk
	f.add(".env", "TOKEN=abc\n")
	f.add("big.go", strings.Repeat("x", MaxFileBytes+1))
	x := f.index_()
	for _, p := range []string{"missing.go", ".env", "big.go", "never-indexed.go"} {
		if got, err := x.File(ctx, p); got != nil || err != nil {
			t.Errorf("File(%q) = %v, %v; want not known", p, got, err)
		}
	}
	if o, err := x.Outline(ctx, ".env"); o != nil || err != nil {
		t.Errorf("Outline of a secret-bearing path = %v, %v", o, err)
	}
}

func TestHookindexHostileSymlinkOutOfRepoIsNotKnown(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	outside := filepath.Join(t.TempDir(), "secret.go")
	if err := os.WriteFile(outside, []byte(goSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.root, "escape.go")); err != nil {
		t.Skip("symlinks unavailable")
	}
	f.index("escape.go", []byte(goSrc))
	if got, err := f.index_().File(ctx, "escape.go"); got != nil || err != nil {
		t.Fatalf("a link out of the repository was answered: %v, %v", got, err)
	}
}

func TestHookindexHostileFileWithContentSkipsDisk(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.index("a.go", []byte(goSrc)) // not on disk
	f.sym(1, "a.go", "Charge", "function", 3, 3)
	x := f.index_()
	got, err := x.FileWithContent(ctx, "a.go", []byte(goSrc))
	if err != nil || got == nil || len(got.Symbols) != 1 {
		t.Fatalf("FileWithContent = %+v, %v", got, err)
	}
	if got, err := x.FileWithContent(ctx, "a.go", []byte("different")); got != nil || err != nil {
		t.Fatalf("mismatched content answered: %v, %v", got, err)
	}
	if got, err := x.FileWithContent(ctx, "nope.go", []byte(goSrc)); got != nil || err != nil {
		t.Fatalf("unindexed file answered: %v, %v", got, err)
	}
	if got, err := x.FileWithContent(ctx, "../a.go", []byte(goSrc)); got != nil || err != nil {
		t.Fatalf("path outside answered: %v, %v", got, err)
	}
}

func TestHookindexHostileEnclosingPicksInnermost(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	body := strings.Repeat("x\n", 20)
	f.add("a.go", body)
	f.sym(1, "a.go", "Outer", "class", 1, 20)
	f.sym(2, "a.go", "Inner", "method", 5, 8)
	f.sym(3, "a.go", "Table", "table", 6, 7)
	x := f.index_()
	s, src, err := x.Enclosing(ctx, "a.go", 6)
	if err != nil || s == nil || s.Name != "Inner" || string(src) != body {
		t.Fatalf("Enclosing(6) = %+v, %v", s, err)
	}
	if s, _, _ := x.Enclosing(ctx, "a.go", 15); s == nil || s.Name != "Outer" {
		t.Fatalf("Enclosing(15) = %+v", s)
	}
	for _, line := range []int{0, -3, 21, 1 << 30} {
		if s, _, err := x.Enclosing(ctx, "a.go", line); s != nil || err != nil {
			t.Errorf("Enclosing(%d) = %+v, %v; want nil", line, s, err)
		}
	}
}

func TestHookindexHostileLookupFramesCallersAndGoesQuietWhenStale(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.add("a.go", goSrc)
	f.add("b.go", "package a\n\nfunc Other() { Charge() }\n")
	f.sym(1, "a.go", "Charge", "function", 3, 3)
	f.sym(2, "a.go", "Refund", "function", 5, 7)
	f.sym(3, "b.go", "Other", "function", 3, 3)
	f.sym(4, "a.go", "Charge", "heading", 1, 1)
	f.call(2, 1, "a.go", 6)
	f.call(3, 1, "b.go", 3)
	x := f.index_()

	syms, total, err := x.Lookup(ctx, "Charge", 10, 10)
	if err != nil || len(syms) != 1 || total != 1 {
		t.Fatalf("Lookup = %+v total=%d err=%v", syms, total, err)
	}
	if syms[0].TotalCallers != 2 || len(syms[0].Callers) != 2 {
		t.Fatalf("callers = %+v", syms[0])
	}
	if known, err := x.Known(ctx, "Charge"); err != nil || !known {
		t.Fatalf("Known(Charge) = %v, %v", known, err)
	}
	for _, name := range []string{"Heading", "", "Nope", "Ch%", "Charge'; DROP TABLE files;--"} {
		if known, err := x.Known(ctx, name); err != nil || known {
			t.Errorf("Known(%q) = %v, %v", name, known, err)
		}
	}
	if syms, _, _ := x.Lookup(ctx, "Charge", 10, 1); len(syms) != 1 || len(syms[0].Callers) != 1 || syms[0].TotalCallers != 2 {
		t.Fatalf("one caller requested: %+v", syms)
	}

	// A caller's file changed: no line may be offered, so no answer at all.
	f.write("b.go", "// drift\n\n\n\nfunc Other() { Charge() }\n")
	if syms, _, err := x.Lookup(ctx, "Charge", 10, 10); err != nil || len(syms) != 0 {
		t.Fatalf("stale caller still answered: %+v, %v", syms, err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := x.Lookup(cctx, "Charge", 10, 10); err == nil {
		t.Fatal("cancelled context must surface an error")
	}
}

func TestHookindexHostileResolve(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.add("svc/pay/charge.go", goSrc)
	f.add("svc/refund/charge.go", goSrc)
	f.add("svc/pay/only_one.go", goSrc)
	f.add("svc/a_b/x.go", goSrc)
	f.add("svc/aXb/x.go", goSrc)
	x := f.index_()

	cases := []struct {
		name, p, hint, want string
	}{
		{"exact path", "svc/pay/charge.go", "", "svc/pay/charge.go"},
		{"dot slash", "./svc/pay/charge.go", "", "svc/pay/charge.go"},
		{"absolute", filepath.Join(f.root, "svc/pay/charge.go"), "", "svc/pay/charge.go"},
		{"unique base name", "only_one.go", "", "svc/pay/only_one.go"},
		{"ambiguous without hint", "charge.go", "", ""},
		{"ambiguous settled by hint", "charge.go", "svc/refund", "svc/refund/charge.go"},
		{"hint that matches none", "charge.go", "svc/other", ""},
		{"percent is literal", "%.go", "", ""},
		{"underscore is literal", "a_b/x.go", "", "svc/a_b/x.go"},
		{"parent escape", "../charge.go", "", ""},
		{"empty", "", "", ""},
		{"dot", ".", "", ""},
		{"outside absolute", filepath.Join(t.TempDir(), "charge.go"), "", ""},
	}
	for _, c := range cases {
		got, err := x.Resolve(ctx, c.p, c.hint)
		if err != nil || got != c.want {
			t.Errorf("%s: Resolve(%q, %q) = %q, %v; want %q", c.name, c.p, c.hint, got, err, c.want)
		}
	}
}

func TestHookindexHostileCountLines(t *testing.T) {
	for in, want := range map[string]int{"": 0, "\n": 1, "a": 1, "a\n": 1, "a\nb": 2, "a\n\n": 2} {
		if got := CountLines([]byte(in)); got != want {
			t.Errorf("CountLines(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestHookindexHostileHashCacheAgreesWithDisk(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.add("a.go", goSrc)
	x := f.index_()
	// A nil cache and a nil index of hashes both fall back to hashing the bytes.
	if got, err := x.File(ctx, "a.go"); err != nil || got == nil {
		t.Fatalf("File = %v, %v", got, err)
	}
	if x.hashOf("a.go", []byte(goSrc)) != fs.HashBytes([]byte(goSrc)) {
		t.Fatal("hashOf without a cache must be the content hash")
	}
}
