// Package accuracy scores GraphLume's resolved edges against ground truth
// that GraphLume did not produce.
package accuracy

import (
	"context"
	"fmt"
	"sort"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// Edge is one relationship GraphLume produced, in the corpus's own terms:
// a kind, the source and target as "path:name", and the confidence tier.
type Edge struct {
	Kind       string
	From       string
	To         string
	Confidence string
}

// IndexEdges indexes dir in memory, resolves it and returns every edge.
func IndexEdges(ctx context.Context, dir string) ([]Edge, error) {
	db, err := store.OpenMemory(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "accuracy")
	if err != nil {
		return nil, err
	}
	writer, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	sink := pipeline.NewRegistrySink(writer)
	walker, err := fs.NewWalker(dir, config.Config{ProjectName: "accuracy"})
	if err != nil {
		return nil, err
	}
	if _, err := pipeline.NewRunner(walker, pipeline.Options{Workers: 2}).Run(ctx, sink); err != nil {
		return nil, fmt.Errorf("index: %w", err)
	}
	if err := sink.Flush(ctx); err != nil {
		return nil, err
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		return nil, err
	}
	if _, err := pipeline.Resolve(ctx, reg, run.ID, pipeline.ResolveOptions{}); err != nil {
		return nil, fmt.Errorf("resolve: %w", err)
	}
	// The same committed-run edge read doctor --drift and --suspect-edges
	// use; the corpus names an end by file and short name, not by the
	// fully qualified name store.EdgeEnd.Key gives.
	rows, err := store.CommittedEdges(ctx, db.DB)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		ka := [5]string{a.Kind, a.Src.Path, a.Src.Name, a.Dst.Path, a.Dst.Name}
		kb := [5]string{b.Kind, b.Src.Path, b.Src.Name, b.Dst.Path, b.Dst.Name}
		for n := range ka {
			if ka[n] != kb[n] {
				return ka[n] < kb[n]
			}
		}
		return false
	})
	out := make([]Edge, 0, len(rows))
	for _, r := range rows {
		out = append(out, Edge{r.Kind, r.Src.Path + ":" + r.Src.Name, r.Dst.Path + ":" + r.Dst.Name, r.Confidence})
	}
	return out, nil
}

// CorpusDigest indexes dir in memory, resolves it, and returns the content
// digest of the database (store.ContentDigest): row ids, run ids and times are
// left out, so two runs over the same files must agree. It repeats IndexEdges'
// steps rather than sharing them, so a change to one cannot hide in the other.
func CorpusDigest(ctx context.Context, dir string) (string, error) {
	db, err := store.OpenMemory(ctx)
	if err != nil {
		return "", err
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "accuracy")
	if err != nil {
		return "", err
	}
	writer, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		return "", err
	}
	sink := pipeline.NewRegistrySink(writer)
	walker, err := fs.NewWalker(dir, config.Config{ProjectName: "accuracy"})
	if err != nil {
		return "", err
	}
	if _, err := pipeline.NewRunner(walker, pipeline.Options{Workers: 2}).Run(ctx, sink); err != nil {
		return "", fmt.Errorf("index: %w", err)
	}
	if err := sink.Flush(ctx); err != nil {
		return "", err
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		return "", err
	}
	if _, err := pipeline.Resolve(ctx, reg, run.ID, pipeline.ResolveOptions{}); err != nil {
		return "", fmt.Errorf("resolve: %w", err)
	}
	res, err := store.ContentDigest(ctx, db.DB)
	if err != nil {
		return "", err
	}
	return res.Digest, nil
}
