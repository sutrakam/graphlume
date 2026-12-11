// Package snapshot holds the generations of an in-memory view of an index
// run (the CSR graph is one) and moves readers from one generation to the
// next with a single atomic pointer swap.
//
// A generation is immutable once published. The next one is built beside it,
// by patching it with the files that changed since it was built when those
// are known, or by loading the run whole when they are not. Readers keep
// generation N while N+1 is built and are never made to wait for it: the
// update pass builds it (Store.Advance), or else the first reader to find
// the run moved on while nothing builds. Generations are published in
// order: one built for an older run or an older mutation sequence never
// replaces a newer one.
package snapshot

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
)

// Generation is one published state of a view: the value built for run Run
// at its mutation sequence Seq.
type Generation[T any] struct {
	Run   int64
	Seq   int64
	Value T
	// Patched reports that the value was built by patching the previous
	// generation rather than loaded whole.
	Patched bool
}

// newerThan reports whether g supersedes h. Runs only move forward (a new
// committed run has a larger id), and within a run the sequence only grows.
func (g *Generation[T]) newerThan(h *Generation[T]) bool {
	if h == nil {
		return true
	}
	if g.Run != h.Run {
		return g.Run > h.Run
	}
	return g.Seq > h.Seq
}

// Source builds the values of a view.
type Source[T any] interface {
	// Load builds the value for run at sequence seq from scratch.
	Load(ctx context.Context, run, seq int64) (T, error)
	// Changed reports the files whose rows changed in run since sequence
	// since. ok is false when that is not known (the record was pruned or
	// a writer changed the whole run), and the caller loads instead.
	Changed(ctx context.Context, run, since int64) (files []int64, ok bool, err error)
	// Patch builds a new value from base, which it must not modify, with
	// the rows of the given files read again.
	Patch(ctx context.Context, base T, run int64, files []int64) (T, error)
}

// BaseChanger is a Source that names the changed files from the published
// value rather than from its generation's sequence. A view whose sequence is
// not the run's mutation_seq (the context catalogue keys on mutation_seq and
// a write count together) keeps in the value where its rows were read from,
// and Store asks it instead of Changed.
type BaseChanger[T any] interface {
	ChangedSince(ctx context.Context, base T, run int64) (files []int64, ok bool, err error)
}

// Store holds the current generation of one view.
type Store[T any] struct {
	src Source[T]
	cur atomic.Pointer[Generation[T]]
	// build serialises builders, so each generation is built from the one
	// before it. Readers never take it.
	build sync.Mutex
}

// New returns an empty Store whose generations src builds.
func New[T any](src Source[T]) *Store[T] {
	return &Store[T]{src: src}
}

// Current returns the published generation, or nil. It never waits.
func (s *Store[T]) Current() *Generation[T] {
	return s.cur.Load()
}

// fresh reports whether g answers for (run, seq): it is that run's
// generation at seq or later.
func fresh[T any](g *Generation[T], run, seq int64) bool {
	return g != nil && g.Run == run && g.Seq >= seq
}

// At returns the generation a reader answers from, for run at sequence seq.
//
// The published generation is returned at once when it is fresh enough, and
// also when it is of the same run and the next one is being built: readers
// keep generation N until N+1 is swapped in, and never wait for its build.
// When nothing builds it, the reader builds the next generation itself
// (patched from the published one when the changed files are known, loaded
// whole when not); readers arriving meanwhile are answered from N. Only a
// reader with no generation of run to fall back on waits for a build.
func (s *Store[T]) At(ctx context.Context, run, seq int64) (*Generation[T], error) {
	g := s.cur.Load()
	if fresh(g, run, seq) {
		return g, nil
	}
	if g != nil && g.Run == run {
		if !s.build.TryLock() {
			return g, nil
		}
	} else {
		s.build.Lock()
	}
	defer s.build.Unlock()
	return s.buildLocked(ctx, run, seq)
}

// Advance builds and publishes the generation for run at sequence seq, and
// returns once it is published. The update pass calls it after it moved the
// run's sequence, so the next generation is built on its path and not on a
// reader's; readers meanwhile keep the published one (see At). The changed
// files are those the run's change log recorded, read by Source.Changed.
func (s *Store[T]) Advance(ctx context.Context, run, seq int64) (*Generation[T], error) {
	s.build.Lock()
	defer s.build.Unlock()
	return s.buildLocked(ctx, run, seq)
}

// buildLocked builds the generation for (run, seq) unless the published one
// already answers for it. The caller holds build.
func (s *Store[T]) buildLocked(ctx context.Context, run, seq int64) (*Generation[T], error) {
	base := s.cur.Load()
	if fresh(base, run, seq) {
		// Another builder got there first.
		return base, nil
	}
	if base != nil && base.Run == run {
		var files []int64
		var ok bool
		var err error
		if bc, isBC := s.src.(BaseChanger[T]); isBC {
			files, ok, err = bc.ChangedSince(ctx, base.Value, run)
		} else {
			files, ok, err = s.src.Changed(ctx, run, base.Seq)
		}
		if err != nil {
			return nil, err
		}
		if ok {
			return s.patchLocked(ctx, base, seq, files)
		}
	}
	v, err := s.src.Load(ctx, run, seq)
	if err != nil {
		return nil, err
	}
	return s.install(&Generation[T]{Run: run, Seq: seq, Value: v}), nil
}

// patchLocked builds and publishes base's successor. The caller holds build.
func (s *Store[T]) patchLocked(ctx context.Context, base *Generation[T], seq int64, files []int64) (*Generation[T], error) {
	v, err := s.src.Patch(ctx, base.Value, base.Run, files)
	if err != nil {
		return nil, err
	}
	return s.install(&Generation[T]{Run: base.Run, Seq: seq, Value: v, Patched: true}), nil
}

// install publishes g and returns it, or returns the published generation
// when that is newer.
func (s *Store[T]) install(g *Generation[T]) *Generation[T] {
	if s.publish(g) {
		return g
	}
	return s.cur.Load()
}

// publish swaps g in unless the published generation is as new or newer.
func (s *Store[T]) publish(g *Generation[T]) bool {
	for {
		cur := s.cur.Load()
		if !g.newerThan(cur) {
			return false
		}
		if s.cur.CompareAndSwap(cur, g) {
			return true
		}
	}
}

// AtDetached is At with the build kept off the caller's request: it runs
// under a context that the caller's cancellation does not reach, so a reader
// that gives up does not abandon a half-built generation the next reader
// would have to start again. The caller returns when its context ends; the
// build goes on and is published. A panic in the Source is returned as an
// error.
func (s *Store[T]) AtDetached(ctx context.Context, run, seq int64) (*Generation[T], error) {
	type result struct {
		g   *Generation[T]
		err error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			if p := recover(); p != nil {
				r = result{err: fmt.Errorf("snapshot: build panicked: %v", p)}
			}
			done <- r
		}()
		r.g, r.err = s.At(context.WithoutCancel(ctx), run, seq)
	}()
	select {
	case r := <-done:
		return r.g, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
