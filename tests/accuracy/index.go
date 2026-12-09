// Package accuracy scores GraphLume's resolved edges against ground truth
// that GraphLume did not produce.
package accuracy

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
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
	rows, err := db.QueryContext(ctx, `
		SELECT e.kind, sf.path, s.name, df.path, d.name, e.confidence
		FROM edges e
		JOIN symbols s ON s.id = e.src_id JOIN files sf ON sf.id = s.file_id
		JOIN symbols d ON d.id = e.dst_id JOIN files df ON df.id = d.file_id
		ORDER BY 1,2,3,4,5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Edge
	for rows.Next() {
		var k, sp, sn, dp, dn, c string
		if err := rows.Scan(&k, &sp, &sn, &dp, &dn, &c); err != nil {
			return nil, err
		}
		out = append(out, Edge{k, sp + ":" + sn, dp + ":" + dn, c})
	}
	return out, rows.Err()
}
