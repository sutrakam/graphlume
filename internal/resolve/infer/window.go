package infer

import (
	"context"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// PrefixCandidates is the optional port that reads a name's definitions under
// a directory past the per-name window (registry.CandidateCache has it).
type PrefixCandidates interface {
	InPathPrefix(ctx context.Context, names []string, prefix string) (map[string][]registry.SymbolIndexEntry, error)
}

// widenTruncated adds, to every candidate list the source cut at its window,
// the name's definitions in each scope pickCapped narrows by: the file, its
// conftest ancestors, its subproject, and files named like a receiver it
// uses. Without this the narrowing ran over an arbitrary subset and could
// bind a reference the full list would have bound elsewhere (README M9).
// Lists are copied, never appended to in place: the cache owns them.
func (r *Resolver) widenTruncated(ctx context.Context, fr registry.FileRefs, symbols map[string][]registry.SymbolIndexEntry) error {
	if r.guide == nil {
		return nil
	}
	lim := r.guide.PerNameLimit()
	if lim <= 0 {
		return nil
	}
	var cut []string
	for n, cs := range symbols {
		if len(cs) >= lim {
			cut = append(cut, n)
		}
	}
	if len(cut) == 0 {
		return nil
	}
	sort.Strings(cut)

	recs, err := r.guide.Files(ctx)
	if err != nil {
		return err
	}
	ids := []int64{fr.FileID}
	stems := map[string]bool{}
	for _, ref := range fr.Refs {
		if ref.Receiver != "" {
			stems[strings.ToLower(ref.Receiver)] = true
		}
	}
	conftests := map[string]bool{}
	if isPythonTest(fr.Path) {
		for d := path.Dir(fr.Path); ; d = path.Dir(d) {
			if d == "." || d == "/" {
				conftests["conftest.py"] = true
				break
			}
			conftests[d+"/conftest.py"] = true
		}
	}
	for _, f := range recs {
		base := path.Base(f.Path)
		stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
		if conftests[f.Path] || (stems[stem] && len(ids) < maxGuidedFiles) {
			ids = append(ids, f.ID)
		}
	}
	extra, err := r.guide.InFiles(ctx, cut, ids)
	if err != nil {
		return err
	}
	if pc, ok := r.candidates.(PrefixCandidates); ok {
		if proj := r.subprojectOf(fr.Path); proj != "" {
			under, err := pc.InPathPrefix(ctx, cut, pathPrefixOf(fr.Path, proj))
			if err != nil {
				return err
			}
			for n, cs := range under {
				extra[n] = append(extra[n], cs...)
			}
		}
	}
	for _, n := range cut {
		if len(extra[n]) == 0 {
			continue
		}
		have := map[int64]bool{}
		merged := slices.Clone(symbols[n])
		for _, c := range merged {
			have[c.ID] = true
		}
		for _, c := range extra[n] {
			if !have[c.ID] {
				have[c.ID] = true
				merged = append(merged, c)
			}
		}
		sort.SliceStable(merged, func(i, j int) bool { return registry.CandidateBefore(merged[i], merged[j]) })
		symbols[n] = merged
	}
	return nil
}
