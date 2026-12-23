package registry

import (
	"context"
	"fmt"
	"slices"
)

// The lookups in this file answer, for each of many keys at once, what the
// single-key lookups beside them answer for one: a caller that used to ask
// once per name (pipeline's scoped selection, three or four indexed queries
// for every name a change defines) asks once per chunk of names instead, and
// reads each key's answer out of the map.

// FilesReferencingEachName is FilesReferencingNames for each name separately:
// name → the files holding a reference written with it, in ascending id
// order. A name no reference is written with is absent.
func (r *Registry) FilesReferencingEachName(ctx context.Context, runID int64, names []string) (map[string][]int64, error) {
	// Repeats only are dropped: unlike a segment, "" is a name the
	// single-name lookup would be asked about.
	seen := make(map[string]struct{}, len(names))
	uniq := make([]string, 0, len(names))
	for _, n := range names {
		if _, ok := seen[n]; !ok {
			seen[n] = struct{}{}
			uniq = append(uniq, n)
		}
	}
	return r.chunkedKeyedIDs(ctx, uniq, func(n int) string {
		return `SELECT DISTINCT name, file_id FROM symbol_references
		         WHERE index_run_id = ? AND name IN (` + placeholders(n) + `)`
	}, runID)
}

// ReceiversWithEachSegment is ReceiversWithSegments for each segment
// separately: segment → the receivers holding it, sorted. The same
// over-approximation, and the same rule about write transactions.
func (r *Registry) ReceiversWithEachSegment(ctx context.Context, runID int64, segs []string) (map[string][]string, error) {
	segs = dedupSegments(segs)
	out := map[string][]string{}
	if len(segs) == 0 {
		return out, nil
	}
	if err := r.ensureSegmentIndex(ctx, runID); err != nil {
		return nil, err
	}
	for start := 0; start < len(segs); start += idChunk {
		chunk := segs[start:min(start+idChunk, len(segs))]
		args := append([]any{runID}, toAny(chunk)...)
		if err := func() error {
			rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT segment, receiver FROM receiver_segments
				WHERE index_run_id = ? AND segment IN (`+placeholders(len(chunk))+`)`, args...)
			if err != nil {
				return fmt.Errorf("registry: receivers with each segment: %w", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var seg, recv string
				if err := rows.Scan(&seg, &recv); err != nil {
					return err
				}
				out[seg] = append(out[seg], recv)
			}
			return rows.Err()
		}(); err != nil {
			return nil, err
		}
	}
	for _, v := range out {
		slices.Sort(v)
	}
	return out, nil
}

// FilesWithEachReceiver is FilesWithReceivers for each receiver separately:
// receiver → the files holding a reference written on it, in ascending id
// order.
func (r *Registry) FilesWithEachReceiver(ctx context.Context, runID int64, receivers []string) (map[string][]int64, error) {
	return r.chunkedKeyedIDs(ctx, dedupSegments(receivers), func(n int) string {
		return `SELECT DISTINCT receiver, file_id FROM symbol_references INDEXED BY idx_refs_run_receiver
		         WHERE index_run_id = ? AND receiver <> '' AND receiver IN (` + placeholders(n) + `)`
	}, runID)
}

// chunkedKeyedIDs runs a (key, file id) query over values in chunks of
// idChunk and groups the ids by key, each group sorted and without repeats.
func (r *Registry) chunkedKeyedIDs(ctx context.Context, values []string, query func(n int) string, lead ...any) (map[string][]int64, error) {
	out := map[string][]int64{}
	for start := 0; start < len(values); start += idChunk {
		chunk := values[start:min(start+idChunk, len(values))]
		args := append(append([]any(nil), lead...), toAny(chunk)...)
		if err := func() error {
			rows, err := r.db.QueryContext(ctx, query(len(chunk)), args...)
			if err != nil {
				return fmt.Errorf("registry: file ids by key: %w", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var key string
				var id int64
				if err := rows.Scan(&key, &id); err != nil {
					return err
				}
				out[key] = append(out[key], id)
			}
			return rows.Err()
		}(); err != nil {
			return nil, err
		}
	}
	for k, v := range out {
		slices.Sort(v)
		out[k] = slices.Compact(v)
	}
	return out, nil
}
