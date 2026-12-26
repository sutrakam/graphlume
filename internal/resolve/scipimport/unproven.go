package scipimport

import (
	"context"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Unproven follows, over the imports of one pass, which of the edges earlier
// SCIP imports left in the run none of them has written again.
//
// It is kept for the pass and not per import because indexes overlap: two
// tsconfigs or two workspaces can read one file, and an edge either of them
// proves is proven. What is left when the last import has ended is judged by
// the caller, which knows the steps that did not run.
//
// It holds the edges that were there before, about 60 bytes each, and strikes
// out those written; a first import of a run holds nothing. A nil Unproven
// follows nothing. It is not safe for imports that run at the same time.
type Unproven struct {
	left    map[edgeIdentity]int64
	fileIDs map[string]int64
	kinds   map[string]uint8
	covered map[string]struct{}
	failed  map[string]struct{}
}

// edgeIdentity is registry.EdgeKey in fixed-size form.
type edgeIdentity struct {
	src, dst, file int64
	line           int32
	kind           uint8
}

// LoadUnproven reads the edges the run holds from earlier SCIP imports. It is
// called before the first import of the pass.
func LoadUnproven(ctx context.Context, reg *registry.Registry, runID int64) (*Unproven, error) {
	u := &Unproven{
		left: map[edgeIdentity]int64{}, fileIDs: map[string]int64{}, kinds: map[string]uint8{},
		covered: map[string]struct{}{}, failed: map[string]struct{}{},
	}
	if err := reg.EachSCIPEdge(ctx, runID, func(e registry.SCIPEdge) {
		u.left[edgeIdentity{src: e.Src, dst: e.Dst, file: e.FileID, line: int32(e.Line), kind: u.kind(e.Kind)}] = e.ID //nolint:gosec // G115: a line number
	}); err != nil {
		return nil, err
	}
	if len(u.left) == 0 {
		return u, nil
	}
	files, err := reg.RunFiles(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		u.fileIDs[f.Path] = f.ID
	}
	return u, nil
}

// kind numbers an edge kind; there are a few dozen.
func (u *Unproven) kind(name string) uint8 {
	k, ok := u.kinds[name]
	if !ok {
		k = uint8(len(u.kinds)) //nolint:gosec // G115: see above
		u.kinds[name] = k
	}
	return k
}

// wrote strikes out the edges an import offers to the run, whether or not the
// run already holds them.
func (u *Unproven) wrote(edges []model.Edge) {
	if u == nil || len(u.left) == 0 {
		return
	}
	for i := range edges {
		e := &edges[i]
		delete(u.left, edgeIdentity{src: e.SrcID, dst: e.DstID, file: u.fileIDs[e.Evidence.FilePath],
			line: int32(e.Evidence.Range.Start.Line), kind: u.kind(string(e.Kind))}) //nolint:gosec // G115: a line number
	}
}

// ended records the files an import read: they can be judged if it ended
// well. One that failed part way proves nothing about what it did not write.
func (u *Unproven) ended(read map[string]bool, err error) {
	if u == nil || len(u.left) == 0 {
		return
	}
	to := u.covered
	if err != nil {
		to = u.failed
	}
	for p := range read {
		to[p] = struct{}{}
	}
}

// Left returns, by file, the ids of the edges no import of the pass proved,
// in the files every import that read them read to its end.
func (u *Unproven) Left() map[string][]int64 {
	if u == nil || len(u.left) == 0 {
		return nil
	}
	pathOf := make(map[int64]string, len(u.fileIDs))
	for p, id := range u.fileIDs {
		pathOf[id] = p
	}
	out := map[string][]int64{}
	for e, id := range u.left {
		p := pathOf[e.file]
		if _, ok := u.covered[p]; !ok {
			continue
		}
		if _, bad := u.failed[p]; bad {
			continue
		}
		out[p] = append(out[p], id)
	}
	return out
}

// Follow makes Import strike out of u the edges it writes. See Unproven.
func (imp *Importer) Follow(u *Unproven) *Importer {
	imp.unproven = u
	return imp
}
