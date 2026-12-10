package pipeline

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

// incrementalInSlices applies changes in steps of batch files, stopping to
// start no new step once budget has passed. With batch <= 0, or a change that
// fits one step, it is exactly Incremental.
//
// A step is committed before the next begins, and files not reached still
// differ from the index, so a pass cut short loses nothing: the next one
// finds them again. This is what a pass that takes minutes needs, where one
// transaction-sized unit of work thrown away at a time limit would be started
// over, whole, by every trigger.
// The run's pending set (registry.SetPendingChanges) names the files not applied yet, so readers can tell which files are mid-update.
func incrementalInSlices(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	walker *fs.Walker,
	changes []FileChange,
	opts IncrementalOptions,
	batch int,
	budget time.Duration,
) (IncrementalStats, error) {
	var work, touched []FileChange
	for _, ch := range changes {
		switch {
		case ch.Kind != ChangeSame:
			work = append(work, ch)
		case ch.Touched:
			touched = append(touched, ch)
		}
	}
	if batch <= 0 || len(work) <= batch {
		s, err := Incremental(ctx, reg, runID, walker, changes, opts)
		if err != nil {
			return s, err
		}
		return s, reg.SetPendingChanges(ctx, runID, keptPending(s.VanishedKept))
	}
	if err := reg.SetPendingChanges(ctx, runID, pendingOf(work)); err != nil {
		return IncrementalStats{}, err
	}

	began := time.Now()
	var total IncrementalStats
	done := 0
	for done < len(work) {
		if done > 0 && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {
			break
		}
		end := min(done+batch, len(work))
		step := append([]FileChange(nil), work[done:end]...)
		if end == len(work) {
			step = append(step, touched...)
		}
		s, err := Incremental(ctx, reg, runID, walker, step, opts)
		total.add(s)
		if err != nil {
			return total, err
		}
		applied := make([]string, 0, end-done)
		for _, ch := range work[done:end] {
			if !slices.Contains(s.VanishedKept, ch.Path) {
				applied = append(applied, ch.Path)
			}
		}
		if err := reg.DropPendingChanges(ctx, runID, applied); err != nil {
			return total, err
		}
		done = end
	}
	total.Remaining = int64(len(work) - done)
	return total, nil
}

// keptPending is the pending rows for files a pass left as they were because
// their symbols vanished unproven: status shows them until a pass applies them.
func keptPending(paths []string) []registry.PendingChange {
	var out []registry.PendingChange
	for _, p := range paths {
		out = append(out, registry.PendingChange{Path: p, Kind: string(ChangeModified)})
	}
	return out
}

// pendingOf is the pending-change rows for work: the files a sliced pass has
// not applied yet.
func pendingOf(work []FileChange) []registry.PendingChange {
	out := make([]registry.PendingChange, len(work))
	for i, ch := range work {
		out[i] = registry.PendingChange{Path: ch.Path, Kind: string(ch.Kind)}
	}
	return out
}

// add sums what another step did.
func (s *IncrementalStats) add(o IncrementalStats) {
	s.Examined += o.Examined
	s.VanishedKept = append(s.VanishedKept, o.VanishedKept...)
	s.Added += o.Added
	s.Modified += o.Modified
	s.Deleted += o.Deleted
	s.Unchanged += o.Unchanged
	s.Symbols += o.Symbols
	s.CompilerProofRestored += o.CompilerProofRestored
	s.CompilerProofProjects += o.CompilerProofProjects
	s.ReResolved += o.ReResolved
	s.IdentityFallbacks += o.IdentityFallbacks
	s.BodyOnlyDefinitions += o.BodyOnlyDefinitions
	s.SummaryCutoffs += o.SummaryCutoffs
	s.DefinitionsBackfilled += o.DefinitionsBackfilled
	s.ScopedBinders += o.ScopedBinders
	s.ScopedClientCalls += o.ScopedClientCalls
	s.GoTypesFiles += o.GoTypesFiles
	s.GoTypesSessionHits += o.GoTypesSessionHits
	s.DurableFiles += o.DurableFiles
	// A path resolved again by two slices is one path, and the list stays
	// sorted, as ReResolvedPaths promises.
	if len(o.ReResolvedPaths) > 0 {
		seen := make(map[string]bool, len(s.ReResolvedPaths)+len(o.ReResolvedPaths))
		merged := make([]string, 0, len(s.ReResolvedPaths)+len(o.ReResolvedPaths))
		for _, p := range append(append([]string(nil), s.ReResolvedPaths...), o.ReResolvedPaths...) {
			if !seen[p] {
				seen[p] = true
				merged = append(merged, p)
			}
		}
		sort.Strings(merged)
		s.ReResolvedPaths = merged
	}
}

// parseAhead reads and parses the files of a change while an earlier one is
// being written, up to a few files ahead: writing a file is one transaction
// at a time, but extracting its facts is independent work, and doing both in
// turn kept a large change on one core.
type parseAhead struct {
	results []*aheadResult
	window  chan struct{}
	quit    chan struct{}
}

type aheadResult struct {
	facts FileFacts
	err   error
	ready chan struct{}
}

func startParseAhead(ctx context.Context, walker *fs.Walker, parsers parse.Registry, changes []FileChange, workers int) *parseAhead {
	if workers <= 0 {
		workers = min(4, max(1, runtime.NumCPU()))
	}
	a := &parseAhead{
		results: make([]*aheadResult, len(changes)),
		window:  make(chan struct{}, workers*3),
		quit:    make(chan struct{}),
	}
	var need []int
	for i, ch := range changes {
		if ch.Kind == ChangeAdded || ch.Kind == ChangeModified {
			a.results[i] = &aheadResult{ready: make(chan struct{})}
			need = append(need, i)
		}
	}
	if len(need) < 2 || workers == 1 {
		// Nothing to overlap: the loop parses each file itself.
		for _, i := range need {
			a.results[i] = nil
		}
		return a
	}
	running := make(chan struct{}, workers)
	go func() {
		for _, i := range need {
			select {
			case a.window <- struct{}{}:
			case <-a.quit:
				return
			case <-ctx.Done():
				return
			}
			select {
			case running <- struct{}{}:
			case <-a.quit:
				return
			case <-ctx.Done():
				return
			}
			go func(i int) {
				defer func() { <-running }()
				ch := changes[i]
				r := a.results[i]
				r.facts, r.err = reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason)
				close(r.ready)
			}(i)
		}
	}()
	return a
}

// facts is the file's facts: from the worker that parsed it ahead, or parsed
// here when it was not (a change too small to overlap, or one the workers
// were stopped before).
func (a *parseAhead) facts(ctx context.Context, i int, walker *fs.Walker, parsers parse.Registry, ch FileChange) (FileFacts, error) {
	r := a.results[i]
	if r == nil {
		return reindexOne(ctx, walker, parsers, ch.Path, ch.SkipReason)
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		return FileFacts{}, ctx.Err()
	}
	<-a.window
	return r.facts, r.err
}

// stop releases the workers still waiting for the consumer.
func (a *parseAhead) stop() { close(a.quit) }

// ErrBulkChange is returned by Refresh when the change is too large to apply
// in place. The caller rebuilds the index, which reads every file in parallel
// and is faster per file than an update by a wide margin.
type ErrBulkChange struct {
	Changed   int // files added, modified or deleted
	Files     int // files in the comparison
	Threshold int
}

func (e *ErrBulkChange) Error() string {
	return fmt.Sprintf("%d of %d files changed (an in-place update is used below %d); a rebuild is faster",
		e.Changed, e.Files, e.Threshold)
}

// bulkThreshold is the number of changed files from which a rebuild is the
// better choice, or 0 when the check is off. files is the size of the
// comparison, which lists every file of the tree.
func (o RefreshOptions) bulkThreshold(files int) int {
	if o.BulkMin <= 0 {
		return 0
	}
	n := o.BulkMin
	if o.BulkShare > 0 {
		n = max(n, files/o.BulkShare)
	}
	return n
}

func countWork(changes []FileChange) int {
	n := 0
	for _, ch := range changes {
		if ch.Kind != ChangeSame {
			n++
		}
	}
	return n
}

// drainResolveBacklog re-resolves the files earlier steps left, a step at a
// time, until none are left or the budget (counted from began) has passed. It
// returns how many are left. At least one step runs when there is a queue.
func drainResolveBacklog(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts IncrementalOptions,
	budget time.Duration,
	began time.Time,
) (int, error) {
	backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
	first := true
	for {
		paths, owed, err := backlog.load(ctx)
		if err != nil {
			return 0, fmt.Errorf("read the resolve queue: %w", err)
		}
		if len(paths) == 0 && !owed.Any() {
			return 0, nil
		}
		if !first && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {
			return len(paths), nil
		}
		first = false
		if len(paths) > 0 {
			plan, err := planReresolve(ctx, reg, runID, nil)
			if err != nil {
				return len(paths), fmt.Errorf("plan re-resolution: %w", err)
			}
			lim := resolveLimit{cap: opts.ResolveCap, take: true, backlog: backlog, owed: owed}
			resolved, err := reresolveIncremental(ctx, reg, runID, plan, false, lim)
			if err != nil {
				return len(paths), fmt.Errorf("incremental resolve: %w", err)
			}
			left, owedNow, err := backlog.load(ctx)
			if err != nil {
				return len(paths), err
			}
			if len(left) > 0 {
				if len(resolved) == 0 {
					// Nothing moved: the files named are gone. Do not spin.
					return len(left), nil
				}
				// The type check waits for the last step; keep it owed.
				if err := backlog.save(ctx, left, owedNow.Or(owedFor(resolved))); err != nil {
					return len(left), err
				}
				continue
			}
			owed = owedNow.Or(owedFor(resolved))
		}
		if err := settleOwed(ctx, reg, runID, opts.Root, opts.GoTypes, owed); err != nil {
			return 0, err
		}
		return 0, backlog.save(ctx, nil, registry.ResolveOwed{})
	}
}

// settleOwed runs the run-wide passes a queue deferred, once, when it is
// empty.
func settleOwed(ctx context.Context, reg *registry.Registry, runID int64, root string, session *gotypes.Session, owed registry.ResolveOwed) error {
	_, _, err := settleOwedChecked(ctx, reg, runID, root, session, owed, nil, ResolveOptions{})
	return err
}

// settleOwedChecked is settleOwed that also says whether the Go type check ran
// to completion: the compiler's edges kept across an edit stand only if it did
// (see registry.WithKeptGoCompilerEdges). sessionHits is the check's
// gotypes.Stats.SessionHits.
//
// goFiles, when non-nil, limits the type check to those files (see
// ScopedGoFiles); a settle of a persisted queue passes nil, because the files
// an earlier pass changed are not kept.
func settleOwedChecked(ctx context.Context, reg *registry.Registry, runID int64, root string, session *gotypes.Session, owed registry.ResolveOwed, goFiles []string, wide ResolveOptions) (typed bool, sessionHits int, err error) {
	if owed.Binders || owed.GoMounts || owed.RouteMounts {
		if err := RunWideBinders(ctx, reg, runID, withMounts(wide, owed)); err != nil {
			return false, 0, fmt.Errorf("run-wide binders: %w", err)
		}
	}
	if owed.GoTypes {
		if root != "" {
			out := CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: root, Files: goFiles, Session: session})
			typed = out.Ran && out.Err == nil
			sessionHits = out.Check.SessionHits
		}
		_, _ = MountGoRouters(ctx, reg, runID)
	}
	return typed, sessionHits, nil
}

// recoverQueuedChanges re-resolves the callers of files an earlier pass
// replaced and never re-resolved (a changed row is still queued). It returns
// how many files it re-resolved. With nothing queued it does nothing.
func recoverQueuedChanges(ctx context.Context, reg *registry.Registry, runID int64, opts IncrementalOptions) (int, error) {
	changes, err := reg.QueuedChanges(ctx, runID)
	if err != nil {
		return 0, fmt.Errorf("read queued changes: %w", err)
	}
	if len(changes) == 0 {
		return 0, nil
	}
	backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
	_, owed, err := backlog.load(ctx)
	if err != nil {
		return 0, fmt.Errorf("read the resolve queue: %w", err)
	}
	plan, err := planReresolve(ctx, reg, runID, nil)
	if err != nil {
		return 0, fmt.Errorf("plan re-resolution: %w", err)
	}
	lim := resolveLimit{cap: opts.ResolveCap, take: opts.ResolveCap > 0, backlog: backlog, owed: owed}
	resolved, err := reresolveIncremental(ctx, reg, runID, plan, true, lim)
	if err != nil {
		return 0, fmt.Errorf("incremental resolve: %w", err)
	}
	left, owedNow, err := backlog.load(ctx)
	if err != nil {
		return len(resolved), err
	}
	owedNow = owedNow.Or(owedFor(resolved))
	for _, c := range changes {
		if strings.HasSuffix(c.Path, ".go") {
			owedNow.GoTypes = true
		}
	}
	if lim.take && len(left) > 0 {
		return len(resolved), backlog.save(ctx, left, owedNow)
	}
	if err := settleOwed(ctx, reg, runID, opts.Root, opts.GoTypes, owedNow); err != nil {
		return len(resolved), err
	}
	// Settled for the files resolved so far; the type check stays owed if a
	// queue this pass did not take holds more.
	return len(resolved), backlog.save(ctx, left, registry.ResolveOwed{GoTypes: len(left) > 0 && owedNow.GoTypes})
}

// withMounts is wide with the router-mount passes owed this settle left in.
func withMounts(wide ResolveOptions, owed registry.ResolveOwed) ResolveOptions {
	wide.SkipGoMounts = !owed.GoMounts
	wide.SkipRouteMounts = !owed.RouteMounts
	return wide
}
