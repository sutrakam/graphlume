package cli

import (
	"bytes"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/watch"
)

// watchAllDefaultMax is how many repositories `watch --all` keeps watched at
// once. A watched repository costs one descriptor per directory and, on
// macOS, a stat sweep of its tree every few seconds; the rest are kept
// current by their git hooks and by an agent's edit check.
const watchAllDefaultMax = 8

// watchAllRescan is how often `watch --all` reads the registry again, to pick
// up a repository just initialised and follow which ones are in use.
const watchAllRescan = time.Minute

// watchAllIdle is how long a repository under `watch --all` may see no change
// before it lets go of its writer connection and caches.
const watchAllIdle = 5 * time.Minute

// watchAllBackoffSteps are the waits after a repository's first, second and
// later failures to start or keep watching: a repository that cannot be
// watched is not retried every rescan.
var watchAllBackoffSteps = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// watchAllDescriptorReserve is what is left of the open-file limit for the
// process itself: the databases, locks, logs and sockets it holds beside the
// watches.
const watchAllDescriptorReserve = 256

// watchBackoffs tracks, per repository, how often watching failed in a row and
// when it may be tried again.
type watchBackoffs struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*watchBackoff
}

type watchBackoff struct {
	failures int
	retryAt  time.Time
}

func newWatchBackoffs(now func() time.Time) *watchBackoffs {
	return &watchBackoffs{now: now, m: map[string]*watchBackoff{}}
}

// fail records a failure for root and returns how long to wait before the
// next attempt: one minute, then five, then thirty from the third on.
func (b *watchBackoffs) fail(root string) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.m[root]
	if st == nil {
		st = &watchBackoff{}
		b.m[root] = st
	}
	d := watchAllBackoffSteps[min(st.failures, len(watchAllBackoffSteps)-1)]
	st.failures++
	st.retryAt = b.now().Add(d)
	return d
}

// waiting reports whether root is still inside its back-off, and how many
// failures in a row it has had.
func (b *watchBackoffs) waiting(root string) (failures int, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.m[root]
	if st == nil {
		return 0, false
	}
	return st.failures, b.now().Before(st.retryAt)
}

// reset forgets root's failures after it watched without trouble.
func (b *watchBackoffs) reset(root string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.m, root)
}

// descriptorBudget is how many watched directories one of repos repositories
// may place when they share an open-file limit: the limit less the process's
// own reserve, divided evenly, and never above want. 0 means the budget is
// exhausted and the repository is refused rather than started to fail at the
// kernel's limit half-registered.
func descriptorBudget(limit uint64, repos, want int) int {
	if repos < 1 {
		repos = 1
	}
	if limit <= watchAllDescriptorReserve {
		return 0
	}
	per := (limit - watchAllDescriptorReserve) / uint64(repos)
	if per > math.MaxInt {
		// An unlimited descriptor limit (RLIM_INFINITY) would wrap to a
		// negative share.
		per = math.MaxInt
	}
	share := int(per)
	if want > 0 && share > want {
		share = want
	}
	return share
}

// openFileLimit is the process's soft open-file limit, 0 when unknown.
var openFileLimit = func() uint64 {
	if rl, _, _ := machineLimits(""); rl != nil {
		return rl.Soft
	}
	return 0
}

// watchTarget is a registered repository `watch --all` may watch.
type watchTarget struct {
	root, name, policy string
	// id is the registry id, the repo label of the watcher's metrics, as
	// serve --all labels the same repository's calls.
	id   string
	used time.Time
}

// watchTargets lists the registered repositories to watch, most recently
// used first: every one whose policy is "always", then the "auto_lru" ones
// (the default) up to max in all. A repository whose index is gone, or whose
// policy is "disabled", is left out.
func watchTargets(reg *multirepo.GlobalRegistry, max int) []watchTarget {
	var always, lru []watchTarget
	for _, p := range reg.Projects {
		if p.Mode != "" && p.Mode != "single_repo" {
			continue
		}
		if _, err := os.Stat(projectIndexPath(p.RootPath)); err != nil {
			continue
		}
		t := watchTarget{root: p.RootPath, name: p.Name, policy: p.WatchPolicy, id: p.ID}
		if t.name == "" {
			t.name = p.ID
		}
		for _, at := range []string{p.LastQueriedAt, p.LastIndexedAt} {
			if ts, err := time.Parse(time.RFC3339, at); err == nil && ts.After(t.used) {
				t.used = ts
			}
		}
		switch p.WatchPolicy {
		case "disabled":
		case "always":
			always = append(always, t)
		default:
			lru = append(lru, t)
		}
	}
	sort.SliceStable(lru, func(i, j int) bool { return lru[i].used.After(lru[j].used) })
	out := always
	for _, t := range lru {
		if len(out) >= max {
			break
		}
		out = append(out, t)
	}
	return out
}

// watchAll is `watch --all`: one process that watches the most recently used
// registered repositories, each with the same loop as `watch`, and follows
// the registry as repositories are added or used. Each repository's lease
// means a `watch` or `serve --watch` already running on one is left to it.
// Updates across every repository share the machine's background slots
// (governor.go), so a pull in ten repositories is applied a few at a time.
func watchAll(ctx stdctx.Context, g *Global, debounce time.Duration, max int, debugMem bool, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if max < 1 {
		max = watchAllDefaultMax
	}
	sink := &lockedWriter{w: out}
	backoff := newWatchBackoffs(time.Now)
	fdLimit := openFileLimit()
	type running struct {
		cancel stdctx.CancelFunc
		done   chan struct{}
	}
	active := map[string]*running{}
	var wg sync.WaitGroup
	// said keeps a repeated note (watched elsewhere, a failure that recurs
	// each rescan) to one line until it changes.
	var saidMu sync.Mutex
	said := map[string]string{}
	note := func(root, line string) {
		saidMu.Lock()
		defer saidMu.Unlock()
		if said[root] == line {
			return
		}
		said[root] = line
		_, _ = fmt.Fprintln(sink, line)
	}
	defer func() {
		for _, r := range active {
			r.cancel()
		}
		wg.Wait()
	}()

	start := func(t watchTarget, repos int) {
		pg, err := projectGlobal(g, t.root)
		if err != nil {
			d := backoff.fail(t.root)
			note(t.root, fmt.Sprintf("[%s] not watched: %v (trying again in %s)", t.name, err, d))
			return
		}
		if fdLimit > 0 {
			// Every repository's directories are descriptors of this one
			// process: split what the limit leaves between them.
			want := pg.cfg.Freshness.MaxWatchDirs
			if want <= 0 {
				want = watch.DefaultMaxWatchDirs
			}
			share := descriptorBudget(fdLimit, repos, want)
			if share < 1 {
				note(t.root, fmt.Sprintf("[%s] not watched: no file descriptors left (open-file limit %d, %d kept back); raise 'ulimit -n' or lower --max",
					t.name, fdLimit, watchAllDescriptorReserve))
				return
			}
			pg.cfg.Freshness.MaxWatchDirs = share
		}
		if pg != g {
			pg.log = g.Log().With("project", t.name)
		}
		rctx, cancel := stdctx.WithCancel(ctx)
		r := &running{cancel: cancel, done: make(chan struct{})}
		active[t.root] = r
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(r.done)
			began := time.Now()
			w := &prefixWriter{prefix: "[" + t.name + "] ", w: sink}
			opts := watchOpts{idle: watchAllIdle, repo: t.id}
			if debugMem {
				opts.memLine = func(before, after uint64) {
					_, _ = fmt.Fprintf(w, "idle: released writer and caches, heap %d MB -> %d MB\n", before>>20, after>>20)
				}
			}
			err := watchLoopOpts(rctx, pg, debounce, w, io.Discard, opts)
			switch {
			case rctx.Err() != nil:
			case errors.Is(err, errAlreadyWatched):
				note(t.root, fmt.Sprintf("[%s] left to the process that already watches it", t.name))
			case err != nil:
				if time.Since(began) >= watchAllBackoffSteps[len(watchAllBackoffSteps)-1] {
					backoff.reset(t.root) // it ran a long while: this is a new failure, not a streak
				}
				d := backoff.fail(t.root)
				note(t.root, fmt.Sprintf("[%s] stopped watching: %v (trying again in %s)", t.name, err, d))
			}
		}()
	}

	rescan := func() {
		reg, err := multirepo.LoadGlobalRegistry(home)
		if err != nil {
			g.Log().Warn("read the repository registry", "error", err)
			return
		}
		want := map[string]watchTarget{}
		for _, t := range watchTargets(reg, max) {
			want[t.root] = t
		}
		for root, r := range active {
			select {
			case <-r.done:
				// Stopped on its own (watched elsewhere, or failed): tried
				// again below if it is still wanted.
				delete(active, root)
				continue
			default:
			}
			if _, ok := want[root]; !ok {
				r.cancel()
				<-r.done
				delete(active, root)
			}
		}
		for root, t := range want {
			if _, ok := active[root]; ok {
				continue
			}
			if n, wait := backoff.waiting(root); wait {
				note(root, fmt.Sprintf("[%s] not watched for now: it failed %d time(s) in a row; retrying after a back-off", t.name, n))
				continue
			}
			start(t, len(want))
		}
	}

	rescan()
	if len(active) == 0 {
		_, _ = fmt.Fprintln(sink, "No indexed repository is registered yet: run 'graphlume init --all' in one; this keeps checking.")
	}
	tick := time.NewTicker(watchAllRescan)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			_, _ = fmt.Fprintln(sink, "\nStopped.")
			return nil
		case <-tick.C:
			rescan()
		}
	}
}

// lockedWriter serialises writes from several watchers onto one stream.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// prefixWriter starts every line it writes with prefix.
type prefixWriter struct {
	prefix string
	w      io.Writer
	mid    bool
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	var buf bytes.Buffer
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		if !p.mid {
			buf.WriteString(p.prefix)
		}
		buf.Write(line)
		p.mid = line[len(line)-1] != '\n'
	}
	if _, err := p.w.Write(buf.Bytes()); err != nil {
		return 0, err
	}
	return len(b), nil
}
