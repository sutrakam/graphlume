package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// sinkIndex is a RegistrySink over a fresh database, with what is needed to
// read back what it wrote.
type sinkIndex struct {
	db     *store.DB
	reg    *registry.Registry
	writer *registry.Writer
	sink   *RegistrySink
	run    int64
}

func newSinkIndex(t *testing.T, ctx context.Context) *sinkIndex {
	t.Helper()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "i.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return &sinkIndex{db: db, reg: reg, writer: w, sink: NewRegistrySink(w), run: run.ID}
}

// commit flushes and commits the run, and returns the search rows by path.
func (x *sinkIndex) commit(t *testing.T, ctx context.Context) map[string]string {
	t.Helper()
	if err := x.sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := x.writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := x.reg.CommitRun(ctx, x.run); err != nil {
		t.Fatal(err)
	}
	// files_fts is contentless: the text comes from file_blobs, and the
	// expanded column's words, in order, from the index itself.
	if _, err := x.db.ExecContext(ctx,
		`CREATE VIRTUAL TABLE IF NOT EXISTS temp.fts_terms USING fts5vocab('main', 'files_fts', 'instance')`); err != nil {
		t.Fatal(err)
	}
	rows, err := x.db.QueryContext(ctx, `
		SELECT f.path, gl_file_blob(fb.zstd, fb.raw_len) || char(0) || COALESCE((
		         SELECT group_concat(term, ' ') FROM (
		           SELECT term FROM temp.fts_terms v
		            WHERE v.doc = m.fts_rowid AND v.col = 'expanded' ORDER BY v.offset)), '')
		  FROM files_fts_map m
		  JOIN files f       ON f.id = m.file_id
		  JOIN file_blobs fb ON fb.file_id = m.file_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, c string
		if err := rows.Scan(&p, &c); err != nil {
			t.Fatal(err)
		}
		out[p] = c
	}
	return out
}

func goroutinesCreated(t *testing.T) uint64 {
	t.Helper()
	s := []metrics.Sample{{Name: "/sched/goroutines-created:goroutines"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		t.Fatalf("%s is not available", s[0].Name)
	}
	return s[0].Value.Uint64()
}

// TestWriteFileStartsNoGoroutinePerRow: writing a file's rows under a context
// that can be cancelled does not start a goroutine for each row. The SQLite
// driver watches a cancellable context for the length of every statement with
// a goroutine of its own, and the writer, which writes every row of a run one
// after another, paid for two thread wake-ups a row.
func TestWriteFileStartsNoGoroutinePerRow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	x := newSinkIndex(t, ctx)

	var src strings.Builder
	src.WriteString("package p\n\nfunc F() {\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&src, "\tg%d()\n", i)
	}
	src.WriteString("}\n")
	root := t.TempDir()
	writeTree(t, root, map[string]string{"p/f.go": src.String()})
	var facts []FileFacts
	if _, err := runnerFor(t, root, Options{Workers: 1}).Run(ctx, SinkFunc(func(_ context.Context, f FileFacts) error {
		facts = append(facts, f)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if len(facts) != 1 || len(facts[0].References) < 300 {
		t.Fatalf("want one file with 300 references, got %d files", len(facts))
	}

	before := goroutinesCreated(t)
	if err := x.sink.WriteFile(ctx, facts[0]); err != nil {
		t.Fatal(err)
	}
	if n := goroutinesCreated(t) - before; n > 20 {
		t.Errorf("writing one file of %d rows started %d goroutines", len(facts[0].References), n)
	}
	x.commit(t, ctx)
}

// preparingSink records the PrepareFile calls the Runner makes.
type preparingSink struct {
	writerSink
	prepared atomic.Int64
	early    atomic.Int64 // files written that had not been prepared
}

func (s *preparingSink) PrepareFile(f *FileFacts) {
	s.prepared.Add(1)
	f.File.ParseError += "\x00prepared"
}

func (s *preparingSink) WriteFile(ctx context.Context, f FileFacts) error {
	if !strings.HasSuffix(f.File.ParseError, "\x00prepared") {
		s.early.Add(1)
	}
	return s.writerSink.WriteFile(ctx, f)
}

// TestRunPreparesFilesOnTheWorkers: a sink that can prepare a file has it
// prepared by the parse worker, before it reaches the writer, so that work
// runs in parallel and not in the writer's turn. It goes on while the writer
// is busy.
func TestRunPreparesFilesOnTheWorkers(t *testing.T) {
	root := manyFiles(t, 100)
	s := &preparingSink{writerSink: writerSink{block: make(chan struct{}), blocked: make(chan struct{})}}
	const workers = 2
	window := int64(workers * writeWindowPerWorker)

	done := make(chan error, 1)
	go func() {
		_, err := runnerFor(t, root, Options{Workers: workers}).Run(context.Background(), s)
		done <- err
	}()
	<-s.blocked
	deadline := time.Now().Add(5 * time.Second)
	for s.prepared.Load() < window && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	during := s.prepared.Load()
	close(s.block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.check(t)
	if during != window {
		t.Errorf("%d files prepared while the first write was held; want the window, %d", during, window)
	}
	if s.prepared.Load() != 100 || s.early.Load() != 0 {
		t.Errorf("%d prepared, %d written unprepared; want 100 and 0", s.prepared.Load(), s.early.Load())
	}
}

// TestPreparedFilesAreWrittenAsBefore: a file the workers prepared is stored
// exactly as one that was not: the same redacted search text, the same
// expanded identifiers, the same count of secrets removed.
func TestPreparedFilesAreWrittenAsBefore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cfg/db.go":   "package cfg\n\nconst dbPassword = \"hunter2andmorehunter2\"\n\nfunc OpenPaymentGateway() {}\n",
		"cfg/.env":    "STRIPE_SECRET_KEY=sk_live_abcdefghijklmnop1234\n",
		"svc/main.go": "package svc\n\nfunc HandleUserRequest() { OpenPaymentGateway() }\n",
		"README.md":   "# Readme\n\nSee HandleUserRequest.\n",
	})
	index := func(hide bool) (map[string]string, int, string) {
		x := newSinkIndex(t, ctx)
		var sink Sink = x.sink
		if hide {
			// SinkFunc has no PrepareFile: every file reaches WriteFile as
			// it was parsed.
			sink = SinkFunc(x.sink.WriteFile)
		}
		if _, err := runnerFor(t, root, Options{Workers: 3, Parsers: parse.NewRegistry()}).Run(ctx, sink); err != nil {
			t.Fatal(err)
		}
		text := x.commit(t, ctx)
		d, err := x.reg.RegistryDigest(ctx, x.run)
		if err != nil {
			t.Fatal(err)
		}
		return text, x.sink.SecretsRedacted(), d
	}
	wantText, wantSecrets, wantDigest := index(true)
	gotText, gotSecrets, gotDigest := index(false)
	if wantSecrets == 0 {
		t.Fatal("the fixture's secrets were not found; the test proves nothing")
	}
	if gotSecrets != wantSecrets {
		t.Errorf("%d secrets redacted when prepared, %d when not", gotSecrets, wantSecrets)
	}
	if gotDigest != wantDigest {
		t.Errorf("registry digest differs when prepared")
	}
	if len(gotText) != len(wantText) || len(wantText) == 0 {
		t.Fatalf("%d search rows when prepared, %d when not", len(gotText), len(wantText))
	}
	for p, want := range wantText {
		if gotText[p] != want {
			t.Errorf("%s: search row differs when prepared:\n got %q\nwant %q", p, gotText[p], want)
		}
	}
}
