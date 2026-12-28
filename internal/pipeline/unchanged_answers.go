package pipeline

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Files selected whose answers do not move
//
// The selection (reresolve.go) says which files a change CAN rebind, and a
// name everybody uses selects nearly everybody: one added Rust `new` selected
// 1,404 files of a 2,233-file repository, reset and rewrote 219,000 references
// and their edges in fifteen seconds, and changed none of them.
//
// So an unchanged file is resolved without being reset first, as if every one
// of its references were pending, and what that gives is compared with what is
// stored: the outcomes, and the edges a reset would delete. When they are the
// same, resetting and resolving the file would write back what is there, and
// it is left alone. Any difference, and anything this comparison does not
// model, sends the file the old way.
//
// The comparison runs after the changed files themselves are resolved, never
// before: an inherited call is answered through the EXTENDS edges they
// evidence, which are gone between their replacement and their resolution. A
// supertype relation that moves later in the pass is rule 6's, for a file left
// alone here exactly as for one never selected.

// compareAnswersFrom is how many unchanged files a step must have selected
// before their answers are compared. Below it the second look costs about what
// it saves.
var compareAnswersFrom = 24

// comparePage is how many files are compared at a time.
const comparePage = 64

// canLeaveAlone reports whether an unchanged file may be left alone. Not a Go
// file: the type check judges every Go file whose calls were bound again, and
// is scoped by that list.
func canLeaveAlone(f registry.FileRef) bool { return f.Language != "go" }

// splitUnchanged divides the files a step took into the ones to resolve now
// and the ones whose answers to compare once those are. first holds the files
// that changed or that have an undecided reference. The order is kept.
func splitUnchanged(ids []int64, byID map[int64]registry.FileRef, first map[int64]bool) (now, compare []int64) {
	if len(currentCalibration()) > 0 {
		// A calibrated tier is stored in place of the resolver's own, so no
		// edge would compare equal.
		return ids, nil
	}
	for _, id := range ids {
		if first[id] || !canLeaveAlone(byID[id]) {
			now = append(now, id)
		} else {
			compare = append(compare, id)
		}
	}
	if len(compare) < compareAnswersFrom {
		return ids, nil
	}
	return now, compare
}

// movedAnswers returns the files among ids whose references resolution would
// now answer differently from what the run holds, and records what the others
// import. It gives up when the first page mostly moved, and returns the rest
// uncompared: the change is one that rebinds what it touches.
func movedAnswers(ctx context.Context, reg *registry.Registry, runID int64, ids []int64, opts ResolveOptions) ([]int64, error) {
	targets := map[int64]registry.FileImportTargets{}
	resolver, cands, err := newRunResolver(ctx, reg, runID, opts, nil, func(row registry.FileImportTargets) {
		targets[row.FileID] = row
	})
	if err != nil {
		return nil, err
	}
	var moved []int64
	var kept []registry.FileImportTargets
	seen := 0
	for start := 0; start < len(ids); start += comparePage {
		chunk := ids[start:min(start+comparePage, len(ids))]
		if start == comparePage && len(moved)*2 > seen {
			moved = append(moved, ids[start:]...)
			break
		}
		err := reg.EachFilePageWithAnswers(ctx, runID, chunk, comparePage,
			func(page []registry.FileRefs, stored map[int64]registry.StoredAnswers) error {
				if names := pageNames(resolver, page); len(names) > 0 {
					if _, err := cands.Candidates(ctx, names); err != nil {
						return fmt.Errorf("prefetch candidates: %w", err)
					}
				}
				now, err := answersNow(ctx, resolver, page)
				if err != nil {
					return err
				}
				for _, fr := range page {
					if !sameAnswers(fr, stored[fr.FileID], now) {
						moved = append(moved, fr.FileID)
					} else if row, ok := targets[fr.FileID]; ok {
						kept = append(kept, row)
					}
				}
				return nil
			})
		if err != nil {
			return nil, fmt.Errorf("compare answers: %w", err)
		}
		seen += len(chunk)
	}
	return moved, reg.SetImportTargets(ctx, runID, kept)
}

// answers is what resolution gives for a page: outcomes by reference, edges by
// the file they are evidenced in, in the order Resolve would write them.
type answers struct {
	outcomes map[int64]registry.RefOutcome
	edges    map[string][]model.Edge
	// unmodelled holds the files with an edge the comparison cannot place.
	unmodelled map[int64]bool
}

func answersNow(ctx context.Context, resolver *infer.Resolver, page []registry.FileRefs) (answers, error) {
	var stats infer.Stats
	a := answers{outcomes: map[int64]registry.RefOutcome{}, edges: map[string][]model.Edge{}, unmodelled: map[int64]bool{}}
	take := func(edges []model.Edge, outcomes []registry.RefOutcome) {
		for _, e := range edges {
			a.edges[e.Evidence.FilePath] = append(a.edges[e.Evidence.FilePath], e)
		}
		for _, o := range outcomes {
			a.outcomes[o.RefID] = o
		}
	}
	for _, fr := range page {
		edges, outcomes, err := resolver.ResolveFile(ctx, fr, &stats)
		if err != nil {
			return a, err
		}
		for _, e := range edges {
			if e.Evidence.FilePath != fr.Path {
				// Not an edge the file's stored ones can be compared with.
				a.unmodelled[fr.FileID] = true
			}
		}
		take(edges, outcomes)
	}
	// A reference parked for its class's ancestry takes the answer of that
	// pass where it has one, as in Resolve.
	edges, outcomes, err := resolver.ResolveDeferred(ctx, &stats)
	if err != nil {
		return a, err
	}
	take(edges, outcomes)
	return a, nil
}

// answerKey is what makes two edges of one file the same row (edges_identity).
type answerKey struct {
	src, dst int64
	kind     model.EdgeKind
	line     int
}

func sameAnswers(fr registry.FileRefs, stored registry.StoredAnswers, now answers) bool {
	if stored.Undecided || now.unmodelled[fr.FileID] || len(stored.Outcomes) != len(fr.Refs) {
		return false
	}
	for _, ref := range fr.Refs {
		o, ok := now.outcomes[ref.ID]
		if !ok || o != stored.Outcomes[ref.ID] {
			return false
		}
	}
	// The first edge of a key is the one the table keeps.
	want := make(map[answerKey]model.Edge, len(stored.Edges))
	for _, e := range now.edges[fr.Path] {
		k := answerKey{e.SrcID, e.DstID, e.Kind, e.Evidence.Range.Start.Line}
		if _, dup := want[k]; !dup {
			want[k] = e
		}
	}
	if len(want) != len(stored.Edges) {
		return false
	}
	for _, e := range stored.Edges {
		w, ok := want[answerKey{e.SrcID, e.DstID, e.Kind, e.Evidence.Range.Start.Line}]
		if !ok || w.Confidence != e.Confidence || w.Evidence.Source != e.Evidence.Source ||
			w.Evidence.Detail != e.Evidence.Detail || w.Evidence.Range.Start.Col != e.Evidence.Range.Start.Col {
			return false
		}
	}
	return true
}
