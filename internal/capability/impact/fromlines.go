package impact

import (
	"context"
	"slices"

	"github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/registry"
)

// LineSource is the optional half of ChangeSource that says which lines of a
// file changed, and what a committed file hashes to. *git.Repo is one.
//
// Without it a modified file seeds every definition it holds: a one-line
// change to one function reported every function in the file as modified,
// and the seeds, the risk score and every gate that reads them inherited the
// inflation.
type LineSource interface {
	ChangedLines(ctx context.Context, from, to string) (git.LineChanges, error)
	ContentHashesAt(ctx context.Context, rev string, paths []string) (map[string][]string, error)
}

// definitionReader is the optional registry method that gives definitions
// with their lines. *registry.Registry is one.
type definitionReader interface {
	DefinitionsInFiles(ctx context.Context, runID int64, paths []string) (map[string]*registry.FileDefinitions, error)
}

var (
	_ LineSource       = (*git.Repo)(nil)
	_ definitionReader = (*registry.Registry)(nil)
)

// narrowSeedsToLines keeps, of a modified or renamed file's seeds, the
// definitions whose lines the diff touches, on the side of the diff the index
// describes. It narrows a file only when that is known to be sound: the index
// is at one end of the range, the file's indexed content hash is the
// committed content at that end (an index of uncommitted edits has other
// lines), and the diff has hunks for it. Any other file keeps every seed, as
// before. outside names the files (index-space) that lost every seed: their
// changed lines are outside every definition (comments, imports, blank lines).
func narrowSeedsToLines(ctx context.Context, deps any, runID int64, req DiffRequest, rev, prefix string, seeds []Seed) (kept []Seed, outside []string) {
	ls, ok := req.Changes.(LineSource)
	if !ok {
		return seeds, nil
	}
	defs, ok := deps.(definitionReader)
	if !ok {
		return seeds, nil
	}
	newSide, end, ok := indexedEnd(ctx, req, rev)
	if !ok {
		return seeds, nil
	}

	var paths []string
	for _, s := range seeds {
		if (s.ChangeKind == git.ChangeModified || s.ChangeKind == git.ChangeRenamed) && !slices.Contains(paths, s.IndexedPath) {
			paths = append(paths, s.IndexedPath)
		}
	}
	if len(paths) == 0 {
		return seeds, nil
	}
	lines, err := ls.ChangedLines(ctx, req.BaseRev, req.HeadRev)
	if err != nil {
		return seeds, nil
	}
	spansOf := lines.Old
	if newSide {
		spansOf = lines.New
	}
	repoPaths := make([]string, len(paths))
	for i, p := range paths {
		repoPaths[i] = prefix + p
	}
	hashes, err := ls.ContentHashesAt(ctx, end, repoPaths)
	if err != nil {
		return seeds, nil
	}
	indexed, err := defs.DefinitionsInFiles(ctx, runID, paths)
	if err != nil {
		return seeds, nil
	}

	// touched[path] is the set of definitions the diff touches in a file that
	// can be narrowed; a path absent from it keeps every seed.
	touched := make(map[string]map[int64]bool, len(paths))
	for _, p := range paths {
		fd := indexed[p]
		spans := spansOf[prefix+p]
		if fd == nil || len(spans) == 0 || !slices.Contains(hashes[prefix+p], fd.File.ContentHash) {
			continue
		}
		ids := make(map[int64]bool)
		for _, sym := range fd.Symbols {
			for _, sp := range spans {
				if sp.Overlaps(sym.Range.Start.Line, sym.Range.End.Line) {
					ids[sym.ID] = true
					break
				}
			}
		}
		touched[p] = ids
	}
	if len(touched) == 0 {
		return seeds, nil
	}

	kept = seeds[:0:0]
	keptIn := make(map[string]bool, len(touched))
	for _, s := range seeds {
		ids, narrowed := touched[s.IndexedPath]
		if !narrowed || (s.ChangeKind != git.ChangeModified && s.ChangeKind != git.ChangeRenamed) {
			kept = append(kept, s)
			continue
		}
		if ids[s.ID] {
			kept = append(kept, s)
			keptIn[s.IndexedPath] = true
		}
	}
	for p := range touched {
		if !keptIn[p] {
			outside = append(outside, p)
		}
	}
	slices.Sort(outside)
	return kept, outside
}

// indexedEnd says which end of the range the index was built at, and names
// that end as a revision. ok is false when that cannot be said.
func indexedEnd(ctx context.Context, req DiffRequest, rev string) (newSide bool, end string, ok bool) {
	if rev == "" {
		return false, "", false
	}
	head := orHead(req.HeadRev)
	if rev == head {
		return true, head, true
	}
	if req.BaseRev != "" && rev == req.BaseRev {
		return false, req.BaseRev, true
	}
	resolver := req.Revisions
	if resolver == nil {
		if r, isResolver := req.Changes.(RevisionResolver); isResolver {
			resolver = r
		}
	}
	if resolver == nil {
		return false, "", false
	}
	revSHA, err := resolver.ResolveRevision(ctx, rev)
	if err != nil || revSHA == "" {
		return false, "", false
	}
	if sha, err := resolver.ResolveRevision(ctx, head); err == nil && sha == revSHA {
		return true, head, true
	}
	if req.BaseRev != "" {
		if sha, err := resolver.ResolveRevision(ctx, req.BaseRev); err == nil && sha == revSHA {
			return false, req.BaseRev, true
		}
	}
	return false, "", false
}
