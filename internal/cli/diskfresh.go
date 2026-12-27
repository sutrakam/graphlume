package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Does the index match the files on disk? (mcp.DiskComparer)
//
// An answer says "current" only when it does, uncommitted edits included;
// otherwise it says "stale" and names the files that differ. See
// internal/mcp/diskstate.go for why.
//
// THE COST. Comparing walks the tree and hashes what its size and times do
// not settle (pipeline's trust rule): tens of milliseconds on a few hundred
// files, 1.3 s on 32,000. Every tool call cannot pay that, and does not have
// to: after a comparison, a stat of each file and directory it saw tells
// whether anything may have changed since: 0.6 ms on gitleaks' 576 files and
// directories, 8 ms on 9,000 (eight stats at a time; measured under a load
// average of 16). The tree is walked
// again only when that stat finds a difference or the index was written. The
// edit check's own walk, when it just ran, is taken as the comparison
// (seed), so its call does not walk twice.
//
// WHAT A STAT CATCHES. A file whose size, modification time or inode change
// time moved (any write: the change time cannot be set by a program), a file
// that is gone, and a directory whose entries changed (a file added, removed
// or renamed into it: an editor's atomic save, a new package). A time within
// diskRacyWindow of the walk that took it cannot tell a write during the walk
// from one before it, so such an entry is always looked at again (git's
// "racily clean" entry; see internal/acquire/fs/trust.go). Every directory
// the walk entered is stat'ed, those holding no file it saw included, so a
// file added to an empty folder (or to a new folder inside one) is caught by
// that folder's time. Not caught: a file added inside a directory the walk
// did not enter (excluded or ignored), which no reader of the index sees.
type diskComparer struct {
	root   string
	reg    *registry.Registry
	walker func() (*fs.Walker, error)
	// budget bounds one walk inside a tool call; past it the answer says
	// the files were not compared.
	budget time.Duration
	now    func() time.Time

	mu         sync.Mutex
	snap       *diskSnapshot
	verifiedAt time.Time // when snap was last confirmed: taken, or a stat found nothing
	w          *fs.Walker
	inflight   *diskWalk // a comparison still running, or finished and not yet taken
	// distrust is set when a stat found a difference, or the edit check
	// began a write: snap is not believed again until a walk replaces it
	// (seed or compare).
	distrust bool
	// confirmed is set by the edit check's stat that found nothing, or its
	// seed, just before the same call asks DiskState: that call need not
	// stat again. Used once, and only within diskReuse.
	confirmed bool
}

// diskSnapshot is one comparison: the files that differed, and what a stat
// of every file and directory the walk saw returned.
type diskSnapshot struct {
	token   string // the index state compared against (diskIndexToken)
	changed []string
	began   time.Time // when the walk it records began
	entries []diskEntry
}

type diskEntry struct {
	abs  string
	key  statKey
	racy bool // its times are too close to the walk to be believed
}

// diskReuse bounds how old the edit check's confirmation may be for the
// answer of the same call to take it without a stat of its own.
const diskReuse = 25 * time.Millisecond

// diskCompareBudget bounds the walk one tool call may wait for, as status
// bounds its own (statusWalkBudget).
var diskCompareBudget = 1500 * time.Millisecond

// oneShotDiskBudget is diskCompareBudget for a command whose answer must not
// depend on how fast the walk was: long enough for a loaded machine or a very
// large tree, and still an end.
const oneShotDiskBudget = 20 * time.Second

func newDiskComparer(g *Global, reg *registry.Registry) *diskComparer {
	cfg := g.Config()
	return &diskComparer{
		root:   cfg.RepoRoot,
		reg:    reg,
		walker: func() (*fs.Walker, error) { return fs.NewWalker(cfg.RepoRoot, cfg) },
		budget: diskCompareBudget,
		now:    time.Now,
	}
}

// diskIndexToken names the committed index state: any write to it moves it.
func diskIndexToken(ctx stdctx.Context, reg *registry.Registry) (string, *model.IndexRun, error) {
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return "", nil, err
	}
	seq, err := reg.MutationSeq(ctx, run.ID)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("%d/%d/%d/%d", run.ID, seq, run.StartedUnix, run.FinishedUnix), run, nil
}

// DiskState implements mcp.DiskComparer.
func (c *diskComparer) DiskState(ctx stdctx.Context, walk bool) devmcp.DiskState {
	c.mu.Lock()
	defer c.mu.Unlock()
	confirmed := c.confirmed
	c.confirmed = false
	if confirmed && c.snap != nil && !c.distrust && c.inflight == nil && c.now().Sub(c.verifiedAt) < diskReuse {
		// The edit check of this call confirmed it a moment ago (its stat,
		// or its seed after a write): nothing to read again.
		return devmcp.DiskState{Compared: true, Changed: c.snap.changed, At: c.verifiedAt}
	}
	tok, run, err := diskIndexToken(ctx, c.reg)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			return devmcp.DiskState{Why: "there is no committed index"}
		}
		return devmcp.DiskState{Why: "the index could not be read: " + err.Error()}
	}
	c.adopt()
	now := c.now()
	if c.snap != nil && !c.distrust && c.snap.token == tok {
		if !probeChanged(c.snap.entries) {
			c.verifiedAt = now
			return devmcp.DiskState{Compared: true, Changed: c.snap.changed, At: now}
		}
	}
	if !walk {
		return devmcp.DiskState{Why: "files may have changed since the last comparison, and this tool answers without waiting for one"}
	}
	return c.compare(ctx, tok, run)
}

// diskWalk is one comparison running off the call that started it: a walk
// past the call's budget goes on, and the next call takes its result.
type diskWalk struct {
	done  chan struct{}
	snap  *diskSnapshot
	began time.Time
	err   error
}

// diskWalkCeiling bounds a comparison that runs on past its call.
const diskWalkCeiling = 2 * time.Minute

// compare walks the tree and compares it with the index, waiting for it up
// to the budget. Called with mu held; it is released while waiting.
func (c *diskComparer) compare(ctx stdctx.Context, tok string, run *model.IndexRun) devmcp.DiskState {
	if err := c.startWalk(ctx, tok, run); err != nil {
		return devmcp.DiskState{Why: "the working tree cannot be read: " + err.Error()}
	}
	dw := c.inflight
	timer := time.NewTimer(c.budget)
	defer timer.Stop()
	c.mu.Unlock()
	select {
	case <-dw.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	c.mu.Lock()
	select {
	case <-dw.done:
	default:
		return devmcp.DiskState{Why: fmt.Sprintf("the comparison did not finish within %s; it goes on, and a later answer says what it found", c.budget)}
	}
	c.adopt()
	if dw.err != nil {
		return devmcp.DiskState{Why: "the comparison failed: " + dw.err.Error()}
	}
	if c.snap == nil {
		return devmcp.DiskState{Why: "the comparison was overtaken by a newer one"}
	}
	return devmcp.DiskState{Compared: true, Changed: c.snap.changed, At: c.verifiedAt}
}

// startWalk starts a comparison off the caller unless one is running.
// Called with mu held.
func (c *diskComparer) startWalk(ctx stdctx.Context, tok string, run *model.IndexRun) error {
	if c.w == nil {
		w, err := c.walker()
		if err != nil {
			return err
		}
		c.w = w
	}
	if c.inflight != nil {
		return nil
	}
	dw := &diskWalk{done: make(chan struct{}), began: c.now()}
	c.inflight = dw
	walker, reg, root := c.w, c.reg, c.root
	go func() {
		defer close(dw.done)
		wctx, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), diskWalkCeiling)
		defer cancel()
		changed, seen, err := compareDisk(wctx, reg, run, walker)
		if err != nil {
			dw.err = err
			return
		}
		dirs := walker.Dirs()
		// Taken against the token read before the walk: a write that
		// landed during it leaves the two different, and the next call
		// compares again.
		dw.snap = &diskSnapshot{token: tok, changed: changed, began: dw.began,
			entries: snapshotEntries(root, seen, dirs, dw.began)}
	}()
	return nil
}

// prime starts the first comparison when the server opens, so the first
// answer takes it instead of walking the tree inside its own call. Only
// where no edit check will walk first (its walk seeds the comparison).
func (c *diskComparer) prime(ctx stdctx.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snap != nil || c.inflight != nil {
		return
	}
	tok, run, err := diskIndexToken(ctx, c.reg)
	if err != nil {
		return
	}
	_ = c.startWalk(ctx, tok, run)
}

// adopt takes a finished comparison's result, unless a newer one (a seed)
// is already held. Called with mu held.
func (c *diskComparer) adopt() {
	dw := c.inflight
	if dw == nil {
		return
	}
	select {
	case <-dw.done:
	default:
		return
	}
	c.inflight = nil
	if dw.snap != nil && (c.snap == nil || !c.snap.began.After(dw.began)) {
		c.snap = dw.snap
		c.verifiedAt = dw.began
		c.distrust = false
	}
}

// suspect reports whether the files on disk may differ from what the last
// comparison saw, or the index was written since: the edit check's cue to
// look now instead of waiting out its interval.
func (c *diskComparer) suspect(ctx stdctx.Context) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.adopt()
	if c.snap == nil || c.distrust {
		return true
	}
	tok, _, err := diskIndexToken(ctx, c.reg)
	if err != nil || tok != c.snap.token || probeChanged(c.snap.entries) {
		c.distrust = true
		return true
	}
	c.verifiedAt = c.now()
	c.confirmed = true
	return false
}

// writing tells the comparer the edit check is about to write the index:
// what it holds is not believed until a walk replaces it.
func (c *diskComparer) writing() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.distrust = true
}

// seed takes the edit check's comparison as this comparer's: changes is
// every file its walk saw (pipeline.DiffWith, which lists unchanged files
// too), dirs every directory it entered, began when the walk started, and
// remaining the changed files the check left as the index holds them. Called after the check's write, so the
// token read here is the state the answer reads.
func (c *diskComparer) seed(ctx stdctx.Context, changes []pipeline.FileChange, dirs []string, began time.Time, remaining []string) {
	tok, _, err := diskIndexToken(ctx, c.reg)
	if err != nil {
		return
	}
	seen := make([]string, 0, len(changes))
	for _, ch := range changes {
		if ch.Kind != pipeline.ChangeDeleted {
			seen = append(seen, ch.Path)
		}
	}
	left := append([]string(nil), remaining...)
	sort.Strings(left)
	left = compactStrings(left)
	entries := snapshotEntries(c.root, seen, dirs, began)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap = &diskSnapshot{token: tok, changed: left, began: began, entries: entries}
	c.verifiedAt = c.now()
	c.distrust = false
	c.confirmed = true
}

func compactStrings(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// compareDisk lists the files on disk whose content differs from run's:
// added, edited or deleted. Only what a reader of the index would see
// differently counts. A file of no language counts only when the indexer
// reads it all the same (pipeline.ReadsWithoutGrammar: .env, a Gradle script,
// a gettext catalogue). One the walk skips (binary, too large, excluded)
// never does, and neither does a file
// whose content is unchanged but whose extractor version moved (that is
// `graphlume index`'s to redo, not an edit). seen is every path the walk
// found, for the snapshot.
func compareDisk(ctx stdctx.Context, reg *registry.Registry, run *model.IndexRun, walker *fs.Walker) (changed, seen []string, err error) {
	indexed, err := reg.Files(ctx, run.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("read indexed files: %w", err)
	}
	prior := make(map[string]*model.File, len(indexed))
	var trust *fs.Trust
	if run.StartedUnix > 0 {
		trust = &fs.Trust{Files: make(map[string]fs.Known, len(indexed)), VerifiedUnix: run.StartedUnix}
	}
	for i := range indexed {
		f := &indexed[i]
		prior[f.Path] = f
		if trust != nil {
			k := fs.Known{SizeBytes: f.SizeBytes, ModTimeUnix: f.ModTimeUnix, ContentHash: f.ContentHash,
				Language: f.Language, DetectedBy: f.DetectedBy}
			if f.ContentHash == "" {
				k.SkipReason = f.ParseError
			}
			trust.Files[f.Path] = k
		}
	}
	current, err := walker.WalkTrusting(ctx, trust)
	if err != nil {
		return nil, nil, fmt.Errorf("discovery: %w", err)
	}
	seen = make([]string, 0, len(current))
	found := make(map[string]bool, len(current))
	for _, d := range current {
		seen = append(seen, d.Path)
		found[d.Path] = true
		f, ok := prior[d.Path]
		switch {
		case !ok:
			if !d.Skipped && (d.Language != "" || pipeline.ReadsWithoutGrammar(d.Path)) {
				changed = append(changed, d.Path)
			}
		case f.Language == "" && d.Language == "" && !pipeline.ReadsWithoutGrammar(d.Path):
			// Neither side reads it: nothing a reader sees moved.
		case f.ContentHash != d.ContentHash:
			changed = append(changed, d.Path)
		}
	}
	for p, f := range prior {
		if !found[p] && f.ContentHash != "" && (f.Language != "" || pipeline.ReadsWithoutGrammar(p)) {
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed, seen, nil
}

// diskRacyWindow is how close to a walk a file's change time may be before
// its stat is not believed: a write in the same clock tick as the walk's read
// leaves the times the walk saw. File systems with nanosecond times stamp
// them from a clock with ticks of a few milliseconds at most; a time with no
// fraction of a second comes from one that keeps whole seconds (HFS+, FAT
// keeps two), and gets fs.RacyWindowSeconds.
const diskRacyWindow = 100 * time.Millisecond

// snapshotEntries stats each of files (slash paths under root), each of
// walked (the directories the walk entered, fs.Walker.Dirs) and every
// directory above them, the root included.
func snapshotEntries(root string, files, walked []string, began time.Time) []diskEntry {
	dirs := map[string]bool{".": true}
	for _, d := range walked {
		dirs[d] = true
	}
	for _, f := range files {
		for d := path.Dir(f); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	entries := make([]diskEntry, 0, len(files)+len(dirs))
	for _, f := range files {
		entries = append(entries, diskEntry{abs: filepath.Join(root, filepath.FromSlash(f))})
	}
	for d := range dirs {
		entries = append(entries, diskEntry{abs: filepath.Join(root, filepath.FromSlash(d))})
	}
	cut := began.UnixNano()
	forEachEntry(entries, func(e *diskEntry) bool {
		fi, err := os.Lstat(e.abs) //nolint:gosec // G703: a path the walk of the project root listed; only its stat is read
		if err != nil {
			e.racy = true // gone since the walk: look again next time
			return false
		}
		e.key = statKeyOf(fi)
		window := diskRacyWindow
		if e.key.when()%int64(time.Second) == 0 {
			window = fs.RacyWindowSeconds * time.Second
		}
		e.racy = e.key.when() >= cut-int64(window)
		return false
	})
	return entries
}

// probeChanged reports whether any entry's stat differs from the one
// recorded, the entry is gone, or its times were too close to the walk to be
// believed. It stops at the first.
func probeChanged(entries []diskEntry) bool {
	return forEachEntry(entries, func(e *diskEntry) bool {
		if e.racy {
			return true
		}
		fi, err := os.Lstat(e.abs) //nolint:gosec // G703: a path the walk of the project root listed; only its stat is read
		return err != nil || statKeyOf(fi) != e.key
	})
}

// diskSerialBelow is the entry count below which stats run one at a time;
// above it, diskStatWorkers at once: on 9,000 entries one at a time took
// 26-37 ms, eight at a time 10 ms.
const (
	diskSerialBelow = 512
	diskStatWorkers = 8
)

// forEachEntry runs fn over entries, several at a time on a large set, and
// reports whether any call returned true; it stops at the first that does.
func forEachEntry(entries []diskEntry, fn func(*diskEntry) bool) bool {
	if len(entries) < diskSerialBelow {
		for i := range entries {
			if fn(&entries[i]) {
				return true
			}
		}
		return false
	}
	workers := min(diskStatWorkers, max(runtime.GOMAXPROCS(0), 1))
	var hit atomic.Bool
	var wg sync.WaitGroup
	chunk := (len(entries) + workers - 1) / workers
	for lo := 0; lo < len(entries); lo += chunk {
		hi := min(lo+chunk, len(entries))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := lo; i < hi && !hit.Load(); i++ {
				if fn(&entries[i]) {
					hit.Store(true)
				}
			}
		}()
	}
	wg.Wait()
	return hit.Load()
}
