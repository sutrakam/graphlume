package cli

import (
	stdctx "context"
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
// meaning would say so; when init returns, the job has finished.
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
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			t.Fatalf("no committed graph when the embedding job starts: %v", err)
		}
		var syms int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM symbols WHERE index_run_id = ?`, run.ID).Scan(&syms); err != nil {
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
