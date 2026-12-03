package cli

import "time"

// Priorities of the work that writes the index; lower runs first. See the
// table in docs/superpowers/plans/2026-12-02-hardening-w4-freshness-process.md.
const (
	prioAgent      = 0 // the edit check a tool call waits on
	prioImport     = 1 // enrichment import, an interactive index
	prioBackground = 2 // auto-index, watch, the lease leader's drain
	prioIdle       = 3 // embeddings
)

// priorityAging is how long a waiting writer waits to gain one level.
const priorityAging = 30 * time.Second
