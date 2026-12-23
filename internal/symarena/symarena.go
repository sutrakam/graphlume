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
	"hash/maphash"
	"strings"
	"sync"
)

// shards is how many independently locked maps an arena spreads its strings
// over. Two views of one run are loaded at once (the symbol index and the
// context catalogue), and with one lock every hit of one bounced the lock's
// cache line under the other: a hit measured 5x slower in parallel than alone.
// A power of two, so the shard is a mask of the hash.
const shards = 32

type shard struct {
	mu   sync.RWMutex
	strs map[string]string
	_    [40]byte // keeps neighbouring shards' locks off one cache line
}

// Arena interns strings for one run. A nil Arena interns nothing: Intern
// returns its argument, so a view built without an arena still works.
type Arena struct {
	seed   maphash.Seed
	shards [shards]shard
}

func newArena() *Arena {
	a := &Arena{seed: maphash.MakeSeed()}
	for i := range a.shards {
		a.shards[i].strs = make(map[string]string, 4096/shards)
	}
	return a
}

// Intern returns the arena's copy of s, adding s when the arena has none.
func (a *Arena) Intern(s string) string {
	if a == nil || s == "" {
		return s
	}
	sh := &a.shards[maphash.String(a.seed, s)&(shards-1)]
	sh.mu.RLock()
	if got, ok := sh.strs[s]; ok {
		sh.mu.RUnlock()
		return got
	}
	sh.mu.RUnlock()
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if got, ok := sh.strs[s]; ok {
		return got
	}
	cloned := strings.Clone(s)
	sh.strs[cloned] = cloned
	return cloned
}

// Len reports how many distinct strings the arena holds.
func (a *Arena) Len() int {
	if a == nil {
		return 0
	}
	n := 0
	for i := range a.shards {
		sh := &a.shards[i]
		sh.mu.RLock()
		n += len(sh.strs)
		sh.mu.RUnlock()
	}
	return n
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
	a := newArena()
	copy(pool.runs[1:], pool.runs[:keep-1])
	copy(pool.arenas[1:], pool.arenas[:keep-1])
	pool.runs[0], pool.arenas[0] = runID, a
	return a
}
