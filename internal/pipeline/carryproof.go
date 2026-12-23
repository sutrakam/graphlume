package pipeline

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/pkg/model"
)

// CarryOutcome is what CarryGoProof did.
type CarryOutcome struct {
	// Candidates is the previous run's compiler edges the rebuilt tree's type
	// check could not judge; Carried is how many of them were written.
	Candidates, Carried int
	Err                 error
}

// CarryGoProof is the full index's half of "keep the last good compiler proof".
//
// THE RULE. When a Go package stops parsing (typically a syntax error in the
// middle of an edit) the type check skips it and so can neither prove nor
// disprove a call into it or within it. GraphLume keeps the edge the
// compiler's proof from the last build that could parse the package joined,
// lowered to high, and says why in the edge's detail (registry.CarriedDetail):
// exact would claim a proof of code no compiler has read. An
// incremental pass keeps it by not retracting what it could not judge
// (CheckGoTypes); a full index builds the new run from nothing, so it carries
// the previous run's edges over here, between binding and publishing, while the
// previous run still exists.
//
// WHAT IS CARRIED. A compiler edge of the previous run written by the built-in
// type check, evidenced in a file the new tree's check cannot judge or
// pointing into a package it cannot parse, whose two ends still exist in the
// rebuilt run (same file, kind, name, same place in the file's nesting: the
// stable key; and the same signature) and whose evidence line is still the line
// it was (the same text, or a line the edit did not touch, moved with the lines
// around it). Nothing else is carried: a fresh index of a broken tree has no
// previous run and so nothing, a package that parses is judged by the real
// check, and an edge whose symbol was renamed or removed while the package
// was broken stays what the resolver bound.
//
// The question "does this package parse" is asked of the type check's own
// loader (gotypes.Unparsed), so build constraints, test files and generated or
// vendored directories are decided exactly as the check decides them: a broken
// file the check would never read carries nothing.
func CarryGoProof(ctx context.Context, reg *registry.Registry, from, to int64, root string) CarryOutcome {
	var out CarryOutcome
	if _, _, n, err := reg.GoTypesCoverage(ctx, from, gotypes.Detail); err == nil && n == 0 {
		if p, err := reg.ProofPending(ctx, from); err == nil && p == 0 {
			return out // nothing was ever proved, so there is nothing to keep
		}
	}
	files, err := reg.Files(ctx, to)
	if err != nil {
		out.Err = fmt.Errorf("read indexed files: %w", err)
		return out
	}
	var goFiles []string
	fileIDs := make(map[string]int64, len(files))
	for _, f := range files {
		fileIDs[f.Path] = f.ID
		if f.Language == "go" && f.ParseStatus != "failed" && f.ParseStatus != "skipped" {
			goFiles = append(goFiles, f.Path)
		}
	}
	if len(goFiles) == 0 || root == "" {
		return out
	}
	un, err := gotypes.Unparsed(ctx, gotypes.Options{Root: root, Files: goFiles})
	if err != nil {
		out.Err = err
		return out
	}
	protect := unjudgedProtector(un)
	if protect == nil {
		return out
	}
	cands, err := reg.CarryCandidates(ctx, from, gotypes.Detail, un.Files, un.Targets)
	if err != nil {
		out.Err = err
		return out
	}
	type kept struct {
		c   registry.CarryCandidate
		pkg string
	}
	var want []kept
	paths := map[string]bool{}
	for _, c := range cands {
		pkg, ok := protect(c.EvidenceFile, c.DstPath)
		if !ok {
			continue
		}
		if _, ok := fileIDs[c.EvidenceFile]; !ok {
			continue
		}
		want = append(want, kept{c, pkg})
		if c.SrcKind != model.KindFile {
			paths[c.SrcPath] = true
		}
		paths[c.DstPath] = true
	}
	out.Candidates = len(want)
	if len(want) == 0 {
		return out
	}
	plist := make([]string, 0, len(paths))
	for p := range paths {
		plist = append(plist, p)
	}
	oldKeys, _, err := symbolKeys(ctx, reg, from, plist)
	if err != nil {
		out.Err = err
		return out
	}
	_, newByKey, err := symbolKeys(ctx, reg, to, plist)
	if err != nil {
		out.Err = err
		return out
	}

	lines := map[string]registry.LineMap{}
	lineMap := func(path string) (registry.LineMap, bool) {
		if lm, ok := lines[path]; ok {
			return lm, true
		}
		oldText, ok1, err1 := reg.FileText(ctx, from, path)
		newText, ok2, err2 := reg.FileText(ctx, to, path)
		if err1 != nil || err2 != nil || !ok1 || !ok2 {
			return registry.LineMap{}, false
		}
		lines[path] = registry.NewLineMap(oldText, newText)
		return lines[path], true
	}

	var edges []model.Edge
	for _, w := range want {
		c := w.c
		var src int64
		if c.SrcKind == model.KindFile {
			id, err := reg.FileCaller(ctx, to, fileIDs[c.SrcPath], c.SrcPath)
			if err != nil {
				out.Err = err
				return out
			}
			src = id
		} else {
			sk, ok := oldKeys[c.SrcID]
			if !ok {
				continue
			}
			ns, ok := newByKey[sk.key]
			if !ok || ns.sig != sk.sig {
				continue
			}
			src = ns.id
		}
		dk, ok := oldKeys[c.DstID]
		if !ok {
			continue
		}
		nd, ok := newByKey[dk.key]
		if !ok || nd.sig != dk.sig {
			continue
		}
		lm, ok := lineMap(c.EvidenceFile)
		if !ok {
			continue
		}
		line := lm.Map(c.Line)
		if line < 1 {
			continue
		}
		var e model.Edge
		e.SrcID, e.DstID, e.Kind = src, nd.id, c.Kind
		e.Confidence = model.ConfidenceExact
		e.Evidence = model.Evidence{
			FilePath: c.EvidenceFile,
			Range:    model.Range{Start: model.Position{Line: line, Col: c.Col}},
			Source:   model.SourceCompiler,
			Detail:   registry.CarriedDetail(gotypes.Detail, w.pkg),
		}
		edges = append(edges, e)
	}
	if len(edges) == 0 {
		return out
	}
	if _, err := reg.UpgradeEdges(ctx, to, edges); err != nil {
		out.Err = err
		return out
	}
	// Written at exact so that each replaces the resolver's claim the way the
	// type check's upgrade did in the previous run (prior kept), then lowered:
	// what an incremental pass leaves for the same edge.
	if _, err := reg.LowerMarked(ctx, to); err != nil {
		out.Err = err
		return out
	}
	out.Carried = len(edges)
	if _, err := reg.MarkCompilerResolutions(ctx, to); err != nil {
		out.Err = err
	}
	return out
}

// keyed is a symbol's identity in one run and what it was declared as.
type keyed struct {
	id  int64
	key string
	sig string
}

// symbolKeys reads the symbols of the files at paths in run runID and returns
// each one's stable key by id and by key.
func symbolKeys(ctx context.Context, reg *registry.Registry, runID int64, paths []string) (byID map[int64]keyed, byKey map[string]keyed, err error) {
	syms, pathOf, err := reg.SymbolsOfFiles(ctx, runID, paths)
	if err != nil {
		return nil, nil, err
	}
	byID, byKey = map[int64]keyed{}, map[string]keyed{}
	for i := 0; i < len(syms); {
		j := i
		for j < len(syms) && pathOf[syms[j].ID] == pathOf[syms[i].ID] {
			j++
		}
		group := syms[i:j]
		keys := registry.StableKeys(pathOf[syms[i].ID], group)
		for k, s := range group {
			kd := keyed{id: s.ID, key: keys[k], sig: s.Signature}
			byID[s.ID], byKey[keys[k]] = kd, kd
		}
		i = j
	}
	return byID, byKey, nil
}
