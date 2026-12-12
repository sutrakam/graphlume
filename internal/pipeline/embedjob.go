package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// DefaultEmbedJobBatch is how many symbols one step of the embedding job
// embeds and commits: small enough that a killed job loses seconds of work,
// large enough that the commits cost nothing next to the embedding. The
// batch is embedded before the index lock is taken, so its size does not
// bound how long the lock is held.
const DefaultEmbedJobBatch = 2048

// EmbedJobConfig configures RunEmbedJob.
type EmbedJobConfig struct {
	// Batch is the symbols per step; 0 is DefaultEmbedJobBatch.
	Batch int
	// Lock, when set, takes the index's write lock and returns its
	// release. A step computes its vectors without it and takes it only to
	// write them, so the graph stays writable while the model runs.
	Lock func(ctx context.Context) (unlock func(), err error)
	// Continue, when set, is asked under the lock before each step writes:
	// an error stops the job with nothing more written, wrapped in
	// ErrEmbedJobStopped. A job that loaded its model before semantic
	// search was turned off must not write vectors back after the disable
	// removed them.
	Continue func(ctx context.Context) error
}

// ErrEmbedJobStopped is the error of a job that Continue stopped.
var ErrEmbedJobStopped = errors.New("the embedding job stopped")

// RunEmbedJob brings the committed index's vectors up to date as a
// resumable job, after the graph is published: semantic search never holds
// the graph up. Each step embeds at most Batch symbols without a vector and
// commits them, and the progress file at progressPath records how far the
// job is (see semantic.RunJob). A job that is killed keeps every step it
// committed; the next one embeds only the symbols still without a vector.
//
// The vectors are those EmbedRun writes: the same text, the same model, the
// same bytes. The last step runs EmbedRun itself, which finds every vector
// unchanged and records the run, cap and text recipe in semantic_meta, so
// VectorsCurrent holds only once the job is done.
//
// Each step reads the run that is committed then: a job that outlives an
// update of the index embeds the new revision, not the old one.
func RunEmbedJob(ctx context.Context, reg *registry.Registry, o EmbedOptions, progressPath string, cfg EmbedJobConfig) (semantic.JobProgress, error) {
	if o.Model == nil {
		return semantic.JobProgress{}, errors.New("pipeline: RunEmbedJob needs a model")
	}
	batch := cfg.Batch
	if batch <= 0 {
		batch = DefaultEmbedJobBatch
	}
	return semantic.RunJob(ctx, progressPath, func(ctx context.Context) (semantic.JobProgress, error) {
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		// The model runs here, before the lock: an update of the graph
		// meanwhile is caught when the vectors are written.
		vectors, err := embedMissing(ctx, reg, run.ID, o, batch)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		if cfg.Lock != nil {
			unlock, err := cfg.Lock(ctx)
			if err != nil {
				return semantic.JobProgress{}, err
			}
			defer unlock()
		}
		if cfg.Continue != nil {
			if err := cfg.Continue(ctx); err != nil {
				return semantic.JobProgress{}, fmt.Errorf("%w: %w", ErrEmbedJobStopped, err)
			}
		}
		// The run committed now, which an update may have replaced since
		// the vectors were computed: writeStep keeps only those that still
		// fit it.
		run, err = reg.CurrentRun(ctx)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		done, total, err := writeStep(ctx, reg, run.ID, o, vectors)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		if done >= total {
			// Every vector is written; EmbedRun records the run in
			// semantic_meta (and applies the cap, which a step never
			// trims to). With every vector present it embeds nothing; a
			// run over the cap is its to embed whole, under the lock.
			st, err := EmbedRun(ctx, reg, run.ID, o)
			if err != nil {
				return semantic.JobProgress{}, err
			}
			done, total = st.Kept, st.Kept
		}
		return semantic.JobProgress{RunID: run.ID, Done: done, Total: total}, nil
	})
}

// EmbedJobProgress reports how far runID's vectors are, as the job counts
// them: eligible symbols within the cap, and how many of them hold a vector.
func EmbedJobProgress(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions) (semantic.JobProgress, error) {
	eligible, err := reg.CountEmbeddable(ctx, runID, embeddableKindNames())
	if err != nil {
		return semantic.JobProgress{}, err
	}
	have, _, err := reg.EmbeddingStats(ctx, runID)
	if err != nil {
		return semantic.JobProgress{}, err
	}
	limit := o.MaxSymbols
	if limit <= 0 {
		limit = config.DefaultSemanticMaxSymbols
	}
	total := int(min(eligible, int64(limit)))
	return semantic.JobProgress{RunID: runID, Total: total, Done: min(int(have), total)}, nil
}

// sameModel reports whether the stored vectors are o's model's.
func sameModel(meta map[string]string, o EmbedOptions) bool {
	return meta["model_id"] == o.Model.ModelID() && meta["model_sha256"] == o.ModelSHA256 &&
		meta["dim"] == strconv.Itoa(o.Model.Dim())
}

// embedMissing computes, from a read-only snapshot and without the index
// lock, the vectors of at most limit of runID's symbols that have none
// (every symbol, when the stored vectors are another model's). It writes
// nothing. A run with more eligible symbols than the cap gets none: the
// capped pass is EmbedRun's, which alone knows which symbols the cap keeps.
func embedMissing(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions, limit int) ([]registry.StoredEmbedding, error) {
	capN := o.MaxSymbols
	if capN <= 0 {
		capN = config.DefaultSemanticMaxSymbols
	}
	rtx, err := reg.ReadEmbeddings(ctx)
	if err != nil {
		return nil, err
	}
	defer rtx.Rollback()
	meta, err := rtx.Meta(ctx)
	if err != nil {
		return nil, err
	}
	var eligible int
	var missing []registry.EmbeddingSource
	if sameModel(meta, o) {
		eligible, missing, err = rtx.Missing(ctx, runID, embeddableKindNames())
	} else {
		// writeStep deletes every vector of the old model first.
		missing, err = rtx.Sources(ctx, runID, embeddableKindNames())
		eligible = len(missing)
	}
	if err != nil {
		return nil, err
	}
	rtx.Rollback()
	if eligible > capN {
		return nil, nil
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].SymbolID < missing[j].SymbolID })
	n := min(limit, len(missing))
	out := make([]registry.StoredEmbedding, 0, n)
	for _, s := range missing[:n] {
		text := EmbeddingText(s)
		sum := sha256.Sum256([]byte(text))
		out = append(out, embedOne(o.Model, s.SymbolID, text, sum))
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeStep writes, in one committed transaction, those of vectors whose
// symbol is still one of runID's without a vector and still has the text
// the vector was computed from; the rest an update replaced since, and a
// later step embeds them again. It reports how many eligible symbols hold a
// vector after it (done) out of how many will (total). The caller holds the
// index lock.
//
// A model change deletes every vector first, as EmbedRun does. A run with
// more eligible symbols than the cap is left to EmbedRun whole: the step
// reports it done.
func writeStep(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions, vectors []registry.StoredEmbedding) (done, total int, err error) {
	capN := o.MaxSymbols
	if capN <= 0 {
		capN = config.DefaultSemanticMaxSymbols
	}
	tx, err := reg.BeginEmbeddings(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	meta, err := tx.Meta(ctx)
	if err != nil {
		return 0, 0, err
	}
	if !sameModel(meta, o) {
		if _, err := tx.ClearAll(ctx); err != nil {
			return 0, 0, err
		}
		// The vectors are this model's from here; run_id stays unset until
		// EmbedRun records the finished run.
		if err := tx.SetMeta(ctx, map[string]string{
			"model_id": o.Model.ModelID(), "model_sha256": o.ModelSHA256, "dim": strconv.Itoa(o.Model.Dim()), "run_id": "",
		}); err != nil {
			return 0, 0, err
		}
	}
	eligible, missing, err := tx.Missing(ctx, runID, embeddableKindNames())
	if err != nil {
		return 0, 0, err
	}
	if eligible > capN {
		// The capped pass is EmbedRun's; the step has nothing it may write.
		return 0, 0, nil
	}
	want := make(map[int64][sha256.Size]byte, len(missing))
	for _, s := range missing {
		want[s.SymbolID] = sha256.Sum256([]byte(EmbeddingText(s)))
	}
	written := 0
	for _, e := range vectors {
		sum, ok := want[e.SymbolID]
		if !ok || !bytes.Equal(sum[:], e.TextHash) {
			continue
		}
		if err := tx.Put(ctx, e); err != nil {
			return 0, 0, err
		}
		delete(want, e.SymbolID)
		written++
	}
	if written > 0 {
		// A new generation, so a searcher reloads and finds the new
		// vectors while the job goes on.
		gen, _ := strconv.ParseInt(meta["generation"], 10, 64)
		if err := tx.SetMeta(ctx, map[string]string{"generation": strconv.FormatInt(gen+1, 10)}); err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	// No MarkMutated: the vector writes moved the run's vector write count
	// (migration 0044), which keys the semantic matrix alone; moving
	// mutation_seq would send the CSR, the catalogue and the symbol index
	// to read again files whose rows did not change.
	return eligible - (len(missing) - written), eligible, nil
}
