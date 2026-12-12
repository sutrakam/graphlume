package uihub

import (
	"container/list"
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// Builder makes one project's API handler and the function that frees it. It
// is given the hub's context, not a request's: a runtime outlives the request
// that built it.
type Builder func(ctx context.Context, p Project) (http.Handler, func(), error)

// Config bounds the runtimes kept open.
type Config struct {
	// Max is how many runtimes stay open. It is a soft cap: a runtime serving
	// a request is never closed, so a burst can exceed it until requests end.
	Max int
	// Idle is how long a released runtime may go unused before it is closed.
	Idle time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// DefaultConfig uses the numbers the multi-repository store pool uses, so the
// two bound open indexes the same way.
func DefaultConfig() Config {
	d := multirepo.DefaultPoolConfig()
	return Config{Max: d.MaxOpenStores, Idle: d.IdleEvictAfter}
}

// ErrClosed is returned once the hub is shutting down.
var ErrClosed = errors.New("the hub is shutting down")

// ErrHeld is returned for a project whose files are being changed by the hub
// (a cleanup): its index is not opened until the change ends.
var ErrHeld = errors.New("the project is being cleaned up")

type projectRuntime struct {
	id       string
	h        http.Handler
	close    func()
	refs     int
	lastUsed time.Time
	retired  bool
	elem     *list.Element
	dbPath   string
	file     os.FileInfo
}

type flight struct {
	done chan struct{}
	err  error
	// retired is set when the project is retired or held while this build
	// runs: what it builds then serves the request that started it and is
	// closed at its release, never cached.
	retired bool
}

// Runtimes is the hub's cache of per-project APIs: built on first use,
// shared by concurrent first requests, reference counted while serving,
// closed least-recently-used first beyond Max, after Idle, on Retire, and
// rebuilt when the index file is replaced on disk.
type Runtimes struct {
	base  context.Context
	build Builder
	cfg   Config

	mu      sync.Mutex
	entries map[string]*projectRuntime
	lru     *list.List // front: most recently used
	flights map[string]*flight
	closed  bool
	// held counts the Holds on each project; busy counts its retired
	// runtimes still serving a request (closed at their last release).
	held map[string]int
	busy map[string]int
	// pending counts the builds in flight and the retired runtimes still
	// serving a request: each is closed later by whoever holds it, and
	// Close waits for them (see closeWait).
	pending sync.WaitGroup
}

// closeWait bounds how long Close waits for builds in flight and for
// runtimes still serving a request to close. The hub's server has already
// shut down by then, so they are ending; the bound only keeps a request that
// hangs from holding the process open.
var closeWait = 10 * time.Second

// NewRuntimes returns an empty cache whose builds run under base.
func NewRuntimes(base context.Context, b Builder, cfg Config) *Runtimes {
	def := DefaultConfig()
	if cfg.Max <= 0 {
		cfg.Max = def.Max
	}
	if cfg.Idle <= 0 {
		cfg.Idle = def.Idle
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Runtimes{
		base: base, build: b, cfg: cfg,
		entries: map[string]*projectRuntime{}, lru: list.New(), flights: map[string]*flight{},
		held: map[string]int{}, busy: map[string]int{},
	}
}

// Acquire returns p's handler, building it on first use, and the release the
// caller must call when its request ends. dbPath is p's index file, watched
// for replacement.
func (r *Runtimes) Acquire(ctx context.Context, p Project, dbPath string) (http.Handler, func(), error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, nil, ErrClosed
		}
		if r.held[p.ID] > 0 {
			r.mu.Unlock()
			return nil, nil, ErrHeld
		}
		var stale []*projectRuntime
		if e, ok := r.entries[p.ID]; ok {
			if !replacedOnDisk(e) {
				e.refs++
				e.lastUsed = r.cfg.Now()
				r.lru.MoveToFront(e.elem)
				r.mu.Unlock()
				return e.h, r.releaser(e), nil
			}
			stale = r.retireLocked(e)
		}
		if f, ok := r.flights[p.ID]; ok {
			r.mu.Unlock()
			closeAll(stale)
			select {
			case <-f.done:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
			if f.err != nil {
				return nil, nil, f.err
			}
			continue
		}
		f := &flight{done: make(chan struct{})}
		r.flights[p.ID] = f
		r.pending.Add(1) // done once the build is closed or handed over
		r.mu.Unlock()
		closeAll(stale)

		// Stat before building: if the file is replaced while the build reads
		// it, the next request sees a different file and rebuilds, instead of
		// this runtime being trusted for a file it may not have read.
		fi, _ := os.Stat(dbPath)
		h, closeFn, err := r.build(r.base, p)

		r.mu.Lock()
		delete(r.flights, p.ID)
		if err != nil {
			// Not cached: a re-index or a fix is picked up by the next request.
			f.err = err
			close(f.done)
			r.mu.Unlock()
			r.pending.Done()
			return nil, nil, err
		}
		if r.closed {
			close(f.done)
			r.mu.Unlock()
			if closeFn != nil {
				closeFn()
			}
			r.pending.Done()
			return nil, nil, ErrClosed
		}
		e := &projectRuntime{id: p.ID, h: h, close: closeFn, refs: 1, lastUsed: r.cfg.Now(), dbPath: dbPath, file: fi}
		if f.retired {
			// Retired or held while it was built: it serves this request and
			// is closed at its release.
			e.retired = true
			r.busy[p.ID]++
			r.pending.Add(1) // done at its last release
			close(f.done)
			r.mu.Unlock()
			r.pending.Done()
			return e.h, r.releaser(e), nil
		}
		e.elem = r.lru.PushFront(e)
		r.entries[p.ID] = e
		victims := r.trimLocked()
		close(f.done)
		r.mu.Unlock()
		r.pending.Done()
		closeAll(victims)
		return e.h, r.releaser(e), nil
	}
}

func (r *Runtimes) releaser(e *projectRuntime) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			e.refs--
			e.lastUsed = r.cfg.Now()
			var victims []*projectRuntime
			last := false
			if e.retired {
				if e.refs == 0 {
					victims = []*projectRuntime{e}
					last = true
					if r.busy[e.id]--; r.busy[e.id] <= 0 {
						delete(r.busy, e.id)
					}
				}
			} else {
				victims = r.trimLocked()
			}
			r.mu.Unlock()
			closeAll(victims)
			if last {
				r.pending.Done()
			}
		})
	}
}

// retireLocked removes e from the cache. It is returned for closing when no
// request holds it; otherwise its last release closes it.
func (r *Runtimes) retireLocked(e *projectRuntime) []*projectRuntime {
	if e.retired {
		return nil
	}
	e.retired = true
	delete(r.entries, e.id)
	r.lru.Remove(e.elem)
	if e.refs == 0 {
		return []*projectRuntime{e}
	}
	r.busy[e.id]++
	r.pending.Add(1) // done at its last release
	return nil
}

// trimLocked retires released runtimes from the least recently used end while
// more than Max are open.
func (r *Runtimes) trimLocked() []*projectRuntime {
	var out []*projectRuntime
	for el := r.lru.Back(); el != nil && r.lru.Len() > r.cfg.Max; {
		prev := el.Prev()
		if e := el.Value.(*projectRuntime); e.refs == 0 {
			out = append(out, r.retireLocked(e)...)
		}
		el = prev
	}
	return out
}

// Retire closes id's runtime now, or at its last release if it is serving. A
// build in flight for id is not cached when it completes.
func (r *Runtimes) Retire(id string) {
	r.mu.Lock()
	victims := r.retireIDLocked(id)
	r.mu.Unlock()
	closeAll(victims)
}

func (r *Runtimes) retireIDLocked(id string) []*projectRuntime {
	if f, ok := r.flights[id]; ok {
		f.retired = true
	}
	if e, ok := r.entries[id]; ok {
		return r.retireLocked(e)
	}
	return nil
}

// holdPoll is how often Hold looks for id's last runtime to close.
const holdPoll = 10 * time.Millisecond

// Hold retires id's runtime, refuses to open it again (Acquire returns
// ErrHeld) and waits until no runtime of id is open: a build in flight has
// finished and every request it served has released it. It is what a cleanup
// takes before deleting a project's index. The returned function ends the
// hold. When ctx ends first, the hold is dropped and ctx's error returned.
func (r *Runtimes) Hold(ctx context.Context, id string) (func(), error) {
	r.mu.Lock()
	r.held[id]++
	victims := r.retireIDLocked(id)
	r.mu.Unlock()
	closeAll(victims)
	var once sync.Once
	unhold := func() {
		once.Do(func() {
			r.mu.Lock()
			if r.held[id]--; r.held[id] <= 0 {
				delete(r.held, id)
			}
			r.mu.Unlock()
		})
	}
	t := time.NewTicker(holdPoll)
	defer t.Stop()
	for {
		r.mu.Lock()
		_, building := r.flights[id]
		clear := !building && r.busy[id] == 0
		r.mu.Unlock()
		if clear {
			return unhold, nil
		}
		select {
		case <-ctx.Done():
			unhold()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

// EvictIdle closes released runtimes unused for Idle and returns how many.
func (r *Runtimes) EvictIdle() int {
	now := r.cfg.Now()
	r.mu.Lock()
	var victims []*projectRuntime
	for _, e := range r.entries {
		if e.refs == 0 && now.Sub(e.lastUsed) >= r.cfg.Idle {
			victims = append(victims, r.retireLocked(e)...)
		}
	}
	r.mu.Unlock()
	closeAll(victims)
	return len(victims)
}

// Run evicts idle runtimes until ctx is done.
func (r *Runtimes) Run(ctx context.Context) {
	t := time.NewTicker(max(r.cfg.Idle/4, time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.EvictIdle()
		}
	}
}

// Len is how many runtimes are open.
func (r *Runtimes) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Open reports whether id has an open runtime.
func (r *Runtimes) Open(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.entries[id]
	return ok
}

// Max is how many runtimes stay open.
func (r *Runtimes) Max() int { return r.cfg.Max }

// Close retires every runtime; ones still serving close at their last
// release. It returns once they and every build in flight are closed, or
// after closeWait: a runtime reads and writes its project's index directory
// (the metrics snapshot, the answer cache's warm-up), and the caller is done
// with those directories once Close returns.
func (r *Runtimes) Close() {
	r.mu.Lock()
	r.closed = true
	var victims []*projectRuntime
	for _, e := range r.entries {
		victims = append(victims, r.retireLocked(e)...)
	}
	r.mu.Unlock()
	closeAll(victims)
	done := make(chan struct{})
	go func() {
		r.pending.Wait()
		close(done)
	}()
	t := time.NewTimer(closeWait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

func replacedOnDisk(e *projectRuntime) bool {
	if e.file == nil {
		return false
	}
	now, err := os.Stat(e.dbPath)
	return err != nil || !os.SameFile(e.file, now)
}

func closeAll(rs []*projectRuntime) {
	for _, e := range rs {
		if e.close != nil {
			e.close()
		}
	}
}
