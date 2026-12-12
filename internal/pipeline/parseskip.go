package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// skipTooSlow takes out of changes the modified files a refresh should not
// parse again because they are too slow to parse, and returns their paths.
//
// A parse the wall clock stopped is run-dependent, so diffAgainst never calls
// such a file unchanged: it is read again until a run reads it on its bytes
// alone. For a file the machine was merely busy for, that is the cure. For a
// file no machine parses inside its allowance it costs the whole allowance (4
// s for a small file, up to the 60 s ceiling) on every refresh. So a file is
// left as the index holds it, its change made ChangeSame, when all of these
// hold:
//
//   - the clock stopped registry.ClockStopsBeforeSkip parses in a row of one
//     content (parse_clock_stops; counted by whichever path writes the file);
//   - the index still holds the clock-stopped reading of that content;
//   - the file on disk still has that content: an edit is read;
//   - the allowance parsers would give it now is not above the one those
//     parses ran under: a raised parse limit is tried.
//
// A full index reads every file whatever the count says, and init --force
// starts a new index with no counts, so either retries the file. The
// skipped files are reported by registry.ParseSummary with the reason and
// how to retry.
//
// Every path that re-reads files (refresh, watch, a branch switch, an edit's
// refresh) passes through Incremental, which calls this before any file is
// parsed, so the decision is made once, here.
func skipTooSlow(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	parsers parse.Registry,
	changes []FileChange,
) ([]FileChange, []string, error) {
	var stops map[string]registry.ClockStop
	loaded := false
	var out []FileChange
	var skipped []string
	for i, ch := range changes {
		if ch.Kind != ChangeModified {
			continue
		}
		if !loaded {
			loaded = true
			var err error
			if stops, err = reg.ClockStops(ctx); err != nil {
				return changes, nil, err
			}
		}
		c, ok := stops[ch.Path]
		if !ok || c.Stops < registry.ClockStopsBeforeSkip {
			continue
		}
		f, err := reg.FileByPath(ctx, runID, ch.Path)
		if errors.Is(err, registry.ErrNotFound) {
			continue
		}
		if err != nil {
			return changes, nil, err
		}
		if !model.ParseErrorDependsOnRun(f.ParseError) || f.ContentHash != c.ContentHash {
			continue
		}
		allowed, ok := parse.ParseAllowance(parsers, f.Language, int(f.SizeBytes))
		if !ok || !c.TooSlow(f.ContentHash, allowed) {
			continue
		}
		// The content on disk, hashed as the walk hashes it. Anything that
		// stops the read leaves the file to the parse, which reports it.
		src, _, err := security.ReadFileContained(walker.Root(), ch.Path, security.WithMaxBytes(walker.ScanLimit()))
		if err != nil || fs.HashBytes(src) != c.ContentHash {
			continue
		}
		if out == nil {
			out = slices.Clone(changes)
		}
		out[i].Kind, out[i].Touched = ChangeSame, false
		skipped = append(skipped, ch.Path)
		slog.Info("refresh: skipped a file too slow to parse; it is read again once it changes, the parse limit is raised, or a full index runs",
			"path", ch.Path, "allowance", c.Limit, "stops", c.Stops)
	}
	if out == nil {
		return changes, nil, nil
	}
	return out, skipped, nil
}
