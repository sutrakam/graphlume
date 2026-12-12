package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// cancellingEmbedder cancels the job's context at its n-th embedding: the
// process killed part-way through a step.
type cancellingEmbedder struct {
	semantic.Embedder
	at, calls int
	cancel    context.CancelFunc
}

func (c *cancellingEmbedder) Embed(text string) semantic.Vector {
	c.calls++
	if c.calls == c.at {
		c.cancel()
	}
	return c.Embedder.Embed(text)
}

// TestEmbeddingJobResumesAfterKill: the job embeds in committed steps. A job
// killed in its second step keeps the first step's vectors and a progress
// file saying how far it got; the next job embeds only the rest, and ends
// with the vectors a single EmbedRun would have written.
func TestEmbeddingJobResumesAfterKill(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	path := filepath.Join(t.TempDir(), semantic.JobFile)
	model := tinyModel(t)

	killed, cancel := context.WithCancel(ctx)
	defer cancel()
	first := &cancellingEmbedder{Embedder: model, at: 2, cancel: cancel}
	_, err := RunEmbedJob(killed, reg, EmbedOptions{Model: first, ModelSHA256: "sha-tiny"}, path, EmbedJobConfig{Batch: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("killed job returned %v, want context.Canceled", err)
	}
	if n := len(embeddingRows(t, db)); n != 1 {
		t.Fatalf("after the kill the index holds %d vectors, want the first step's 1", n)
	}
	p, ok := semantic.ReadJob(path)
	if !ok || p.State != semantic.JobRunning || p.Done != 1 || p.Total != 4 || p.RunID != run {
		t.Fatalf("progress after the kill = %+v (ok %v), want run %d, 1 of 4, running", p, ok, run)
	}
	if cur, _ := VectorsCurrent(ctx, reg, run, EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}); cur {
		t.Error("a half-done job reads as current")
	}

	again := &countingEmbedder{Embedder: model}
	final, err := RunEmbedJob(ctx, reg, EmbedOptions{Model: again, ModelSHA256: "sha-tiny"}, path, EmbedJobConfig{Batch: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := again.calls.Load(); got != 3 {
		t.Errorf("the resumed job embedded %d symbols, want only the 3 left", got)
	}
	if !final.Finished() || final.Done != 4 || final.Total != 4 {
		t.Errorf("final progress = %+v, want 4 of 4, done", final)
	}
	if p, _ := semantic.ReadJob(path); !p.Finished() || p.Percent() != 100 {
		t.Errorf("progress file after the job = %+v, want done", p)
	}
	if cur, err := VectorsCurrent(ctx, reg, run, EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}); err != nil || !cur {
		t.Errorf("after the job the vectors are not current (%v)", err)
	}

	// The same bytes as one EmbedRun over a fresh copy.
	reg2, db2, run2 := seedSymbols(t, paymentSymbols())
	if _, err := EmbedRun(ctx, reg2, run2, EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}); err != nil {
		t.Fatal(err)
	}
	want, got := embeddingRows(t, db2), embeddingRows(t, db)
	if len(want) != len(got) {
		t.Fatalf("job wrote %d vectors, EmbedRun %d", len(got), len(want))
	}
	for fqn, w := range want {
		if string(got[fqn]) != string(w) {
			t.Errorf("%s: the job's vector differs from EmbedRun's", fqn)
		}
	}
}

// lockWatchingEmbedder records whether the index lock was held while it
// embedded.
type lockWatchingEmbedder struct {
	semantic.Embedder
	locked      *bool
	underLock   int
	unlockedRun int
}

func (l *lockWatchingEmbedder) Embed(text string) semantic.Vector {
	if *l.locked {
		l.underLock++
	} else {
		l.unlockedRun++
	}
	return l.Embedder.Embed(text)
}

// TestEmbeddingJobEmbedsOutsideTheLock: the job computes a step's vectors
// without the index lock and takes it only to write them, so an update of
// the graph never waits for the model.
func TestEmbeddingJobEmbedsOutsideTheLock(t *testing.T) {
	ctx := context.Background()
	reg, _, _ := seedSymbols(t, paymentSymbols())
	path := filepath.Join(t.TempDir(), semantic.JobFile)
	locked := false
	m := &lockWatchingEmbedder{Embedder: tinyModel(t), locked: &locked}
	lock := func(context.Context) (func(), error) {
		if locked {
			return nil, errors.New("lock taken twice")
		}
		locked = true
		return func() { locked = false }, nil
	}
	final, err := RunEmbedJob(ctx, reg, EmbedOptions{Model: m, ModelSHA256: "sha-tiny"}, path, EmbedJobConfig{Batch: 2, Lock: lock})
	if err != nil {
		t.Fatal(err)
	}
	if !final.Finished() || final.Done != 4 {
		t.Fatalf("final progress = %+v, want 4 of 4, done", final)
	}
	if m.underLock != 0 || m.unlockedRun != 4 {
		t.Errorf("embedded %d symbols under the index lock and %d outside it, want 0 and 4", m.underLock, m.unlockedRun)
	}
}

// TestEmbeddingJobStopsWhenItMayNotGoOn: the job asks, under the index lock
// and before each write, whether it may go on. Once it may not (semantic
// search was turned off, or the job was taken over), it writes nothing more
// and records no run: the vectors a disable removed do not come back.
func TestEmbeddingJobStopsWhenItMayNotGoOn(t *testing.T) {
	ctx := context.Background()
	reg, db, run := seedSymbols(t, paymentSymbols())
	path := filepath.Join(t.TempDir(), semantic.JobFile)
	model := tinyModel(t)
	steps := 0
	stop := errors.New("semantic search is off")
	cont := func(context.Context) error {
		steps++
		if steps > 1 {
			return stop
		}
		return nil
	}
	_, err := RunEmbedJob(ctx, reg, EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}, path, EmbedJobConfig{Batch: 1, Continue: cont})
	if !errors.Is(err, ErrEmbedJobStopped) || !errors.Is(err, stop) {
		t.Fatalf("stopped job returned %v, want ErrEmbedJobStopped wrapping the reason", err)
	}
	if n := len(embeddingRows(t, db)); n != 1 {
		t.Errorf("the stopped job left %d vectors, want only the first step's 1", n)
	}
	if cur, _ := VectorsCurrent(ctx, reg, run, EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}); cur {
		t.Error("a stopped job recorded its run")
	}
}

// TestEmbeddingJobMovesOnlyTheVectorCount: each step that commits vectors
// moves the run's vector write count, so the semantic matrix builds its
// next generation with them, and leaves the mutation sequence and the graph
// write count alone, so the views that read no vectors (the CSR, the
// catalogue, the symbol index) are not sent to read the run again.
func TestEmbeddingJobMovesOnlyTheVectorCount(t *testing.T) {
	ctx := context.Background()
	reg, _, run := seedSymbols(t, paymentSymbols())
	before, err := reg.CatalogueFingerprint(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), semantic.JobFile)
	if _, err := RunEmbedJob(ctx, reg, EmbedOptions{Model: tinyModel(t), ModelSHA256: "sha-tiny"}, path, EmbedJobConfig{Batch: 2}); err != nil {
		t.Fatal(err)
	}
	after, err := reg.CatalogueFingerprint(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if after.MutationSeq != before.MutationSeq || after.Writes != before.Writes {
		t.Errorf("committing vectors moved the graph position: seq %d->%d, writes %d->%d",
			before.MutationSeq, after.MutationSeq, before.Writes, after.Writes)
	}
	if after.VectorWrites <= before.VectorWrites {
		t.Errorf("vector write count %d after the job, was %d: committing vectors did not move it",
			after.VectorWrites, before.VectorWrites)
	}
}
