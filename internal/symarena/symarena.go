// Package symarena holds one copy of each string a run's in-memory symbol
// tables share.
//
// Two views of the same symbols live in a serving process: the capability
// symbol index (names, qualified names, paths, kinds for impact and lookup)
// and the context catalogue (the same symbols, for task packs). Each was
// loaded by its own query, and database/sql hands back a fresh string per row
// per column, so every name, qualified name and path was held twice. Both
// views intern through the arena of the run they were built for, so a string
// both hold is held once.
//
// An arena belongs to one run. A new run gets a new arena; the previous run's
// is kept while views built for it may still be swapped out, and older ones
// are dropped so their strings go when the last view holding them does.
// Within one run an in-place update adds the strings it introduces; names it
// removes stay until the run is replaced, which bounds the growth to what was
// edited during the run's life.
package symarena

import (
	"strings"
	"sync"
)

// Arena interns strings for one run. A nil Arena interns nothing: Intern
// returns its argument, so a view built without an arena still works.
type Arena struct {
	mu   sync.RWMutex
	strs map[string]string
}

// Intern returns the arena's copy of s, adding s when the arena has none.
func (a *Arena) Intern(s string) string {
	if a == nil || s == "" {
		return s
	}
	a.mu.RLock()
	if got, ok := a.strs[s]; ok {
		a.mu.RUnlock()
		return got
	}
	a.mu.RUnlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if got, ok := a.strs[s]; ok {
		return got
	}
	cloned := strings.Clone(s)
	a.strs[cloned] = cloned
	return cloned
}

// Len reports how many distinct strings the arena holds.
func (a *Arena) Len() int {
	if a == nil {
		return 0
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.strs)
}

// keep is how many runs' arenas the process holds: the current run and the
// one before it, whose views a reader may still be using while the new run's
// are built. A process serving more than keep runs at once (the shared
// store) evicts and recreates arenas, so two views of one run may intern
// through different arenas and lose the dedup between them; answers are
// unaffected, only the memory saving.
const keep = 2

var pool struct {
	mu     sync.Mutex
	runs   [keep]int64
	arenas [keep]*Arena
}

// ForRun returns the arena of runID, creating it when the process has none.
// Interning is by value, so two databases in one process that share a run id
// share an arena without harm: it only merges equal strings.
func ForRun(runID int64) *Arena {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for i, a := range pool.arenas {
		if a != nil && pool.runs[i] == runID {
			if i > 0 {
				copy(pool.runs[1:i+1], pool.runs[:i])
				copy(pool.arenas[1:i+1], pool.arenas[:i])
				pool.runs[0], pool.arenas[0] = runID, a
			}
			return a
		}
	}
	a := &Arena{strs: make(map[string]string, 4096)}
	copy(pool.runs[1:], pool.runs[:keep-1])
	copy(pool.arenas[1:], pool.arenas[:keep-1])
	pool.runs[0], pool.arenas[0] = runID, a
	return a
}
