package pipeline

import (
	"context"
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
)

// scopedName is a changed name whose definitions number more than any
// language's candidate cap both before and after the pass, with the files
// whose definitions of it changed.
type scopedName struct {
	name   string
	origin []string // changed files defining it, before or after
}

// splitCrossing divides the changed names into wide ones (every file naming
// them is selected, as before) and scoped ones (only files in a narrowing
// scope of an origin). Called under v2 only; when files were added or deleted
// the caller scopes with both layouts.
func splitCrossing(ctx context.Context, reg *registry.Registry, runID int64, p *reresolvePlan,
	changed []string, names map[string]struct{}) (wide map[string]struct{}, scoped []scopedName, err error) {
	wide = map[string]struct{}{}
	origin := map[string]map[string]struct{}{} // name -> origin files
	lang := map[string]string{}                // name -> the one language defining it in the changed files
	delta := map[string]int{}                  // after - before, over the changed files
	specs := infer.NewSpecs()
	for _, rel := range changed {
		if p.cutoff[rel] {
			continue
		}
		if p.durable[rel] {
			// The v1 rule for this file: every changed name it defines is
			// wide, whatever the counts say.
			for _, s := range p.before[rel].Symbols {
				if _, ok := names[s.Name]; ok {
					wide[s.Name] = struct{}{}
				}
			}
			for _, s := range p.after[rel].Symbols {
				if _, ok := names[s.Name]; ok {
					wide[s.Name] = struct{}{}
				}
			}
			continue
		}
		before, after := p.before[rel], p.after[rel]
		for _, s := range before.Symbols {
			noteOrigin(origin, lang, s.Name, rel, before.Language)
			delta[s.Name]--
			if owner := ownerOfFQN(s.FQN); owner != "" {
				wide[owner] = struct{}{}
			}
		}
		for _, s := range after.Symbols {
			noteOrigin(origin, lang, s.Name, rel, after.Language)
			delta[s.Name]++
			if owner := ownerOfFQN(s.FQN); owner != "" {
				wide[owner] = struct{}{}
			}
		}
	}
	byLang := map[string][]string{}
	for n := range names {
		l, ok := lang[n]
		if !ok || l == "" {
			wide[n] = struct{}{}
			continue
		}
		spec := specs.For(l)
		if spec.FoldNames || spec.QualifiedMembers {
			wide[n] = struct{}{}
			continue
		}
		byLang[l] = append(byLang[l], n)
	}
	for l, ns := range byLang {
		counts, err := reg.DefinitionCounts(ctx, runID, l, ns)
		if err != nil {
			return nil, nil, err
		}
		for _, n := range ns {
			after := counts[n]
			before := after - delta[n]
			if after <= infer.MaxCandidates || before <= infer.MaxCandidates {
				wide[n] = struct{}{}
				continue
			}
			sn := scopedName{name: n}
			for o := range origin[n] {
				sn.origin = append(sn.origin, o)
			}
			scoped = append(scoped, sn)
		}
	}
	// A name defined in a durable file and elsewhere is wide.
	kept := scoped[:0]
	for _, sn := range scoped {
		if _, ok := wide[sn.name]; !ok {
			kept = append(kept, sn)
		}
	}
	return wide, kept, nil
}

// noteOrigin records that rel defines name in language l; a name defined in
// two languages among the changed files gets language "" (wide).
func noteOrigin(origin map[string]map[string]struct{}, lang map[string]string, name, rel, l string) {
	if origin[name] == nil {
		origin[name] = map[string]struct{}{}
	}
	origin[name][rel] = struct{}{}
	if prev, ok := lang[name]; ok && prev != l {
		lang[name] = ""
		return
	}
	lang[name] = l
}

// ownerOfFQN is the name of the definition that contains this one, read from
// the qualified name ("a.py:A.run" is owned by A), or "". Reading a wrong
// owner only widens the selection.
func ownerOfFQN(fqn string) string {
	if i := strings.LastIndexByte(fqn, ':'); i >= 0 {
		fqn = fqn[i+1:]
	}
	parts := strings.FieldsFunc(fqn, func(r rune) bool { return r == '.' || r == '#' || r == ':' })
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2]
}

// scopedSelection is the files that reference a scoped name and sit in a
// narrowing scope of one of its origins under any of the layouts.
func scopedSelection(ctx context.Context, reg *registry.Registry, runID int64, layouts []*infer.Layout,
	byID map[int64]registry.FileRef, scoped []scopedName) ([]int64, error) {
	var out []int64
	byPath := make(map[string]int64, len(byID))
	for id, f := range byID {
		byPath[f.Path] = id
	}
	if len(scoped) == 0 {
		return nil, nil
	}

	// The three indexed lookups each name needs — the files referencing it,
	// the recorded importers of its origins, the files with a receiver named
	// after an origin's stem — are asked for every name at once, and each
	// name's answer is read out of the result: the same rows, in a handful of
	// queries instead of three or four per name.
	names := make([]string, 0, len(scoped))
	var allOrigins []int64
	var allStems []string
	for _, sn := range scoped {
		names = append(names, sn.name)
		for _, o := range sn.origin {
			if id, ok := byPath[o]; ok {
				allOrigins = append(allOrigins, id)
			}
			allStems = append(allStems, originStem(o))
		}
	}
	refsByName, err := reg.FilesReferencingEachName(ctx, runID, names)
	if err != nil {
		return nil, err
	}
	importersOf, wide, err := reg.FilesImportingEachFile(ctx, runID, allOrigins)
	if err != nil {
		return nil, err
	}
	receiversOf, err := reg.ReceiversWithEachSegment(ctx, runID, allStems)
	if err != nil {
		return nil, err
	}
	var allReceivers []string
	for _, rs := range receiversOf {
		allReceivers = append(allReceivers, rs...)
	}
	filesOnReceiver, err := reg.FilesWithEachReceiver(ctx, runID, allReceivers)
	if err != nil {
		return nil, err
	}

	for _, sn := range scoped {
		refs := refsByName[sn.name]
		importKeys := map[string]struct{}{}
		var receivers []string
		for _, o := range sn.origin {
			for _, k := range importKeysOf(o) {
				importKeys[k] = struct{}{}
			}
			receivers = append(receivers, originStem(o))
		}
		// Exact importers: the files the resolver itself recorded as importing
		// an origin (file_import_targets). The stem heuristic is the fallback
		// wherever the record cannot be trusted to be complete: some file's
		// targets are unknown or too broad, or an origin is one of the files
		// that pass their imports on (C/C++ headers, Dart), whose importers
		// are reached through other files, or an origin was deleted, so no
		// row of file_import_targets names it by id.
		var originIDs []int64
		heuristic := false
		for _, o := range sn.origin {
			if id, ok := byPath[o]; ok {
				originIDs = append(originIDs, id)
			} else {
				heuristic = true
			}
			if passThroughExts[strings.ToLower(path.Ext(o))] || strings.HasSuffix(o, ".dart") {
				heuristic = true
			}
		}
		imp := map[int64]bool{}
		for _, o := range originIDs {
			for _, id := range importersOf[o] {
				imp[id] = true
			}
		}
		if wide || heuristic {
			heur, err := filesImporting(ctx, reg, runID, byID, nil, nil, nil, importKeys)
			if err != nil {
				return nil, err
			}
			for _, id := range heur {
				imp[id] = true
			}
		}
		// receiverFiles for this name's stems, read from the batch.
		recv := map[int64]bool{}
		for _, stem := range receivers {
			for _, rc := range receiversOf[stem] {
				for _, id := range filesOnReceiver[rc] {
					recv[id] = true
				}
			}
		}
		for _, id := range refs {
			f := byID[id]
			if imp[id] || recv[id] || inScopeOfAny(layouts, f.Path, sn.origin) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// inScopeOfAny: true when p is in a narrowing scope of an origin under any
// of the layouts. The directory and conftest.py tests read no layout.
func inScopeOfAny(layouts []*infer.Layout, p string, origins []string) bool {
	for _, o := range origins {
		if p == o || path.Dir(p) == path.Dir(o) {
			return true
		}
		for _, l := range layouts {
			if ps := infer.ProjectScope(l, p); ps != "" && ps == infer.ProjectScope(l, o) {
				return true
			}
		}
		if path.Base(o) == "conftest.py" {
			d := path.Dir(o)
			if d == "." || strings.HasPrefix(p, d+"/") {
				return true
			}
		}
	}
	return false
}

// originStem is the lower-case file stem of an origin: a file with a receiver
// one of whose segments is this stem is a receiver-side candidate for the
// names the origin defines (the receiver half of filesNaming).
func originStem(o string) string {
	return strings.ToLower(strings.TrimSuffix(path.Base(o), path.Ext(o)))
}
