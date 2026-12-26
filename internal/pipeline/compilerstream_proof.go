package pipeline

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
	"github.com/sutrakam/graphlume/pkg/model"
)

const replacedNote = "the index was replaced while enriching; the next resolve imports it"

// importStreamed is the background import with streaming_proof on: each
// project is imported, and the coverage and contradicted calls of its settled
// files written, under a lock of its own, as soon as its indexer has ended.
// The last lock runs the batch path's whole-run proof, which is what makes the
// end state the batch one (TestStreamedProofEqualsBatch).
//
// Only coverage and per-line withdrawal are written early. Ruled-out and
// installed-copy marks and Proof.withdraw depend on every index of the pass
// and are written only by the final Apply.
func importStreamed(ctx context.Context, reg *registry.Registry, runID int64, opts CompilerIndexOptions,
	out *CompilerIndexOutcome, stream *indexStream, files []model.File) {
	proof := scipimport.NewProof()
	for _, own := range ownPackages(opts.Root, files) {
		proof.AddOwn(own[0], own[1])
	}
	shared := &scipimport.SharedTables{}
	marks := &scipimport.MarkScope{}
	// Read under the first lock, for the run imported into. It stays good
	// whatever another writer does between two locks: an edge or a symbol that
	// writer replaced has a new id, and an id that is gone is passed over.
	var unproven *scipimport.Unproven
	var target int64
	lastSeq := int64(-1)
	coveredBy := map[string]bool{} // paths some earlier project already covered

	// lock takes the write lock through BeforeImport. ok is false when the
	// pass cannot go on: out.Err is set, or the run was replaced (abandoned).
	lock := func() (release func(), changed map[string]bool, ok, abandoned bool) {
		id, rel, err := opts.BeforeImport(ctx)
		if err != nil {
			out.Err = err
			return nil, nil, false, false
		}
		if target == 0 {
			target = id
		} else if id != target {
			rel()
			return nil, nil, false, true
		}
		if seq, err := reg.MutationSeq(ctx, target); err == nil && lastSeq >= 0 && seq != lastSeq {
			// Another writer changed the run between our locks: the tables and
			// the settlement scope read before are stale (MarkScope's rule).
			shared = &scipimport.SharedTables{}
			marks = &scipimport.MarkScope{}
		}
		current, err := reg.Files(ctx, target)
		if err != nil {
			rel()
			out.Err = err
			return nil, nil, false, false
		}
		changed = changedFiles(files, current)
		for p := range changed {
			out.Changed = append(out.Changed, p)
		}
		sort.Strings(out.Changed)
		out.Changed = slices.Compact(out.Changed)
		return rel, changed, true, false
	}
	unlock := func(release func()) {
		// Inside the lock: a write after release could land between another
		// writer's read and write.
		reg.MarkMutated(ctx, target)
		if seq, err := reg.MutationSeq(ctx, target); err == nil {
			lastSeq = seq
		}
		release()
	}
	pendingDirs := func(after int) []string {
		var dirs []string
		for j := after + 1; j < len(out.Steps); j++ {
			if cs := &out.Steps[j]; cs.Skipped == "" && (cs.Ran || cs.Reused || stream.running(j)) {
				dirs = append(dirs, cs.Dir)
			}
		}
		return dirs
	}

	imported, abandoned := 0, false
	for i := range out.Steps {
		stream.await(i)
		cs := &out.Steps[i]
		if cs.Skipped != "" || (!cs.Ran && !cs.Reused) {
			continue
		}
		if abandoned {
			cs.Skipped = replacedNote
			continue
		}
		if err := ctx.Err(); err != nil {
			out.Err = err
			break
		}
		imported++
		if opts.OnPhase != nil {
			opts.OnPhase(fmt.Sprintf("Importing %s's index of %s (%d of %d)", cs.Indexer, dirLabelOf(cs.Dir), imported, streamedToImport(out, stream)))
		}
		release, changed, ok, gone := lock()
		if !ok {
			if gone {
				abandoned = true
				cs.Skipped = replacedNote
				continue
			}
			return
		}
		before := proof.Covered()
		start := time.Now()
		impOpts := scip.Options{RepoRoot: opts.Root, MaxBytes: scip.DefaultMaxBytes, Skip: func(p string) bool { return changed[p] }}
		if cs.Dir != "" && cs.Dir != "." {
			impOpts.PathPrefix = cs.Dir
		}
		stream.importing(i)
		if unproven == nil {
			u, err := scipimport.LoadUnproven(ctx, reg, target)
			if err != nil {
				out.Err = err
				unlock(release)
				return
			}
			unproven = u
		}
		imp := scipimport.NewImporter(reg, target, impOpts).Collect(proof).ShareTables(shared).ShareMarkScope(marks).Follow(unproven)
		res, err := imp.Import(ctx, cs.Output)
		cs.ImportTime, cs.Import = time.Since(start), res
		if err != nil {
			cs.Err = err
			unlock(release)
			continue
		}
		var settled []string
		pending := pendingDirs(i)
		for path := range proof.Covered() {
			if _, had := before[path]; had {
				continue
			}
			if coveredBy[path] {
				continue
			}
			coveredBy[path] = true
			if deferredPath(path, cs.Dir, pending) {
				continue
			}
			settled = append(settled, path)
		}
		sort.Strings(settled)
		if _, err := proof.ApplyScoped(ctx, reg, target, settled); err != nil {
			cs.Err = err
		} else if w, rb, err := reg.WithdrawContradictedCallsIn(ctx, target, settled); err != nil {
			cs.Err = err
		} else {
			out.Withdrawn += w
			out.Rebound += rb
			_, _ = reg.PruneFileCallersIn(ctx, target, settled)
		}
		unlock(release)
	}
	if notImported, err := stream.finish(); err != nil {
		for _, p := range notImported {
			if cs := &out.Steps[p.idx]; cs.Skipped == "" {
				cs.Skipped = firstLine(err.Error())
			}
		}
	}
	if abandoned || out.Err != nil {
		out.ImportedInto = target
		return
	}
	release, changed, ok, _ := lock()
	if !ok {
		out.ImportedInto = target
		return
	}
	defer unlock(release)
	out.ImportedInto = target
	if out.Imported() == 0 {
		return
	}
	drifted := make([]string, 0, len(changed))
	for p := range changed {
		drifted = append(drifted, p)
	}
	proof.Uncover(drifted)
	if opts.OnPhase != nil {
		opts.OnPhase("Applying what the compilers proved to the graph")
	}
	if !out.withdrawUnproven(ctx, reg, target, opts.Root, func(p string) bool { return changed[p] }, unproven) {
		return
	}
	// Exactly the batch sequence (the end of RunCompilerIndexers). What the
	// scoped passes withdrew is already gone; the counts add to theirs.
	st, withdrawn, err := proof.Apply(ctx, reg, target)
	out.Proof = st
	out.Withdrawn += withdrawn + out.overturned()
	if err != nil {
		out.Err = err
	} else if w, rb, cerr := reg.WithdrawContradictedCalls(ctx, target); cerr != nil {
		out.Err = cerr
	} else {
		out.Withdrawn += w
		out.Rebound += rb
	}
	if _, err := reg.PruneFileCallers(ctx, target); err != nil && out.Err == nil {
		out.Err = err
	}
	if out.Err == nil && out.Held == 0 {
		// As the batch path does, after PruneFileCallers so the digest is of
		// the final state: without it the next resolve has no record of
		// these imports and imports every unchanged index again.
		if err := recordImports(ctx, reg, target, out.Steps); err != nil && opts.Logger != nil {
			opts.Logger.Warn("could not record which compiler indexes were imported", "error", err)
		}
	}
}

// streamedToImport is how many indexes there are to import: those landed so
// far, and those whose indexer is still running.
func streamedToImport(out *CompilerIndexOutcome, stream *indexStream) int {
	n := 0
	for i := range out.Steps {
		if cs := &out.Steps[i]; stream.running(i) || (cs.Skipped == "" && (cs.Ran || cs.Reused)) {
			n++
		}
	}
	return n
}

// deferredPath reports whether path's proof must wait for the final pass: it
// lies outside the importing project's directory, or inside a project still to
// be imported (which may cover it too).
func deferredPath(path, dir string, pending []string) bool {
	in := func(d string) bool {
		return d == "" || d == "." || path == d || strings.HasPrefix(path, d+"/")
	}
	if !in(dir) {
		return true
	}
	for _, d := range pending {
		if d != dir && in(d) {
			return true
		}
	}
	return false
}
