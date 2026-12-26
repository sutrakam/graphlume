package pipeline

import (
	"context"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// familyLanguages is the file languages the indexer of language reads, sorted.
func familyLanguages(fam map[string]bool) []string {
	out := make([]string, 0, len(fam))
	for l := range fam {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// projectPaths is the paths of files in language's family under dir ("." or
// "" is every file), sorted.
func projectPaths(files []model.File, fam map[string]bool, dir string) []string {
	var out []string
	for _, f := range files {
		if !fam[f.Language] {
			continue
		}
		if dir != "" && dir != "." && !strings.HasPrefix(f.Path, dir+"/") {
			continue
		}
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

// stepProject is the step's project as projectID writes it.
func stepProject(s CompilerIndexStep) string { return s.Language + "\x00" + s.Dir }

// importedKey is what the run records for a step whose index was imported: its
// cache key, marked as imported by a pass that also withdrew what no index
// proved. A record without the mark is from before passes did; its index is
// imported once more, so that what it left behind goes.
func importedKey(s CompilerIndexStep) string { return s.key + "+settled" }

// sharedFamilies joins the steps whose indexers read a language in common, by
// place in steps: they can read the same file, so they are imported together.
func sharedFamilies(steps []CompilerIndexStep, use func(i int) bool) [][]int {
	var groups [][]int
	var langs []map[string]bool
	for i, s := range steps {
		if !use(i) {
			continue
		}
		members, all := []int{i}, map[string]bool{}
		for l := range s.family {
			all[l] = true
		}
		keepG, keepL := groups[:0], langs[:0]
		for g := range groups {
			shared := false
			for l := range langs[g] {
				shared = shared || s.family[l]
			}
			if !shared {
				keepG, keepL = append(keepG, groups[g]), append(keepL, langs[g])
				continue
			}
			members = append(groups[g], members...)
			for l := range langs[g] {
				all[l] = true
			}
		}
		groups, langs = append(keepG, members), append(keepL, all)
	}
	return groups
}

// currentSteps reports the steps whose index need not be imported again: each
// was reused, and the run's record of its last import has the same cache key
// and the proof digest its files hold now, and so does every other step that
// would be imported and reads a language it reads.
func currentSteps(ctx context.Context, reg *registry.Registry, runID int64, steps []CompilerIndexStep,
	running func(i int) bool) (map[int]bool, error) {
	recs, err := reg.CompilerImports(ctx, runID)
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return map[int]bool{}, nil
	}
	candidate := func(i int) (bool, error) {
		s := steps[i]
		if s.Skipped != "" || s.Err != nil || !s.Reused || s.Ran || running(i) || s.key == "" {
			return false, nil //nolint:nilerr // a step that failed is not a candidate; its error is reported with the step
		}
		rec, ok := recs[stepProject(s)]
		if !ok || rec.CacheKey != importedKey(s) {
			return false, nil
		}
		digest, err := reg.CompilerProofDigest(ctx, runID, s.Dir, familyLanguages(s.family))
		if err != nil {
			return false, err
		}
		return rec.ProofDigest == digest, nil
	}
	out := map[int]bool{}
	for _, idx := range sharedFamilies(steps, func(i int) bool {
		return running(i) || (steps[i].Skipped == "" && (steps[i].Ran || steps[i].Reused))
	}) {
		all := true
		for _, i := range idx {
			ok, err := candidate(i)
			if err != nil {
				return nil, err
			}
			if !ok {
				all = false
				break
			}
		}
		if all {
			for _, i := range idx {
				out[i] = true
			}
		}
	}
	return out, nil
}

// recordImports records, for every step whose index was imported in this
// pass, its cache key and the proof digest its files hold now.
func recordImports(ctx context.Context, reg *registry.Registry, runID int64, steps []CompilerIndexStep) error {
	var rows []registry.CompilerImport
	for _, s := range steps {
		if s.Skipped != "" || s.Err != nil || (!s.Ran && !s.Reused) || s.Current || s.key == "" {
			continue
		}
		digest, err := reg.CompilerProofDigest(ctx, runID, s.Dir, familyLanguages(s.family))
		if err != nil {
			return err
		}
		rows = append(rows, registry.CompilerImport{Project: stepProject(s), CacheKey: importedKey(s), ProofDigest: digest})
	}
	return reg.RecordCompilerImports(ctx, runID, rows)
}
