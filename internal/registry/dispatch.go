package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// In-process dispatch.
//
// `mediator.Send(new Add.Command(slug))` calls the Handle method of the one
// class registered for Add.Command, and no call between them is written
// anywhere: the framework makes it. The extractor records each side as an
// event binding on an in-process broker (the dispatcher publishes the type,
// the handler method consumes it), one file at a time. This pass sees the
// whole run, pairs the two, and writes the dispatcher -> handler CALLS edge so
// `callers` of a handler names who dispatches to it.
//
// The edge is medium, never higher, and its detail states the rule that made
// it: the pairing is the framework's naming convention read from text.

// DispatchBroker is one in-process broker, in the registry's own terms (the
// extractor's list is handed in by the caller; the storage layer does not
// import the extractor).
type DispatchBroker struct {
	// Name is the broker as it appears in an event node's FQN.
	Name string
	// Label names the mechanism in the edge's detail.
	Label string
	// FanOut is true when a dispatch reaches every consumer of the type.
	FanOut bool
	// Fallback is a broker whose consumers are tried when this one has none
	// for the type.
	Fallback string
}

// DispatchStats is what BindDispatch did.
type DispatchStats struct {
	// Sites is how many dispatch sites the run holds.
	Sites int
	// Bound is how many of them reached at least one handler.
	Bound int
	// Ambiguous is how many matched several handlers that nothing chose
	// between; no edge is written for those.
	Ambiguous int
	// Edges is how many CALLS edges were added, Removed how many left over
	// from an earlier run no longer hold.
	Edges, Removed int
}

// dispatchDetailPrefix marks an edge this pass wrote, so a later run can take
// back the ones that no longer hold.
const dispatchDetailPrefix = "dispatch: "

type dispatchSite struct {
	symID  int64
	broker string
	topic  string // lower-case, as the event FQN keeps it
	name   string // as the source spells it
	path   string
	line   int
}

// BindDispatch pairs in-process dispatch sites with their handlers and writes
// the CALLS edges. It is idempotent, and an edge an earlier run wrote that no
// longer holds (a second handler made the pairing ambiguous) is removed.
func (r *Registry) BindDispatch(ctx context.Context, runID int64, brokers []DispatchBroker) (DispatchStats, error) {
	var st DispatchStats
	byName := make(map[string]DispatchBroker, len(brokers))
	for _, b := range brokers {
		byName[b.Name] = b
	}
	if len(byName) == 0 {
		return st, nil
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT ev.fqn, ev.name, k.name, e.src_id, f.path, e.evidence_line
		  FROM symbols ev
		  JOIN edges e ON e.dst_id = ev.id AND e.index_run_id = ev.index_run_id
		  JOIN edge_kinds k ON k.id = e.kind_id
		  JOIN symbols src ON src.id = e.src_id
		  JOIN files f ON f.id = src.file_id
		 WHERE ev.index_run_id = ? AND ev.kind = 'event'
		   AND ev.fqn >= 'event:' AND ev.fqn < 'event;'
		   AND k.name IN ('PUBLISHES', 'CONSUMES')
		 ORDER BY f.path, e.evidence_line, e.src_id`, runID)
	if err != nil {
		return st, fmt.Errorf("registry: read dispatch sites: %w", err)
	}
	var publishes []dispatchSite
	consumers := map[string][]dispatchSite{} // by broker
	for rows.Next() {
		var fqn, kind, p string
		var s dispatchSite
		if err := rows.Scan(&fqn, &s.name, &kind, &s.symID, &p, &s.line); err != nil {
			_ = rows.Close()
			return st, err
		}
		rest := strings.TrimPrefix(fqn, "event:")
		broker, topic, ok := strings.Cut(rest, ":")
		if !ok {
			continue
		}
		if _, known := byName[broker]; !known {
			continue
		}
		s.broker, s.topic, s.path = broker, topic, p
		if kind == "PUBLISHES" {
			publishes = append(publishes, s)
		} else {
			consumers[broker] = append(consumers[broker], s)
		}
	}
	if err := rows.Close(); err != nil {
		return st, err
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	st.Sites = len(publishes)
	if len(publishes) == 0 {
		return st, nil
	}

	type edgeKey struct {
		src, dst int64
		line     int
	}
	want := map[edgeKey]bool{}
	var edges []model.Edge
	srcIDs := map[int64]bool{}
	for _, p := range publishes {
		srcIDs[p.symID] = true
		b := byName[p.broker]
		targets, how, ambiguous := dispatchTargets(p, consumers[p.broker], b.FanOut)
		label := b.Label
		if len(targets) == 0 && !ambiguous && b.Fallback != "" {
			fb := byName[b.Fallback]
			targets, how, ambiguous = dispatchTargets(p, consumers[b.Fallback], fb.FanOut)
			if fb.Label != "" {
				label = fb.Label
			}
		}
		if ambiguous {
			st.Ambiguous++
			continue
		}
		if len(targets) == 0 {
			continue
		}
		st.Bound++
		for _, t := range targets {
			if t.symID == p.symID {
				continue
			}
			k := edgeKey{p.symID, t.symID, p.line}
			if want[k] {
				continue
			}
			want[k] = true
			edges = append(edges, model.Edge{
				SrcID: p.symID, DstID: t.symID, Kind: model.EdgeCalls,
				Confidence: model.ConfidenceMedium,
				Evidence: model.Evidence{
					FilePath: p.path,
					Range:    model.Range{Start: model.Position{Line: p.line}},
					Source:   model.SourceSourceCode,
					Detail: dispatchDetailPrefix + label + " " + p.name +
						" is handled by the callee; the framework makes the call (" + how + ")",
				},
			})
		}
	}

	// Edges of an earlier run that this one does not make.
	ids := make([]int64, 0, len(srcIDs))
	for id := range srcIDs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	old, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.src_id, e.dst_id, e.evidence_line
		  FROM edges e
		 WHERE e.index_run_id = ?1
		   AND e.src_id IN (SELECT value FROM json_each(?2))
		   AND e.kind_id IN (SELECT id FROM edge_kinds WHERE name = 'CALLS')
		   AND e.detail LIKE 'dispatch: %'`, runID, jsonIDs(ids))
	if err != nil {
		return st, fmt.Errorf("registry: read dispatch edges: %w", err)
	}
	var stale []int64
	for old.Next() {
		var id int64
		var k edgeKey
		if err := old.Scan(&id, &k.src, &k.dst, &k.line); err != nil {
			_ = old.Close()
			return st, err
		}
		if !want[k] {
			stale = append(stale, id)
		}
	}
	if err := old.Close(); err != nil {
		return st, err
	}
	if err := old.Err(); err != nil {
		return st, err
	}
	if len(stale) > 0 {
		tx, err := r.db.BeginWrite(ctx)
		if err != nil {
			return st, fmt.Errorf("registry: remove dispatch edges: begin: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM edges WHERE id IN (SELECT value FROM json_each(?))`, jsonIDs(stale)); err != nil {
			_ = tx.Rollback()
			return st, fmt.Errorf("registry: remove dispatch edges: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return st, err
		}
		st.Removed = len(stale)
	}

	written, err := r.AddResolvedEdges(ctx, runID, edges)
	if err != nil {
		return st, err
	}
	st.Edges = written
	return st, nil
}

// dispatchSegments splits a type name on the separators the languages use:
// `Conduit.Features.Add.Command`, `App\Jobs\SendMail`, `Billing::ChargeJob`.
func dispatchSegments(topic string) []string {
	return strings.FieldsFunc(topic, func(r rune) bool { return r == '.' || r == '\\' || r == ':' })
}

// commonTail counts the trailing segments two names share, and whether the
// shorter one is wholly a tail of the longer.
func commonTail(a, b []string) (n int, whole bool) {
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n, n == len(a) || n == len(b)
}

// dispatchTargets picks the handlers a dispatch site reaches.
//
// A dispatch names a type as its file spells it (`Add.Command`); a handler
// names it as its own file can qualify it (`Conduit.Features.Favorites.
// Add.Command`). They pair when one spelling is a tail of the other. When
// several different types pair, the one spelled most fully like the dispatch
// wins, then the one declared nearest the dispatching file; a tie that
// remains is refused, because a wrong caller is worse than a missing one.
func dispatchTargets(p dispatchSite, cands []dispatchSite, fanOut bool) (targets []dispatchSite, how string, ambiguous bool) {
	ps := dispatchSegments(p.topic)
	if len(ps) == 0 {
		return nil, "", false
	}
	type group struct {
		sites []dispatchSite
		tail  int
		near  int
	}
	groups := map[string]*group{}
	var order []string
	for _, c := range cands {
		n, whole := commonTail(ps, dispatchSegments(c.topic))
		if n == 0 || !whole {
			continue
		}
		g := groups[c.topic]
		if g == nil {
			g = &group{tail: n, near: -1}
			groups[c.topic] = g
			order = append(order, c.topic)
		}
		g.sites = append(g.sites, c)
		if d := commonDirDepth(c.path, p.path); d > g.near {
			g.near = d
		}
	}
	if len(order) == 0 {
		return nil, "", false
	}
	sort.Strings(order)
	best := order[:0:0]
	how = "the handler is registered for exactly this name"
	if len(order) == 1 {
		best = order
		if order[0] != p.topic {
			how = "the dispatched name is the tail of the name the handler is registered for"
		}
	} else {
		maxTail := 0
		for _, t := range order {
			if groups[t].tail > maxTail {
				maxTail = groups[t].tail
			}
		}
		for _, t := range order {
			if groups[t].tail == maxTail {
				best = append(best, t)
			}
		}
		how = "of the handlers this name could mean, the one registered for the name spelled most like it"
		if len(best) > 1 {
			maxNear := -1
			for _, t := range best {
				if groups[t].near > maxNear {
					maxNear = groups[t].near
				}
			}
			var nearest []string
			for _, t := range best {
				if groups[t].near == maxNear {
					nearest = append(nearest, t)
				}
			}
			best = nearest
			how = fmt.Sprintf("%d handlers are registered for names ending like this one; the one declared nearest the dispatching file", len(order))
		}
		if len(best) != 1 {
			return nil, "", true
		}
	}
	sites := groups[best[0]].sites
	if fanOut || len(sites) == 1 {
		return sites, how, false
	}
	// One handler is expected and several consume the type: the nearest, or
	// none.
	maxNear, at, tie := -1, -1, false
	for i, s := range sites {
		d := commonDirDepth(s.path, p.path)
		switch {
		case d > maxNear:
			maxNear, at, tie = d, i, false
		case d == maxNear:
			tie = true
		}
	}
	if tie || at < 0 {
		return nil, "", true
	}
	return sites[at : at+1], fmt.Sprintf("%d handlers take this type; the one declared nearest the dispatching file", len(sites)), false
}
