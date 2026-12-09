package pipeline

import (
	"context"
	"crypto/sha256"
	"errors"
	"sort"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// DefaultEmbedJobBatch is how many symbols one step of the embedding job
// embeds and commits: small enough that a killed job loses seconds of work
// and the index lock is let go often, large enough that the commits cost
// nothing next to the embedding.
const DefaultEmbedJobBatch = 2048

// EmbedJobConfig configures RunEmbedJob.
type EmbedJobConfig struct {
	// Batch is the symbols per step; 0 is DefaultEmbedJobBatch.
	Batch int
	// Lock, when set, takes the index's write lock for one step and
	// returns its release. The job holds it only while a step writes, so
	// the graph stays writable while the vectors are computed.
	Lock func(ctx context.Context) (unlock func(), err error)
}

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
		if cfg.Lock != nil {
			unlock, err := cfg.Lock(ctx)
			if err != nil {
				return semantic.JobProgress{}, err
			}
			defer unlock()
		}
		run, err := reg.CurrentRun(ctx)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		done, total, err := embedStep(ctx, reg, run.ID, o, batch)
		if err != nil {
			return semantic.JobProgress{}, err
		}
		if done >= total {
			// Every vector is written; EmbedRun records the run in
			// semantic_meta (and applies the cap, which a step never
			// trims to).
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

// embedStep embeds at most limit of runID's symbols that have no vector, in
// one committed transaction, and reports how many eligible symbols hold a
// vector after it (done) out of how many will (total).
//
// A model change deletes every vector first, as EmbedRun does. A run with
// more eligible symbols than the cap is left to EmbedRun whole, which alone
// knows which symbols the cap keeps: the step reports it done.
func embedStep(ctx context.Context, reg *registry.Registry, runID int64, o EmbedOptions, limit int) (done, total int, err error) {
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
	dim := strconv.Itoa(o.Model.Dim())
	if meta["model_id"] != o.Model.ModelID() || meta["model_sha256"] != o.ModelSHA256 || meta["dim"] != dim {
		if _, err := tx.ClearAll(ctx); err != nil {
			return 0, 0, err
		}
		// The vectors are this model's from here; run_id stays unset until
		// EmbedRun records the finished run.
		if err := tx.SetMeta(ctx, map[string]string{
			"model_id": o.Model.ModelID(), "model_sha256": o.ModelSHA256, "dim": dim, "run_id": "",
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
	sort.Slice(missing, func(i, j int) bool { return missing[i].SymbolID < missing[j].SymbolID })
	n := min(limit, len(missing))
	for _, s := range missing[:n] {
		text := EmbeddingText(s)
		sum := sha256.Sum256([]byte(text))
		e := embedOne(o.Model, s.SymbolID, text, sum)
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if err := tx.Put(ctx, e); err != nil {
			return 0, 0, err
		}
	}
	if n > 0 {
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
	return eligible - (len(missing) - n), eligible, nil
}
