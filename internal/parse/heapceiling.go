package parse

import (
	"os"
	"strconv"

	ts "github.com/odvcencio/gotreesitter"
)

// defaultHeapCeilingMB is the growth of the process heap, in MiB, during one
// parse past which the parse is stopped. The profile card 5.3 asks for was not
// available, so this is the plan default: half the library's own 2 GiB.
const defaultHeapCeilingMB = 1024

// heapCeilingEnv is gotreesitter's switch for its process-heap ceiling, in
// MiB; 0 turns the ceiling off. The library reads it once, at the first parse.
const heapCeilingEnv = "GOT_PARSE_MEMORY_HARD_CEILING_MB"

// graphlume runs with the ceiling ON (defaultHeapCeilingMB) unless the variable
// is set; tests turn it off for timing (DisableHeapCeilingUnlessSet).
//
// WHY IT WAS OFF, AND WHY IT IS BACK.
// gotreesitter stops a parse of 64 KiB or more whose PROCESS heap has grown
// by 2 GiB since the parse began. To know, it calls runtime.ReadMemStats on
// entry and then every 256 steps, and ReadMemStats stops the world: every
// parse worker and the writer halt for each call. One parse of a 256 KiB Go
// file made 2,062 such stops; an index of opentelemetry-go (108 files of 64
// KiB or more) made 51,045, spent 5.4 s of its 18 s with the world stopped or
// stopping, and showed it as a third of the CPU spinning in the scheduler.
// With the ceiling off the same index made 127 and took 13 s.
//
// Nothing graphlume relies on is lost. Each parse is bounded by its own work
// limits, the library's arena and scratch budgets (which measure what the
// parse itself allocated and stay on), cancellation and a wall-clock ceiling
// (see parseOnce), and the process by its memory limit. The ceiling measured
// the whole process, so with parse workers running side by side it charged
// one file for another's allocations: a stop by it could differ from run to
// run (stopInfo.describe says so).
//
// It is back on because "bounded by the process's memory limit" is no bound at
// all when a user sets no limit: one pathological file could grow the heap
// until the OS killed the indexer. The stop-the-world cost was measured on a
// ceiling of 2 GiB checked from 64 KiB files up; a ceiling is only a safety
// net, so a stop by it is not a parse result: the file becomes text-only (see
// heapCeilingStopped) and its text stays searchable. Set the variable to 0 to
// turn it off, or to another size in MiB.
// DisableHeapCeilingUnlessSet turns the ceiling off unless the user set the
// variable. cmd/graphlume calls it first thing in main. It is not an init():
// a library that edits the environment on import changes every program and
// test that links it, before that program's own main has a say.
func DisableHeapCeilingUnlessSet() {
	if _, set := os.LookupEnv(heapCeilingEnv); !set {
		_ = os.Setenv(heapCeilingEnv, "0")
	}
}

// EnableHeapCeilingUnlessSet turns the ceiling on at defaultHeapCeilingMB
// unless the user set the variable. cmd/graphlume calls it first thing in main.
func EnableHeapCeilingUnlessSet() {
	if _, set := os.LookupEnv(heapCeilingEnv); !set {
		_ = os.Setenv(heapCeilingEnv, strconv.Itoa(defaultHeapCeilingMB))
	}
}

// heapCeilingStopped reports whether the parse was stopped by the process-heap
// ceiling, which is not a fact about the file.
func (s stopInfo) heapCeilingStopped() bool {
	return s.early && s.reason == ts.ParseStopMemoryBudget && s.memSource == "hard_ceiling"
}
