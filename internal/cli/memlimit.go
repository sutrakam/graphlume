package cli

import (
	"fmt"
	"log/slog"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/sutrakam/graphlume/internal/governor"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/store"
)

// DefaultIndexMemoryLimit is the soft heap limit `graphlume index` runs
// under when nothing else sets one and the repository is of ordinary size.
//
// A soft limit (runtime/debug.SetMemoryLimit) does not stop the process at a
// size; it makes the collector work harder as the heap approaches it, so
// garbage that would have waited for the next cycle is returned sooner. An
// index run is a stream of parse trees that die young next to a graph that
// lives, which is the case it suits.
//
// MEASURED, a full index of 561 C files (17.5 MiB of source, PostgreSQL's
// parser, 4 workers), median of three, on a 14-core Apple machine:
//
//	limit      wall     peak RSS
//	none       15.5 s   1,114 MB
//	1 GiB      15.5 s   1,029 MB   -8%
//	768 MiB    15.3 s     918 MB   -18%   (750 MiB measured)
//	500 MiB    16.1 s     844 MB   -24%   +4% wall
//
// 768 MiB is where the saving is still free: a fifth of the peak for no
// measurable time, where 500 MiB buys six points more for a few percent of
// wall clock.
const DefaultIndexMemoryLimit int64 = 768 << 20

// DefaultMemoryLimitMaxSource is the most source a run may discover for the
// default limit to apply. Past it the live heap is bigger than the limit, and
// a limit below the live set only makes the collector run flat out: 14,000
// files and 117 MiB of source took 283 s under 768 MiB against 254 s without
// (+11%), with no lower peak (1,818 MB against 1,414 MB, one run each). The cut
// is 64 MiB, between that and the 17.5 MiB that gained. An explicit limit is
// always applied.
const DefaultMemoryLimitMaxSource int64 = 64 << 20

// memoryLimitEnv names the environment variable that sets the index memory
// limit: a size such as 1GiB or 512MB, a plain number of bytes, or "off".
const memoryLimitEnv = "GRAPHLUME_MEMORY_LIMIT"

// indexMemoryLimit is the soft memory limit of one index run.
type indexMemoryLimit struct {
	previous int64
	applied  bool
	// limit is the explicit limit the run was given (the flag or
	// GRAPHLUME_MEMORY_LIMIT), 0 when there is none.
	limit int64
	// deferred is true when only the default is in play, which waits to see
	// how much source the run found; see DefaultMemoryLimitMaxSource.
	deferred bool
	log      *slog.Logger
	// parseBound is true while pipeline.SetParseMemoryAllowance holds a
	// bound this run set.
	parseBound bool
}

// newIndexMemoryLimit resolves the limit for an index run and, when it is an
// explicit one, applies it. flag is the value of --memory-limit ("" when not
// given). Precedence: GOMEMLIMIT (left alone: the runtime has applied it),
// then the flag, then GRAPHLUME_MEMORY_LIMIT, then the default, which is
// applied by Discovered. The flag and the variable are held to the same
// rules, the machine budget included; the error names the one that broke
// them.
func newIndexMemoryLimit(flag string, log *slog.Logger) (*indexMemoryLimit, error) {
	m := &indexMemoryLimit{log: log}
	if os.Getenv("GOMEMLIMIT") != "" {
		// The runtime has applied it, as a limit of the Go heap: it is not
		// changed, and one parse is held within it.
		if goHeap := debug.SetMemoryLimit(-1); goHeap < math.MaxInt64 {
			pipeline.SetParseMemoryAllowance(goHeap, goHeap)
			m.parseBound = true
		}
		return m, nil
	}
	spec, source := flag, "--memory-limit"
	if spec == "" {
		spec, source = os.Getenv(memoryLimitEnv), memoryLimitEnv
	}
	if spec == "" {
		m.deferred = true
		return m, nil
	}
	n, err := parseMemoryLimit(spec)
	if err == nil {
		err = checkLimitWithinBudget(n)
	}
	if err != nil {
		return m, fmt.Errorf("%s: %w", source, err)
	}
	if n > 0 {
		m.limit = n
		m.set(goHeapLimit(n))
		pipeline.SetParseMemoryAllowance(n, goHeapLimit(n))
		m.parseBound = true
	}
	return m, nil
}

// goHeapLimit is the Go heap's share of an explicit memory limit: the limit
// less what SQLite holds outside the Go heap (store.SQLiteReserveBytes), and
// at least half the limit.
//
// --memory-limit is a limit of the process. The runtime's soft limit counts
// only the Go runtime's memory, so set to the whole of it the process went
// past it by SQLite's page caches and buffers (CLI end-to-end IN-D3). The
// default limit is not divided: it was measured as a Go heap limit
// (DefaultIndexMemoryLimit).
func goHeapLimit(limit int64) int64 {
	return max(limit-store.SQLiteReserveBytes, limit/2)
}

// checkLimitWithinBudget refuses a limit larger than the machine-wide budget
// the governor admits stages against: a run allowed more heap than the whole
// family may reserve could never be admitted. "off" (0) asks for no limit and
// is not checked.
func checkLimitWithinBudget(limit int64) error {
	if limit <= 0 {
		return nil
	}
	b, err := machineBudget()
	if err != nil || b.Bytes == 0 {
		return nil //nolint:nilerr // an unknown budget cannot refuse a limit
	}
	if uint64(limit) > b.Bytes {
		return fmt.Errorf("%w: %d bytes asked, the machine budget is %d bytes (60%% of the memory this process may use)", governor.ErrOverBudget, limit, b.Bytes)
	}
	return nil
}

// addMemoryFlags registers --workers and --memory-limit on an indexing
// command, with the same meaning everywhere.
func addMemoryFlags(cmd *cobra.Command, workers *int, memLimit *string) {
	cmd.Flags().IntVar(workers, "workers", 0,
		"parse concurrency (default: half the CPUs, 4 to 8, fewer when the memory limit is low; peak memory scales with this)")
	cmd.Flags().StringVar(memLimit, "memory-limit", "",
		"memory limit for this run, such as 1GiB, or off; a file too large to parse within it is line-scanned (default 768MiB of Go heap; GOMEMLIMIT and GRAPHLUME_MEMORY_LIMIT also set it)")
}

// forwardMemoryFlags passes the values given to a parent command on to the
// index command it runs.
func forwardMemoryFlags(dst *cobra.Command, workers int, memLimit string) {
	if workers != 0 {
		_ = dst.Flags().Set("workers", strconv.Itoa(workers))
	}
	if memLimit != "" {
		_ = dst.Flags().Set("memory-limit", memLimit)
	}
}

func (m *indexMemoryLimit) set(limit int64) {
	if limit <= 0 || m.applied {
		return
	}
	m.previous = debug.SetMemoryLimit(limit)
	m.applied = true
	m.log.Debug("soft memory limit for this run", "bytes", limit)
}

// Discovered is told how much source the run found, and applies the default
// limit when that is within DefaultMemoryLimitMaxSource.
func (m *indexMemoryLimit) Discovered(_ int, sourceBytes int64) {
	if m == nil || !m.deferred || sourceBytes > DefaultMemoryLimitMaxSource {
		return
	}
	m.set(DefaultIndexMemoryLimit)
}

// SizingLimit is the limit the run's default worker count is sized for (see
// pipeline.WorkersFor): DefaultIndexMemoryLimit while only the default is in
// play, since it is applied once discovery ends and the workers are chosen
// before that; an explicit limit itself; otherwise 0, so the pipeline reads
// the limit in force (GOMEMLIMIT, or none for "off").
func (m *indexMemoryLimit) SizingLimit() int64 {
	if m != nil && m.deferred {
		return DefaultIndexMemoryLimit
	}
	if m != nil && m.limit > 0 {
		// The whole limit, as before the Go heap's share was taken from it:
		// WorkerMemoryBase counts the graph being written, SQLite's included.
		return m.limit
	}
	return 0
}

// Restore puts the previous limit back.
func (m *indexMemoryLimit) Restore() {
	if m != nil && m.parseBound {
		pipeline.SetParseMemoryAllowance(0, 0)
		m.parseBound = false
	}
	if m != nil && m.applied {
		debug.SetMemoryLimit(m.previous)
		m.applied = false
	}
}

// parseMemoryLimit reads "off" (0), a byte count, or a count with a KB, MB,
// GB (powers of 1000) or KiB, MiB, GiB (powers of 1024) suffix.
func parseMemoryLimit(s string) (int64, error) {
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "off", "none", "0":
		return 0, nil
	}
	units := []struct {
		suffix string
		mult   int64
	}{
		{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30},
		{"kb", 1000}, {"mb", 1000 * 1000}, {"gb", 1000 * 1000 * 1000},
		{"b", 1},
	}
	lower := strings.ToLower(t)
	mult := int64(1)
	for _, u := range units {
		if strings.HasSuffix(lower, u.suffix) {
			mult = u.mult
			lower = strings.TrimSpace(strings.TrimSuffix(lower, u.suffix))
			break
		}
	}
	n, err := strconv.ParseInt(lower, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf("memory limit %q: want a size such as 1GiB or 512MB, a number of bytes, or off", s)
	}
	return n * mult, nil
}

// validateMemoryFlags checks --workers and --memory-limit before a command
// does any work, so a bad value fails at once whichever command took it.
func validateMemoryFlags(workers int, memLimit string) error {
	if workers < 0 {
		return fmt.Errorf("--workers %d: must be zero (use the default) or positive", workers)
	}
	if memLimit == "" {
		return nil
	}
	n, err := parseMemoryLimit(memLimit)
	if err == nil {
		err = checkLimitWithinBudget(n)
	}
	if err != nil {
		return fmt.Errorf("--memory-limit: %w", err)
	}
	return nil
}
