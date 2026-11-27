package testgap

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// QueueOrder states the order of a gap queue, for a reader who wants to know
// why one gap is ahead of another.
const QueueOrder = "proven callers (descending), then trace spans (descending, only when trace data is loaded), " +
	"then commits to the file (descending, only when history was read), then path and line"

// QueueSignals are what a gap queue is ordered by beyond the gap report
// itself. Each is optional, and a nil one is not a key: a queue ordered by a
// span count of zero for every symbol would read as "the traces saw none of
// these", which nobody measured.
type QueueSignals struct {
	// Churn is commits per file path over the history window the caller read,
	// in the index's path space. Nil when no history was read.
	Churn map[string]int

	// Spans is how many trace spans were matched to each symbol id. Nil when
	// no trace data is loaded.
	Spans map[int64]int
}

// QueueEntry is one gap in the queue: a symbol the change reaches and no test
// was found for.
type QueueEntry struct {
	capability.Symbol

	Line int `json:"line,omitempty"`

	// Reach and Depth say how the change reaches it, as in the gap report.
	Reach impact.Reach `json:"reach"`
	Depth int          `json:"depth"`

	// ProvenCallers counts the callers a compiler proved (exact CALLS
	// edges). High and lower callers are leads, and not counted.
	ProvenCallers int `json:"proven_callers"`

	// ProvenCallersAtLeast marks a count the graph cut at its safety ceiling:
	// the symbol has at least ProvenCallers.
	ProvenCallersAtLeast bool `json:"proven_callers_at_least,omitempty"`

	// Spans is nil when no trace data is loaded.
	Spans *int `json:"otel_span_count,omitempty"`

	// Churn is the file's commits in the window read; zero when history was
	// not read (see Queue.HistoryRead).
	Churn int `json:"churn"`
}

// Queue is the gap report's uncovered symbols, in the order to write tests
// for them.
type Queue struct {
	Entries []QueueEntry `json:"entries"`

	TraceLoaded bool   `json:"trace_loaded"`
	HistoryRead bool   `json:"history_read"`
	Order       string `json:"order"`
}

// lineReader is the optional half of capability.Registry that reads where
// definitions start. Without it the queue orders by path alone.
type lineReader interface {
	SymbolsByIDs(ctx context.Context, runID int64, ids []int64) (map[int64]registry.SymbolHit, error)
}

var _ lineReader = (*registry.Registry)(nil)

// BuildQueue orders rep's uncovered symbols into a queue: the gaps with the
// most compiler-proven callers first, because a break there reaches the most
// code that certainly runs it; then the ones the traces saw run most; then the
// ones in the files that change most; then by position, so the order is total
// and stable.
//
// Covered and convention-only symbols are not in it, and neither are the
// symbols the report did not examine: "not looked at" is not a gap.
func BuildQueue(ctx context.Context, deps capability.Deps, runID int64, rep Report, sig QueueSignals) (Queue, error) {
	q := Queue{TraceLoaded: sig.Spans != nil, HistoryRead: sig.Churn != nil, Order: QueueOrder}
	if len(rep.Uncovered) == 0 {
		return q, nil
	}
	ids := make([]int64, len(rep.Uncovered))
	for i, r := range rep.Uncovered {
		ids[i] = r.ID
	}
	lines := map[int64]registry.SymbolHit{}
	if lr, ok := deps.Registry.(lineReader); ok {
		var err error
		if lines, err = lr.SymbolsByIDs(ctx, runID, ids); err != nil {
			return Queue{}, fmt.Errorf("testgap: queue positions: %w", err)
		}
	}
	for _, r := range rep.Uncovered {
		callers, cut, _, err := capability.NeighboursChecked(ctx, deps.Graph, r.ID, graph.Incoming,
			[]model.EdgeKind{model.EdgeCalls}, model.ConfidenceExact)
		if err != nil {
			return Queue{}, fmt.Errorf("testgap: proven callers of %s: %w", r.FQN, err)
		}
		e := QueueEntry{
			Symbol: r.Symbol, Line: lines[r.ID].StartLine, Reach: r.Reach, Depth: r.Depth,
			ProvenCallers: provenCallers(callers), ProvenCallersAtLeast: cut,
			Churn: sig.Churn[r.FilePath],
		}
		if sig.Spans != nil {
			n := sig.Spans[r.ID]
			e.Spans = &n
		}
		q.Entries = append(q.Entries, e)
	}
	sort.SliceStable(q.Entries, func(i, j int) bool { return queueLess(q.Entries[i], q.Entries[j]) })
	return q, nil
}

// provenCallers counts distinct exact callers. A caller with two call sites
// is one caller.
func provenCallers(ns []graph.Neighbour) int {
	seen := make(map[int64]bool, len(ns))
	for _, n := range ns {
		if n.Confidence == model.ConfidenceExact {
			seen[n.SymbolID] = true
		}
	}
	return len(seen)
}

func queueLess(a, b QueueEntry) bool {
	if a.ProvenCallers != b.ProvenCallers {
		return a.ProvenCallers > b.ProvenCallers
	}
	if as, bs := spansOf(a), spansOf(b); as != bs {
		return as > bs
	}
	if a.Churn != b.Churn {
		return a.Churn > b.Churn
	}
	if a.FilePath != b.FilePath {
		return a.FilePath < b.FilePath
	}
	if a.Line != b.Line {
		return a.Line < b.Line
	}
	return a.ID < b.ID
}

func spansOf(e QueueEntry) int {
	if e.Spans == nil {
		return 0
	}
	return *e.Spans
}
