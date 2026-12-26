package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
	"github.com/sutrakam/graphlume/pkg/model"
)

// withdrawUnproven takes back the edges an earlier pass imported and this one
// no longer proves, once every index is imported and before the proof is
// applied. Without it a call that a changed dependency or a changed re-export
// had moved kept its old target at exact, beside the new one: neither file of
// the old edge had changed, so nothing else removed it.
//
// An edge goes only when this pass can speak for its file: an index imported
// now read it, every step it belongs to was imported, and the file on disk is
// the one the index run hashed. Any other edge is held as it was; held says
// how many, and the pass is then not recorded as done, so that the next one
// imports again and judges them.
//
// The files that lost an edge are resolved again and settled against the
// compiler edges they still have, which leaves them as a first import into a
// new index would: a call the compiler no longer proves has the resolver's
// edge and grade, and one it now proves elsewhere has only that.
//
// files is the run's files now; changed names those not as they were when the
// pass began.
func withdrawUnproven(ctx context.Context, reg *registry.Registry, runID int64, root string, files []model.File,
	changed func(string) bool, steps []CompilerIndexStep, unproven *scipimport.Unproven) (withdrawn, overturned, held int, err error) {
	left := unproven.Left()
	if len(left) == 0 {
		return 0, 0, 0, nil
	}
	byPath := make(map[string]model.File, len(files))
	for _, f := range files {
		byPath[f.Path] = f
	}
	repo, err := os.OpenRoot(root)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("withdraw unproven edges: %w", err)
	}
	defer func() { _ = repo.Close() }()
	var ids []int64
	for p, edges := range left {
		f, ok := byPath[p]
		if !ok || (changed != nil && changed(p)) || !everyStepImported(steps, f) || hashFile(repo, p) != f.ContentHash {
			held += len(edges)
			continue
		}
		ids = append(ids, edges...)
	}
	if held > 0 {
		slog.Debug("kept compiler edges this pass did not prove and could not judge", "edges", held)
	}
	if len(ids) == 0 {
		return 0, 0, held, nil
	}
	slices.Sort(ids)
	withdrawn, fileIDs, err := reg.WithdrawSCIPEdges(ctx, runID, ids)
	if err != nil || len(fileIDs) == 0 {
		return withdrawn, 0, held, err
	}
	if _, err := Resolve(ctx, reg, runID, ResolveOptions{Files: fileIDs, SkipRunWide: true, RepoRoot: root}); err != nil {
		return withdrawn, 0, held, fmt.Errorf("resolve the files that lost a compiler edge: %w", err)
	}
	again := map[int64]bool{}
	for _, id := range fileIDs {
		again[id] = true
	}
	var paths []string
	for _, f := range files {
		if again[f.ID] {
			paths = append(paths, f.Path)
		}
	}
	st, err := reg.MarkCompilerResolutionsIn(ctx, runID, paths)
	return withdrawn, int(st.Overturned), held, err
}

// everyStepImported reports whether each project f belongs to had its index
// imported in this pass. One that failed, timed out or was not run may have
// proved what the others did not.
func everyStepImported(steps []CompilerIndexStep, f model.File) bool {
	for i := range steps {
		s := &steps[i]
		if !s.family[f.Language] || (s.Dir != "" && s.Dir != "." && !strings.HasPrefix(f.Path, s.Dir+"/")) {
			continue
		}
		if s.Skipped != "" || s.Err != nil || (!s.Ran && !s.Reused) || s.Current {
			return false
		}
	}
	return true
}

// withdrawUnproven runs the withdrawal for the run imported into and records
// what it did. It reports whether the pass can go on.
func (o *CompilerIndexOutcome) withdrawUnproven(ctx context.Context, reg *registry.Registry, runID int64, root string,
	changed func(string) bool, unproven *scipimport.Unproven) bool {
	files, err := reg.Files(ctx, runID)
	if err == nil {
		var overturned int
		o.Unproven, overturned, o.Held, err = withdrawUnproven(ctx, reg, runID, root, files, changed, o.Steps, unproven)
		o.Withdrawn += overturned
	}
	if err != nil {
		o.Err = err
	}
	return err == nil
}
