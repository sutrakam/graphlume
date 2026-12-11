package cli

import (
	stdctx "context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestGraphAnswersWhileEmbeddingPending: `init --semantic --index` publishes
// the graph before it writes a vector. When the embedding job is about to
// start, the index is committed and answers symbol lookups, no vector is
// written, the progress file says the job is pending at 0%, and a search by
// meaning answers lexically with "degraded: embeddings 0% done" (not advice
// to re-index); when init returns, the job has finished and a search by
// meaning is no longer degraded.
func TestGraphAnswersWhileEmbeddingPending(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()

	checked := false
	old := embedJobPending
	t.Cleanup(func() { embedJobPending = old })
	embedJobPending = func(dbPath string) {
		checked = true
		ctx := stdctx.Background()
		db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		reg := registry.New(db)
		cur, err := reg.CurrentRun(ctx)
		if err != nil {
			t.Fatalf("no committed graph when the embedding job starts: %v", err)
		}
		var syms int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM symbols WHERE index_run_id = ?`, cur.ID).Scan(&syms); err != nil {
			t.Fatal(err)
		}
		if syms == 0 {
			t.Error("the committed graph holds no symbol when the embedding job starts")
		}
		if n, _ := vectorCount(t, root); n != 0 {
			t.Errorf("%d vectors were written before the graph was published and the job started", n)
		}
		p, ok := semantic.ReadJob(filepath.Join(filepath.Dir(dbPath), semantic.JobFile))
		if !ok || p.State != semantic.JobPending || p.Percent() != 0 || p.Total != 3 {
			t.Errorf("progress file before the job = %+v (ok %v), want pending, 0 of 3", p, ok)
		}
		out, err := run(t, root, "tool", "call", "search", "query=charge the card", "mode=semantic")
		if err != nil {
			t.Errorf("search by meaning while the job is pending: %v\n%s", err, out)
		}
		if !strings.Contains(out, "degraded: embeddings 0% done") || strings.Contains(out, "run `graphlume index`") {
			t.Errorf("search by meaning while the job is pending does not say it is degraded:\n%s", out)
		}
	}

	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--semantic", "--index")
	if err != nil {
		t.Fatalf("init --semantic --index: %v\n%s%s", err, out, errOut)
	}
	if !checked {
		t.Fatal("init never reached the embedding job")
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Errorf("after init the job wrote %d vectors, want 3", n)
	}
	p, ok := semantic.ReadJob(filepath.Join(root, IndexDir, semantic.JobFile))
	if !ok || !p.Finished() {
		t.Errorf("progress file after init = %+v (ok %v), want done", p, ok)
	}
	if out, err := run(t, root, "tool", "call", "search", "query=charge the card", "mode=semantic"); err != nil || strings.Contains(out, "degraded") {
		t.Errorf("search by meaning after the job finished (%v):\n%s", err, out)
	}
}

// TestInitAtATerminalEmbedsInTheBackground: at a person's terminal init
// starts the embedding job detached and returns with the graph published and
// the job pending; `semantic embed` then finishes it.
func TestInitAtATerminalEmbedsInTheBackground(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	inCI := inCIOrContainer
	inCIOrContainer = func() bool { return false }
	t.Cleanup(func() { inCIOrContainer = inCI })
	t.Setenv("GRAPHLUME_ENRICH", "foreground")
	root := f.project()
	before := detachedCount()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--semantic", "--index")
	if err != nil {
		t.Fatalf("init: %v\n%s%s", err, out, errOut)
	}
	found := false
	for _, args := range detachedSince(before) {
		if len(args) > 3 && args[1] == "semantic" && args[2] == "embed" && args[3] == "--detached" {
			found = true
		}
	}
	if !found {
		t.Fatalf("init at a terminal did not start the embedding job detached: %q\n%s", detachedSince(before), out)
	}
	if n, _ := vectorCount(t, root); n != 0 {
		t.Errorf("init wrote %d vectors in the foreground", n)
	}
	job := filepath.Join(root, IndexDir, semantic.JobFile)
	if p, ok := semantic.ReadJob(job); !ok || p.State != semantic.JobPending {
		t.Errorf("progress file after init = %+v (ok %v), want pending", p, ok)
	}
	st, err := run(t, root, "semantic", "status")
	if err != nil || !strings.Contains(st, "0% done") {
		t.Errorf("semantic status does not show the pending job (%v):\n%s", err, st)
	}

	if out, err := run(t, root, "semantic", "embed"); err != nil {
		t.Fatalf("semantic embed: %v\n%s", err, out)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Errorf("semantic embed wrote %d vectors, want 3", n)
	}
	if p, _ := semantic.ReadJob(job); !p.Finished() {
		t.Errorf("progress file after semantic embed = %+v, want done", p)
	}
}

// TestDisableEndsTheEmbeddingJob: `semantic disable` removes the progress
// file of an unfinished embedding job, so nothing says vectors are coming
// and a detached job still running finds it gone and stops.
func TestDisableEndsTheEmbeddingJob(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	inCI := inCIOrContainer
	inCIOrContainer = func() bool { return false }
	t.Cleanup(func() { inCIOrContainer = inCI })
	t.Setenv("GRAPHLUME_ENRICH", "foreground")
	root := f.project()
	if out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--semantic", "--index"); err != nil {
		t.Fatalf("init: %v\n%s%s", err, out, errOut)
	}
	job := filepath.Join(root, IndexDir, semantic.JobFile)
	if p, ok := semantic.ReadJob(job); !ok || p.Finished() {
		t.Fatalf("progress file after init = %+v (ok %v), want an unfinished job", p, ok)
	}
	if out, err := run(t, root, "semantic", "disable"); err != nil {
		t.Fatalf("disable: %v\n%s", err, out)
	}
	if _, err := os.Lstat(job); !os.IsNotExist(err) {
		t.Errorf("disable left the embedding job's progress file (%v)", err)
	}
}

// TestEmbedJobGuard: a job step goes on only while semantic search is on
// and the progress file is still this job's. The first step may start
// without a file, or from one a previous (killed) job left; after this job
// has written, a missing file or one another process wrote stops it.
func TestEmbedJobGuard(t *testing.T) {
	ctx := stdctx.Background()
	path := filepath.Join(t.TempDir(), semantic.JobFile)
	on := true
	guard := newEmbedJobGuard(path, func() (bool, error) { return on, nil })
	if err := guard(ctx); err != nil {
		t.Fatalf("first step without a progress file: %v", err)
	}
	if err := semantic.WriteJob(path, semantic.JobProgress{RunID: 1, Total: 4, Done: 1, State: semantic.JobRunning}); err != nil {
		t.Fatal(err)
	}
	if err := guard(ctx); err != nil {
		t.Fatalf("step with this job's progress file: %v", err)
	}
	if err := semantic.WriteJob(path, semantic.JobProgress{RunID: 1, Total: 4, Done: 2, State: semantic.JobRunning, PID: os.Getpid() + 1}); err != nil {
		t.Fatal(err)
	}
	if err := guard(ctx); err == nil {
		t.Error("a progress file another process wrote did not stop the job")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := guard(ctx); err == nil {
		t.Error("a removed progress file did not stop the job")
	}

	path2 := filepath.Join(t.TempDir(), semantic.JobFile)
	if err := semantic.WriteJob(path2, semantic.JobProgress{RunID: 1, Total: 4, State: semantic.JobPending, PID: os.Getpid() + 1}); err != nil {
		t.Fatal(err)
	}
	guard2 := newEmbedJobGuard(path2, func() (bool, error) { return on, nil })
	if err := guard2(ctx); err != nil {
		t.Fatalf("first step from the pending file init wrote: %v", err)
	}
	on = false
	if err := guard2(ctx); err == nil {
		t.Error("semantic search turned off did not stop the job")
	}
	broken := newEmbedJobGuard(path2, func() (bool, error) { return false, errors.New("unreadable") })
	if err := broken(ctx); err == nil {
		t.Error("an unreadable consent did not stop the job")
	}
}
