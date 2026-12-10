// Package snapshot holds the generations of an in-memory view of an index
// run (the CSR graph is one) and moves readers from one generation to the
// next with a single atomic pointer swap.
//
// A generation is immutable once published. The next one is built beside it,
// by patching it with the files that changed since it was built when those
// are known, or by loading the run whole when they are not; readers holding
// generation N keep reading it, and a reader asking for N is never made to
// wait for N+1. Generations are published in order: one built for an older
// run or an older mutation sequence never replaces a newer one.
package snapshot

import (
	"context"
	"errors"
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

// ErrNoGeneration is returned by Patch when there is no generation to patch.
var ErrNoGeneration = errors.New("snapshot: no generation to patch")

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

// At returns a generation for run at sequence seq or later. The published
// one is returned at once when it is fresh enough; otherwise the next one is
// built (patched from the published one when the changed files are known,
// loaded whole when not) and published. Readers of the published generation
// are not held up meanwhile.
func (s *Store[T]) At(ctx context.Context, run, seq int64) (*Generation[T], error) {
	if g := s.cur.Load(); fresh(g, run, seq) {
		return g, nil
	}
	s.build.Lock()
	defer s.build.Unlock()
	base := s.cur.Load()
	if fresh(base, run, seq) {
		// Another builder got there while this one waited.
		return base, nil
	}
	if base != nil && base.Run == run {
		files, ok, err := s.src.Changed(ctx, run, base.Seq)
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

// Patch builds the generation after the published one, for sequence seq of
// the same run, with changedFiles read again, and publishes it. The update
// pass that changed those files calls it to hand readers its result without
// a reload.
func (s *Store[T]) Patch(ctx context.Context, seq int64, changedFiles []int64) (*Generation[T], error) {
	s.build.Lock()
	defer s.build.Unlock()
	base := s.cur.Load()
	if base == nil {
		return nil, ErrNoGeneration
	}
	if fresh(base, base.Run, seq) {
		return base, nil
	}
	return s.patchLocked(ctx, base, seq, changedFiles)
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
