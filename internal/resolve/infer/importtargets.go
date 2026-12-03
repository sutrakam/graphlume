package infer

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// reportImportTargets computes the file's import targets exactly as the
// guided lookup does and hands them to Options.OnImportTargets.
func (r *Resolver) reportImportTargets(ctx context.Context, spec LanguageSpec, fr registry.FileRefs, imports importSet) error {
	if r.opts.OnImportTargets == nil || r.guide == nil {
		return nil
	}
	gf, err := r.guidedIndex(ctx)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	var out []int64
	wide := false
	for _, e := range imports.imports {
		files := r.importFiles(gf, spec, fr, imports, e)
		if len(files) > maxGuidedPerImport {
			wide = true
			continue
		}
		for _, i := range files {
			if id := gf.recs[i].ID; !seen[id] && id != fr.FileID {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	r.opts.OnImportTargets(fr.FileID, out, wide)
	return nil
}
