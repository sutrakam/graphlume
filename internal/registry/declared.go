package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// DeclaredLink is one relationship a person declared. internal/declared reads
// them from .graphlume/links.yml; the caller hands them in, so the registry
// never depends on the file's reader (tests/architecture:
// TestRepositoryAdapterDoesNotDependUpward).
type DeclaredLink struct {
	From, To, Kind, Reason string
}

// DeclaredPair is one disputed pair: every edge from From to To is hidden.
type DeclaredPair struct {
	From, To, Reason string
}

// Declared is what the caller read from the declared-links file.
type Declared struct {
	// Path is the file's path relative to the repository root, recorded as
	// each declared edge's evidence.
	Path     string
	Links    []DeclaredLink
	Disputed []DeclaredPair
	// Invalid names each entry of the file that was left out, and why.
	Invalid []string
}

// DeclaredStale is a declared link that wrote no edge, and why.
type DeclaredStale struct {
	Link DeclaredLink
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
	// Invalid are the file's entries that were not applied (Declared's
	// Invalid), each with why.
	Invalid []string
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
	for _, v := range s.Invalid {
		out = append(out, "declared entry not applied: "+v)
	}
	return out
}

// DeclaredNotes reads the notes for links.yml against the run without writing
// anything, so an answer can carry them long after the pass that bound the
// edges. A dispute counts only while both its ends are still indexed.
func (r *Registry) DeclaredNotes(ctx context.Context, runID int64, f Declared) ([]string, error) {
	st := DeclaredStats{Invalid: f.Invalid}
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
// never exact, because no compiler proved it.
//
// A dispute hides every edge from its From to its To, whatever made it, and
// keeps the pair for the note. Hiding is reversible: each hidden row is set
// aside in edge_withdrawals, claim for claim, and every pass first puts back
// what the previous pass set aside. Taking a dispute out of links.yml
// therefore brings its edges back on the next pass, incremental or full,
// without re-resolving the files they came from. The whole pass is one
// transaction, so a failure part-way leaves the run as it was.
func (r *Registry) BindDeclaredEdges(ctx context.Context, runID int64, f Declared) (DeclaredStats, error) {
	st := DeclaredStats{Invalid: f.Invalid}

	// Endpoints first: they read symbols, which this pass never writes.
	type pair struct {
		from, to int64
		d        DeclaredPair
	}
	var disputes []pair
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
		disputes = append(disputes, pair{from, to, d})
	}
	type link struct {
		from, to int64
		l        DeclaredLink
	}
	var links []link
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
		links = append(links, link{from, to, l})
	}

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
	if err := restoreDisputedTx(ctx, tx, runID); err != nil {
		return st, err
	}
	for _, p := range disputes {
		n, err := hideEdgesBetweenTx(ctx, tx, runID, p.from, p.to)
		if err != nil {
			return st, err
		}
		st.Disputed = append(st.Disputed, DeclaredDispute{From: p.d.From, To: p.d.To, Reason: p.d.Reason, Hidden: n})
	}

	var edges []model.Edge
	for _, k := range links {
		others, err := otherKindsBetweenQ(ctx, tx, runID, k.from, k.to, k.l.Kind)
		if err != nil {
			return st, err
		}
		for _, o := range others {
			st.Conflicts = append(st.Conflicts, fmt.Sprintf("declared %s %s -> %s conflicts with an indexed %s edge", k.l.Kind, k.l.From, k.l.To, o))
		}
		edges = append(edges, model.Edge{
			SrcID: k.from, DstID: k.to, Kind: model.EdgeKind(k.l.Kind),
			Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{
				FilePath: f.Path,
				Source:   model.SourceDeclared,
				Detail:   "declared: " + k.l.Reason,
			},
		})
	}
	for i := range edges {
		e := edges[i]
		e.IndexRunID = runID
		if err := e.Validate(); err != nil {
			return st, fmt.Errorf("registry: refusing invalid edge: %w", err)
		}
	}
	n, err := addResolvedEdgesTx(ctx, tx, runID, edges)
	if err != nil {
		return st, err
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: declared edges: commit: %w", err)
	}
	st.Linked = n
	return st, nil
}

// withdrawnDisputed marks an edge_withdrawals row that a links.yml dispute
// set aside. Such a row is not a resolver mistake: precision and accuracy
// leave it out, and the next declared pass puts it back. The rest of the
// reason after the prefix is the part of the row edge_withdrawals has no
// column for, as JSON, so the edge comes back exactly as it was.
const withdrawnDisputed = "declared-disputed"

// disputedRest is the part of a hidden edge that edge_withdrawals has no
// column for.
type disputedRest struct {
	Col             int    `json:"col"`
	Detail          string `json:"detail,omitempty"`
	PriorConfidence string `json:"prior_confidence,omitempty"`
	PriorSource     string `json:"prior_source,omitempty"`
	PriorDetail     string `json:"prior_detail,omitempty"`
}

func hideEdgesBetweenTx(ctx context.Context, tx *sql.Tx, runID, from, to int64) (int, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, evidence_file, evidence_line, evidence_col, kind, confidence, source,
		       COALESCE(detail, ''), prior_confidence, prior_source, prior_detail
		  FROM edges_v WHERE index_run_id = ? AND src_id = ? AND dst_id = ?`, runID, from, to)
	if err != nil {
		return 0, fmt.Errorf("registry: dispute: %w", err)
	}
	type hidden struct {
		id               int64
		file, kind, conf string
		source, reason   string
		line             int
	}
	var hs []hidden
	for rows.Next() {
		var h hidden
		var rest disputedRest
		if err := rows.Scan(&h.id, &h.file, &h.line, &rest.Col, &h.kind, &h.conf, &h.source,
			&rest.Detail, &rest.PriorConfidence, &rest.PriorSource, &rest.PriorDetail); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("registry: dispute: scan: %w", err)
		}
		b, err := json.Marshal(rest)
		if err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("registry: dispute: %w", err)
		}
		h.reason = withdrawnDisputed + " " + string(b)
		hs = append(hs, h)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("registry: dispute: %w", err)
	}
	n := 0
	for _, h := range hs {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO edge_withdrawals(index_run_id, evidence_file, evidence_line, src_id, dst_id, kind,
			                                       confidence, source, reason, withdrawn_unix)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
			runID, h.file, h.line, from, to, h.kind, h.conf, h.source, h.reason); err != nil {
			return n, fmt.Errorf("registry: dispute: set aside: %w", err)
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE id = ?`, h.id)
		if err != nil {
			return n, fmt.Errorf("registry: dispute: %w", err)
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	return n, nil
}

// restoreDisputedTx puts back every edge a previous pass's disputes set
// aside, and forgets the record. The current disputes then hide them again.
func restoreDisputedTx(ctx context.Context, tx *sql.Tx, runID int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT evidence_file, evidence_line, src_id, dst_id, kind, confidence, source, reason
		  FROM edge_withdrawals WHERE index_run_id = ? AND reason LIKE ?`, runID, withdrawnDisputed+"%")
	if err != nil {
		return fmt.Errorf("registry: dispute: restore: %w", err)
	}
	type row struct {
		file, kind, conf, source, reason string
		line                             int
		src, dst                         int64
	}
	var rs []row
	for rows.Next() {
		var w row
		if err := rows.Scan(&w.file, &w.line, &w.src, &w.dst, &w.kind, &w.conf, &w.source, &w.reason); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: dispute: restore: scan: %w", err)
		}
		rs = append(rs, w)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("registry: dispute: restore: %w", err)
	}
	for _, w := range rs {
		var rest disputedRest
		if j := strings.TrimSpace(strings.TrimPrefix(w.reason, withdrawnDisputed)); j != "" {
			_ = json.Unmarshal([]byte(j), &rest) // a malformed tail restores the columns edge_withdrawals kept
		}
		var detail any
		if rest.Detail != "" {
			detail = rest.Detail
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO edges_v(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line,
			                    evidence_col, source, detail, prior_confidence, prior_source, prior_detail)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			runID, w.src, w.dst, w.kind, w.conf, w.file, w.line, rest.Col, w.source, detail,
			rest.PriorConfidence, rest.PriorSource, rest.PriorDetail); err != nil {
			return fmt.Errorf("registry: dispute: restore: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edge_withdrawals WHERE index_run_id = ? AND reason LIKE ?`,
		runID, withdrawnDisputed+"%"); err != nil {
		return fmt.Errorf("registry: dispute: restore: %w", err)
	}
	return nil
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

func (r *Registry) otherKindsBetween(ctx context.Context, runID, from, to int64, kind string) ([]string, error) {
	return otherKindsBetweenQ(ctx, r.db, runID, from, to, kind)
}

func otherKindsBetweenQ(ctx context.Context, q querier, runID, from, to int64, kind string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `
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
