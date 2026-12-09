package gotypes

import (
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
// ahead unreserved, so a budget too small for one package (or taken by other
// processes) slows the check to one package at a time but never stops it.

// gotypesBytesPerSourceByte is the heap one byte of a package's source costs
// while it is checked: syntax tree, type information and the facts kept, with
// its imports' declarations already loaded. Calibrated from a heap-at-peak
// profile (--pprof heap-peak) of a resolve of a large Go module.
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
type admission struct {
	admit   func(kind string, bytes uint64) (func(), error)
	mu      sync.Mutex
	cond    *sync.Cond
	running int // packages of this check being checked now, reserved or not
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
// hold. It waits only while another package of this check runs, so it always
// returns: when nothing of this check runs, or the budget cannot be read, the
// package goes ahead unreserved. stop ends a wait early.
func (a *admission) acquire(bytes uint64, stop func() bool) func() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		release, err := a.admit("gotypes", bytes)
		if err == nil || !errors.Is(err, governor.ErrOverBudget) || a.running == 0 || stop() {
			if err != nil {
				release = nil
			}
			a.running++
			var once sync.Once
			return func() {
				once.Do(func() {
					if release != nil {
						release()
					}
					a.mu.Lock()
					a.running--
					a.cond.Broadcast()
					a.mu.Unlock()
				})
			}
		}
		a.cond.Wait()
	}
}
