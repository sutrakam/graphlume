package pipeline

import (
	"context"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// familyLanguages is the file languages the indexer of language reads, sorted.
func familyLanguages(language string) []string {
	fam := languageFamily(indexer.Language(language))
	out := make([]string, 0, len(fam))
	for l := range fam {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// projectPaths is the paths of files in language's family under dir ("." or
// "" is every file), sorted.
func projectPaths(files []model.File, language, dir string) []string {
	fam := languageFamily(indexer.Language(language))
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

// currentSteps reports the steps whose index need not be imported again: each
// was reused, and the run's record of its last import has the same cache key
// and the proof digest its files hold now, and so does every other step of its
// language family that would be imported.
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
		if !ok || rec.CacheKey != s.key {
			return false, nil
		}
		digest, err := reg.CompilerProofDigest(ctx, runID, s.Dir, familyLanguages(s.Language))
		if err != nil {
			return false, err
		}
		return rec.ProofDigest == digest, nil
	}
	families := map[string][]int{}
	for i, s := range steps {
		if running(i) || (s.Skipped == "" && (s.Ran || s.Reused)) {
			fam := strings.Join(familyLanguages(s.Language), ",")
			families[fam] = append(families[fam], i)
		}
	}
	out := map[int]bool{}
	for _, idx := range families {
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
		digest, err := reg.CompilerProofDigest(ctx, runID, s.Dir, familyLanguages(s.Language))
		if err != nil {
			return err
		}
		rows = append(rows, registry.CompilerImport{Project: stepProject(s), CacheKey: s.key, ProofDigest: digest})
	}
	return reg.RecordCompilerImports(ctx, runID, rows)
}
