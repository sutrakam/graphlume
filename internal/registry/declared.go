package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// DeclaredStale is a declared link that wrote no edge, and why.
type DeclaredStale struct {
	Link declared.Link
	Why  string
}

// DeclaredDispute is a disputed pair and how many edges it hid.
type DeclaredDispute struct {
	From, To, Reason string
	Hidden           int
}

// DeclaredStats reports one declared-edge pass.
type DeclaredStats struct {
	Linked    int
	Stale     []DeclaredStale
	Disputed  []DeclaredDispute
	Conflicts []string
}

// DisputedNote is the line an answer carries when edges were hidden by a
// dispute, so a hidden edge is never silently absent. Empty when none were.
func (s DeclaredStats) DisputedNote() string {
	var parts []string
	for _, d := range s.Disputed {
		parts = append(parts, fmt.Sprintf("%s -> %s (%s)", d.From, d.To, d.Reason))
	}
	if len(parts) == 0 {
		return ""
	}
	return "disputed, hidden from answers: " + strings.Join(parts, "; ")
}

// Notes is every line an answer should carry about the declared links: the
// disputed pairs hidden from it, each stale link, and each declared edge that
// disagrees with an indexed one. Empty when there is nothing to say.
func (s DeclaredStats) Notes() []string {
	var out []string
	if n := s.DisputedNote(); n != "" {
		out = append(out, n)
	}
	for _, st := range s.Stale {
		out = append(out, fmt.Sprintf("stale declared link %s -> %s (%s): %s", st.Link.From, st.Link.To, st.Link.Kind, st.Why))
	}
	for _, c := range s.Conflicts {
		out = append(out, "declared edge conflict: "+c)
	}
	return out
}

// DeclaredNotes reads the notes for links.yml against the run without writing
// anything, so an answer can carry them long after the pass that bound the
// edges. A dispute counts only while both its ends are still indexed.
func (r *Registry) DeclaredNotes(ctx context.Context, runID int64, f declared.File) ([]string, error) {
	var st DeclaredStats
	for _, d := range f.Disputed {
		from, to, err := r.declaredEnds(ctx, runID, d.From, d.To)
		if err != nil {
			return nil, err
		}
		if from != 0 && to != 0 {
			st.Disputed = append(st.Disputed, DeclaredDispute{From: d.From, To: d.To, Reason: d.Reason})
		}
	}
	for _, l := range f.Links {
		from, to, err := r.declaredEnds(ctx, runID, l.From, l.To)
		if err != nil {
			return nil, err
		}
		switch {
		case from == 0:
			st.Stale = append(st.Stale, DeclaredStale{Link: l, Why: fmt.Sprintf("no symbol %s in the index", l.From)})
		case to == 0:
			st.Stale = append(st.Stale, DeclaredStale{Link: l, Why: fmt.Sprintf("no symbol %s in the index", l.To)})
		default:
			others, err := r.otherKindsBetween(ctx, runID, from, to, l.Kind)
			if err != nil {
				return nil, err
			}
			for _, k := range others {
				st.Conflicts = append(st.Conflicts, fmt.Sprintf("declared %s %s -> %s conflicts with an indexed %s edge", l.Kind, l.From, l.To, k))
			}
		}
	}
	return st.Notes(), nil
}

// BindDeclaredEdges turns .graphlume/links.yml into edges of the run.
//
// It rebuilds every declared edge on each pass, so an entry removed from the
// file, or whose endpoint no longer exists, leaves nothing behind: the second
// is reported as stale rather than failing the run. A declared edge is stored
// with source=declared at high confidence and "declared" in its detail; it is
// never exact, because no compiler proved it. A dispute deletes every edge
// from its From to its To, whatever made it, and keeps the pair for the note.
func (r *Registry) BindDeclaredEdges(ctx context.Context, runID int64, f declared.File) (DeclaredStats, error) {
	var st DeclaredStats

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return st, fmt.Errorf("registry: declared edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM edges WHERE index_run_id = ?
		   AND source_id IN (SELECT id FROM edge_sources WHERE name = ?)`,
		runID, string(model.SourceDeclared)); err != nil {
		return st, fmt.Errorf("registry: declared edges: clear: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: declared edges: commit: %w", err)
	}

	disputed := map[[2]int64]bool{}
	for _, d := range f.Disputed {
		from, to, err := r.declaredEnds(ctx, runID, d.From, d.To)
		if err != nil {
			return st, err
		}
		if from == 0 || to == 0 {
			continue // an endpoint is gone; nothing to hide
		}
		disputed[[2]int64{from, to}] = true
		n, err := r.hideEdgesBetween(ctx, runID, from, to)
		if err != nil {
			return st, err
		}
		st.Disputed = append(st.Disputed, DeclaredDispute{From: d.From, To: d.To, Reason: d.Reason, Hidden: n})
	}

	var edges []model.Edge
	for _, l := range f.Links {
		from, to, err := r.declaredEnds(ctx, runID, l.From, l.To)
		if err != nil {
			return st, err
		}
		switch {
		case from == 0:
			st.Stale = append(st.Stale, DeclaredStale{Link: l, Why: fmt.Sprintf("no symbol %s in the index", l.From)})
			continue
		case to == 0:
			st.Stale = append(st.Stale, DeclaredStale{Link: l, Why: fmt.Sprintf("no symbol %s in the index", l.To)})
			continue
		case disputed[[2]int64{from, to}]:
			continue
		}
		others, err := r.otherKindsBetween(ctx, runID, from, to, l.Kind)
		if err != nil {
			return st, err
		}
		for _, k := range others {
			st.Conflicts = append(st.Conflicts, fmt.Sprintf("declared %s %s -> %s conflicts with an indexed %s edge", l.Kind, l.From, l.To, k))
		}
		edges = append(edges, model.Edge{
			SrcID: from, DstID: to, Kind: model.EdgeKind(l.Kind),
			Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{
				FilePath: declared.Path,
				Source:   model.SourceDeclared,
				Detail:   "declared: " + l.Reason,
			},
		})
	}
	n, err := r.AddResolvedEdges(ctx, runID, edges)
	if err != nil {
		return st, err
	}
	st.Linked = n
	return st, nil
}

// declaredEnds resolves both endpoints; 0 means the endpoint is not in the
// index (or a bare name matches more than one symbol, which is no endpoint).
func (r *Registry) declaredEnds(ctx context.Context, runID int64, from, to string) (int64, int64, error) {
	a, err := r.declaredEnd(ctx, runID, from)
	if err != nil {
		return 0, 0, err
	}
	b, err := r.declaredEnd(ctx, runID, to)
	return a, b, err
}

func (r *Registry) declaredEnd(ctx context.Context, runID int64, name string) (int64, error) {
	if c, n, err := r.SymbolCandidatesByFQN(ctx, runID, name, 2); err != nil {
		return 0, err
	} else if n == 1 && len(c) == 1 {
		return c[0].ID, nil
	}
	if c, n, err := r.SymbolCandidates(ctx, runID, name, 2); err != nil {
		return 0, err
	} else if n == 1 && len(c) == 1 {
		return c[0].ID, nil
	}
	return 0, nil
}

func (r *Registry) hideEdgesBetween(ctx context.Context, runID, from, to int64) (int, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: dispute: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE index_run_id = ? AND src_id = ? AND dst_id = ?`, runID, from, to)
	if err != nil {
		return 0, fmt.Errorf("registry: dispute: %w", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: dispute: commit: %w", err)
	}
	return int(n), nil
}

func (r *Registry) otherKindsBetween(ctx context.Context, runID, from, to int64, kind string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT kind FROM edges_v
		 WHERE index_run_id = ? AND src_id = ? AND dst_id = ? AND kind <> ? AND source <> ?
		 ORDER BY kind`, runID, from, to, kind, string(model.SourceDeclared))
	if err != nil {
		return nil, fmt.Errorf("registry: declared conflicts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
