package cli

import (
	"bytes"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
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

// watchAllIdleOverride and watchAllHold are test seams.
var (
	watchAllIdleOverride time.Duration
	watchAllHold         func(event string)
)

// watchTarget is a registered repository `watch --all` may watch.
type watchTarget struct {
	root, name, policy string
	used               time.Time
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
		t := watchTarget{root: p.RootPath, name: p.Name, policy: p.WatchPolicy}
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

	start := func(t watchTarget) {
		pg, err := projectGlobal(g, t.root)
		if err != nil {
			note(t.root, fmt.Sprintf("[%s] not watched: %v", t.name, err))
			return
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
			w := &prefixWriter{prefix: "[" + t.name + "] ", w: sink}
			opts := watchOpts{idle: watchAllIdle}
			if watchAllIdleOverride > 0 {
				opts.idle = watchAllIdleOverride
			}
			opts.onHold = watchAllHold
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
				note(t.root, fmt.Sprintf("[%s] stopped watching: %v", t.name, err))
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
			if _, ok := active[root]; !ok {
				start(t)
			}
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
