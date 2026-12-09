package gotypes

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// Admission: how many repository packages are type-checked at once is bounded
// by the machine-wide memory budget as well as by the worker count. Before a
// worker checks a package it reserves the package's estimate under the kind
// "gotypes" and gives it back when the check ends; a reservation that does not
// fit waits for one of this check's own to end. A check holding nothing goes
// ahead unreserved, and alone, so a budget too small for one package (or taken
// by other processes) slows the check to one package at a time but never stops
// it.

// gotypesBytesPerSourceByte is the heap one byte of a package's source costs
// while it is checked: syntax tree, type information and the facts kept, with
// its imports' declarations already loaded. 12 is an uncalibrated default; it
// is to be calibrated from a heap-at-peak profile (--pprof heap-peak) of a
// resolve of a large Go module.
const gotypesBytesPerSourceByte = 12

// admitGoTypes reserves memory from the machine-wide budget; TestMain points
// it at a budget of the tests' own.
var admitGoTypes = governor.Admit

// estimate is the memory reserved to check files: their bytes (the overlay's
// where it has them) times gotypesBytesPerSourceByte. A file that cannot be
// read counts nothing; the check skips it too.
func (l *loader) estimate(files []string) uint64 {
	var n uint64
	for _, f := range files {
		if src, ok := l.overlay[f]; ok {
			n += uint64(len(src))
			continue
		}
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			n += uint64(fi.Size()) //nolint:gosec // G115: a regular file's size is not negative
		}
	}
	return n * gotypesBytesPerSourceByte
}

// admission gates the packages one check runs at once on the memory budget.
// The budget is asked outside mu: asking it is file I/O (a guard lock, a read
// of the reservations), so workers ask it side by side rather than one behind
// another's.
type admission struct {
	admit   func(kind string, bytes uint64) (func(), error)
	mu      sync.Mutex
	cond    *sync.Cond
	running int // packages of this check being checked now, reserved or not
	over    int // of those, the ones that went ahead unreserved over the budget
	sized   int // of those, the ones with source to check (an estimate above 0)
	peak    int // the most of sized at once; tests read it
	asking  int // packages asking the budget now, outside mu
	ended   int // packages whose hold has ended, ever; a refusal older than an end is asked again
	// linger, when set, runs as a package's hold ends, before anything is
	// given back: tests use it to keep packages counted a while.
	linger func()
}

func newAdmission(admit func(string, uint64) (func(), error)) *admission {
	if admit == nil {
		admit = admitGoTypes
	}
	a := &admission{admit: admit}
	a.cond = sync.NewCond(&a.mu)
	return a
}

// acquire waits until bytes may be checked and returns what ends the check's
// hold. It waits only while another package of this check runs or asks the
// budget, so it always returns: when nothing of this check runs, the budget
// cannot be read, or ctx is done, the package goes ahead unreserved. A package
// with nothing to check (bytes 0) reserves nothing. Cancelling ctx wakes a
// waiting package at once.
func (a *admission) acquire(ctx context.Context, bytes uint64) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if bytes == 0 {
		return a.start(0, nil, false, false)
	}
	var stopWake func() bool
	defer func() {
		if stopWake != nil {
			stopWake()
		}
	}()
	for {
		// While a package runs unreserved over the budget it is the only one
		// with source: what it uses is not counted, so nothing else may be.
		if a.over == 0 || ctx.Err() != nil {
			ended := a.ended
			a.asking++
			a.mu.Unlock()
			release, err := a.admit("gotypes", bytes)
			a.mu.Lock()
			a.asking--
			over := errors.Is(err, governor.ErrOverBudget)
			if err == nil && a.over > 0 && ctx.Err() == nil {
				// One went ahead over the budget while this one asked: give
				// the reservation back and wait for it.
				a.mu.Unlock()
				release()
				a.mu.Lock()
				continue
			}
			if err == nil || !over || ctx.Err() != nil {
				return a.start(bytes, release, err == nil, over)
			}
			if a.ended != ended {
				// A package gave its reservation back while this one asked:
				// the refusal may be stale, so ask again.
				continue
			}
			if a.running == 0 && a.asking == 0 {
				return a.start(bytes, nil, false, true)
			}
		}
		if stopWake == nil {
			stopWake = context.AfterFunc(ctx, func() {
				a.mu.Lock()
				a.cond.Broadcast()
				a.mu.Unlock()
			})
		}
		a.cond.Wait()
	}
}

// start counts a package as running, with a.mu held, and returns what ends
// its hold: release, when reserved, gives its reservation back.
func (a *admission) start(bytes uint64, release func(), reserved, over bool) func() {
	if !reserved {
		release = nil
	}
	a.running++
	if over {
		a.over++
	}
	if bytes > 0 {
		a.sized++
		a.peak = max(a.peak, a.sized)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if a.linger != nil {
				a.linger()
			}
			// The package stops counting as checked before its reservation
			// is given back, and stays running until it has been: a package
			// another worker is asking for in the freed room is never
			// counted beside this one, and a waiting package, woken only
			// after, asks a budget that no longer holds this reservation.
			// The reservation is given back outside mu (it is file I/O).
			a.mu.Lock()
			if bytes > 0 {
				a.sized--
			}
			a.mu.Unlock()
			if release != nil {
				release()
			}
			a.mu.Lock()
			a.running--
			if over {
				a.over--
			}
			a.ended++
			a.cond.Broadcast()
			a.mu.Unlock()
		})
	}
}
