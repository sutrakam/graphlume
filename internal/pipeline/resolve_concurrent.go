package pipeline

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # What Resolve does off its own goroutine, and what it does not
//
// The rules that bind a reference run on one goroutine, in file order, exactly
// as they always did: infer.Resolver keeps state between files (the parked
// queue, its lazily read tables, the candidate cache's LRU) and none of it is
// built for two files at once. Measured on a 1,277-file Go repository those
// rules are a tenth of the pass. The rest is two things that never needed that
// goroutine:
//
//   - the second parse that follows a file's function values to the calls made
//     through them (callableFlow), a pure function of one file's bytes; and
//   - writing each full batch of edges and outcomes.
//
// So the first is computed ahead for a page of files on worker goroutines and
// handed to the resolver when it asks, and the second goes to one writer
// goroutine that applies batches in the order they were filled. Neither
// changes what is computed or the order it is written in, which is why the
// graph is the one the serial pass builds (TestConcurrentResolveMatchesSerial).

// concurrentResolve reports whether this pass may read on one goroutine while
// another writes: the store has a writer connection of its own (a file in WAL
// mode, where a reader never waits for the writer), and the pass is not inside
// a write pass, whose statements all share one transaction.
func concurrentResolve(ctx context.Context, reg *registry.Registry, opts ResolveOptions) bool {
	return !opts.Serial && runtime.GOMAXPROCS(0) > 1 && reg.SeparateWriter() && !store.InPass(ctx)
}

// resolveBatch is one flush: edges first, then the outcomes of the references
// that produced them.
type resolveBatch struct {
	edges    []model.Edge
	outcomes []registry.RefOutcome
}

// resolveWriter applies batches on one goroutine, in the order submitted.
type resolveWriter struct {
	ch   chan resolveBatch
	done chan struct{}

	failed  atomic.Bool
	err     error // set before failed, read after it or after done
	written int   // read after done
}

// resolveWriterQueue is how many filled batches may wait for the writer. The
// resolver stops and waits past that, so what is resident stays a small
// multiple of one batch.
const resolveWriterQueue = 2

func startResolveWriter(ctx context.Context, reg *registry.Registry, runID int64) *resolveWriter {
	w := &resolveWriter{ch: make(chan resolveBatch, resolveWriterQueue), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for b := range w.ch {
			if w.failed.Load() {
				// Keep receiving so a blocked submit returns; write nothing
				// after a failure, as the serial pass stops at its first.
				continue
			}
			n, err := writeResolveBatch(ctx, reg, runID, b)
			w.written += n
			if err != nil {
				w.err = err
				w.failed.Store(true)
			}
		}
	}()
	return w
}

// submit hands a batch to the writer. It returns the writer's error once one
// has happened, so the pass stops at the next flush.
func (w *resolveWriter) submit(b resolveBatch) error {
	if w.failed.Load() {
		return w.err
	}
	w.ch <- b
	return nil
}

// close waits for every submitted batch and returns the edges that landed.
func (w *resolveWriter) close() (int, error) {
	close(w.ch)
	<-w.done
	return w.written, w.err
}

// writeResolveBatch writes one batch: every edge before any outcome, because
// an outcome written ahead of its edge would leave, after a crash, a reference
// that no longer looks pending and has no edge.
func writeResolveBatch(ctx context.Context, reg *registry.Registry, runID int64, b resolveBatch) (int, error) {
	n, err := reg.AddResolvedEdges(ctx, runID, b.edges)
	if err != nil {
		return 0, fmt.Errorf("write edges: %w", err)
	}
	if err := reg.MarkResolutions(ctx, b.outcomes); err != nil {
		return n, fmt.Errorf("record outcomes: %w", err)
	}
	return n, nil
}

// flowAhead computes the callable-flow sites of a page's files on worker
// goroutines before the resolver asks for them. The answer for a file is what
// fn returns for it, whoever computes it.
type flowAhead struct {
	fn      func(registry.FileRefs) []infer.CallableSite
	workers int

	mu    sync.Mutex
	ready map[int64]*flowResult
}

type flowResult struct {
	done  chan struct{}
	sites []infer.CallableSite
	ok    bool // false: not computed (stopped, or fn panicked); the asker computes it
}

// flowAheadWorkers bounds the goroutines parsing ahead: each holds one file's
// syntax tree.
const flowAheadWorkers = 4

func newFlowAhead(fn func(registry.FileRefs) []infer.CallableSite) *flowAhead {
	n := min(runtime.GOMAXPROCS(0), flowAheadWorkers)
	if fn == nil || n < 2 {
		return nil
	}
	return &flowAhead{fn: fn, workers: n, ready: map[int64]*flowResult{}}
}

// start begins computing the page's sites and returns the function that ends
// it: it waits for the workers, so nothing reads the page after the caller's
// use of it is over, and forgets the page's results.
func (a *flowAhead) start(page []registry.FileRefs) (stop func()) {
	results := make([]*flowResult, len(page))
	a.mu.Lock()
	for i := range page {
		results[i] = &flowResult{done: make(chan struct{})}
		a.ready[page[i].FileID] = results[i]
	}
	a.mu.Unlock()

	var next atomic.Int64
	var stopped atomic.Bool
	var wg sync.WaitGroup
	for w := 0; w < min(a.workers, len(page)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(page) {
					return
				}
				res := results[i]
				if !stopped.Load() {
					a.compute(page[i], res)
				}
				close(res.done)
			}
		}()
	}
	return func() {
		stopped.Store(true)
		wg.Wait()
		a.mu.Lock()
		for i := range page {
			delete(a.ready, page[i].FileID)
		}
		a.mu.Unlock()
	}
}

// compute runs fn for one file. A panic in fn is left for the goroutine that
// asks for the file, which calls fn itself and meets it where the serial pass
// would.
func (a *flowAhead) compute(fr registry.FileRefs, res *flowResult) {
	defer func() { _ = recover() }()
	res.sites = a.fn(fr)
	res.ok = true
}

// sites is the resolver's hook: the file's sites, computed ahead when the
// file is of the page in progress and here when it is not.
func (a *flowAhead) sites(fr registry.FileRefs) []infer.CallableSite {
	a.mu.Lock()
	res := a.ready[fr.FileID]
	a.mu.Unlock()
	if res == nil {
		return a.fn(fr)
	}
	<-res.done
	if !res.ok {
		return a.fn(fr)
	}
	return res.sites
}
