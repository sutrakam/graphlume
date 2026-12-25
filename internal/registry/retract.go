package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/store"
)

// EdgeKey identifies an edge the way the edges table's unique constraint does.
type EdgeKey struct {
	Src, Dst int64
	Kind     string
	File     string
	Line     int
}

// ExactEdgeKeys is the identity of every edge of the run stored at exact.
// UpgradeEdges leaves such an edge as it is whatever is offered for it (exact
// is the ceiling, and it replaces only with strictly stronger), so a caller
// that holds the index lock may leave those edges out of what it offers.
func (r *Registry) ExactEdgeKeys(ctx context.Context, runID int64) (map[EdgeKey]struct{}, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.evidence_file, e.evidence_line
		  FROM edges_v e
		 WHERE e.index_run_id = ? AND e.confidence = 'exact'`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: exact edges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[EdgeKey]struct{}{}
	for rows.Next() {
		var k EdgeKey
		if err := rows.Scan(&k.Src, &k.Dst, &k.Kind, &k.File, &k.Line); err != nil {
			return nil, fmt.Errorf("registry: exact edges: scan: %w", err)
		}
		out[k] = struct{}{}
	}
	return out, rows.Err()
}

// RetractStats reports what RetractStale did.
type RetractStats struct {
	// Deleted are edges the compiler pass had written and no longer proves,
	// which no heuristic ever claimed.
	Deleted int
	// Restored are edges the compiler pass had upgraded from a heuristic tier
	// and no longer proves; they go back to the tier and source they had.
	Restored int
	// Carried are edges the pass could not judge, because a package they
	// belong to did not parse, and so left standing lowered to high with a
	// note (see CarriedDetail).
	Carried int
	// Cleared are edges that carried that note and were proved again.
	Cleared int
}

// staleMark is what StaleDetail puts between an edge's detail and the reason
// its compiler proof no longer stands for the code: the edge was proved, then
// code it depends on changed and no compiler has checked it since. Such an
// edge is never stored at exact (LowerEdited, LowerMarked, retractStale): it
// is high, with source compiler, and its detail says why and what proves it
// again.
const staleMark = "; compiler proof predates the edit to "

// reproveHint closes the reason of an edge lowered after an edit.
const reproveHint = "; run graphlume resolve to re-prove"

// StaleDetail is base followed by the reason the proof predates the code:
// what changed, then how to prove it again.
func StaleDetail(base, what string) string { return base + staleMark + what }

// EditedDetail is the detail of a compiler edge lowered because path changed
// after the compiler run that proved it.
func EditedDetail(base, path string) string { return StaleDetail(base, path+reproveHint) }

// CarriedDetail is the detail of an edge whose compiler proof was kept, not
// re-proved, because package pkg did not parse in the build that left it
// standing. The edge is lowered to high; its detail says so and why.
func CarriedDetail(base, pkg string) string {
	return StaleDetail(base, "package "+pkg+", which does not parse"+reproveHint+" once it does")
}

// StaleReason is the reason a detail says its compiler proof predates the code
// ("compiler proof predates the edit to ..."), and whether it says so.
func StaleReason(detail string) (string, bool) {
	i := strings.Index(detail, staleMark)
	if i < 0 {
		return "", false
	}
	return detail[i+2:], true
}

// detailIs is the SQL test that col holds detail, with or without the reason
// StaleDetail appends; detailArgs are its two placeholders' values.
func detailIs(col string) string { return "(" + col + " = ? OR instr(" + col + ", ?) = 1)" }

func detailArgs(detail string) []any { return []any{detail, detail + staleMark} }

// Protector decides whether an edge a compiler pass did not write again may
// still stand: the pass could not judge it. It is given the edge's evidence
// file and the file of its target, and returns the package whose failure to
// parse is the reason.
type Protector func(evidenceFile, dstFile string) (pkg string, protected bool)

// RetractStale withdraws the edges a previous compiler pass wrote under detail
// and the current pass did not write again (keep is the current pass's set).
//
// WHY THIS EXISTS. A compiler pass that re-runs over a repository whose files
// have changed must not leave an exact edge behind that it can no longer
// prove. Replacing a changed file already deletes the edges that touch its
// symbols, but an edge between two UNCHANGED files can go stale too: file A
// calls pkg.M, and an edit elsewhere makes the call resolve to another M. The
// old edge's two endpoints are untouched, so nothing removes it. An exact edge
// that is wrong is worse than a missing one, so every pass settles its own
// previous output.
//
// An edge the pass UPGRADED keeps the heuristic claim it replaced in
// prior_confidence/prior_source; retracting it restores that claim instead of
// deleting a relationship the heuristic resolver had found.
func (r *Registry) RetractStale(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}) (RetractStats, error) {
	return r.RetractStaleNoting(ctx, runID, detail, keep, nil)
}

// RetractStaleNoting is RetractStale, calling touched with the evidence file
// of every edge it deletes or restores (once per edge, so a file may come more
// than once). An import that settles references only where it wrote uses it.
func (r *Registry) RetractStaleNoting(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, touched func(file string)) (RetractStats, error) {
	return r.retractStale(ctx, runID, detail, keep, nil, touched, nil)
}

// RetractStaleIn is RetractStaleNoting limited to edges whose evidence is in
// one of files: what a compiler pass over those files alone can speak for.
// A nil files means every file.
func (r *Registry) RetractStaleIn(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string)) (RetractStats, error) {
	return r.retractStale(ctx, runID, detail, keep, files, touched, nil)
}

// RetractStaleProtected is RetractStaleIn that leaves standing, lowered to
// high with a note, an edge protect says the pass could not judge, and that
// takes the note off an edge the pass proved again.
func (r *Registry) RetractStaleProtected(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string), protect Protector) (RetractStats, error) {
	return r.retractStale(ctx, runID, detail, keep, files, touched, protect)
}

// restoreHeuristicSite puts back the rest of the heuristic claim an edge had
// before a compiler pass upgraded it, once its tier and source are restored:
//
//   - its evidence column. The upgrade moved it to the compiler's column (the
//     member name rather than the start of the call), and no prior column is
//     kept; the resolver places an edge at the reference it bound, so the
//     column is that reference's start.
//   - the references the compiler had marked as its own at the edge's site
//     (MarkCompilerResolutions), when no other compiler edge there still
//     proves them: they go back to the resolution they had and to the
//     resolver's source.
//
// Without it an incremental pass that withdraws a proof (an import that no
// longer type-checks) left an edge and references that a full index of the
// same tree does not have.
//
// `+r.resolved_symbol_id`: the references are found by their line, a few, and
// not through the index of a symbol's references, which may be thousands.
func restoreHeuristicSite(ctx context.Context, tx *sql.Tx, edgeID int64) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE edges
		   SET evidence_col = COALESCE((
		           SELECT MIN(r.start_col) FROM symbol_references r
		            WHERE r.index_run_id = edges.index_run_id AND r.file_id = edges.evidence_file_id
		              AND r.start_line = edges.evidence_line AND +r.resolved_symbol_id = edges.dst_id), evidence_col)
		 WHERE id = ?`, edgeID); err != nil {
		return fmt.Errorf("registry: restore the column of edge %d: %w", edgeID, err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET resolution = CASE WHEN prior_resolution <> '' THEN prior_resolution ELSE resolution END,
		       resolution_source = '', prior_resolution = ''
		 WHERE resolution_source = 'compiler'
		   AND id IN (
		       SELECT r.id FROM edges e
		         JOIN symbol_references r
		           ON r.index_run_id = e.index_run_id AND r.file_id = e.evidence_file_id
		          AND r.start_line = e.evidence_line AND +r.resolved_symbol_id = e.dst_id
		        WHERE e.id = ?1)
		   AND NOT EXISTS (
		       SELECT 1 FROM edges c
		        WHERE c.index_run_id = symbol_references.index_run_id AND c.source_id = 1
		          AND c.evidence_file_id = symbol_references.file_id
		          AND c.evidence_line = symbol_references.start_line
		          AND c.dst_id = symbol_references.resolved_symbol_id)`, edgeID); err != nil {
		return fmt.Errorf("registry: restore the references of edge %d: %w", edgeID, err)
	}
	return nil
}

// retractBatch is how many edge ids one DELETE names.
const retractBatch = 500

// retractCandidatesSQL lists the compiler edges of a run under one detail. A
// scoped query keeps the edges whose evidence file is in the retract_scope temp
// table, and those carrying a note (which a kept edge outside the scope still
// has cleared); its extra placeholder is staleMark. The run's compiler edges
// are read from idx_edges_compiler, not found among all its edges.
func retractCandidatesSQL(scoped bool) string {
	q := `
		SELECT e.id, e.src_id, e.dst_id, e.kind, e.evidence_file, e.evidence_line, e.prior_confidence,
		       COALESCE(e.detail, ''), COALESCE(df.path, '')
		  FROM edges_v e
		  LEFT JOIN symbols ds ON ds.id = e.dst_id
		  LEFT JOIN files df ON df.id = ds.file_id
		 WHERE e.id IN (SELECT id FROM edges
		                 WHERE index_run_id = ? AND source_id = 1)
		   AND ` + detailIs("e.detail")
	if scoped {
		q += ` AND (e.evidence_file IN (SELECT path FROM temp.retract_scope) OR instr(COALESCE(e.detail, ''), ?) > 0)`
	}
	return q
}

// loadRetractScope puts files into the retract_scope temp table of tx's connection.
func loadRetractScope(ctx context.Context, tx *sql.Tx, files map[string]struct{}) error {
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS retract_scope (path TEXT PRIMARY KEY) WITHOUT ROWID`); err != nil {
		return fmt.Errorf("registry: retract: scope: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.retract_scope`); err != nil {
		return fmt.Errorf("registry: retract: scope: %w", err)
	}
	ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO temp.retract_scope (path) VALUES (?)`)
	if err != nil {
		return fmt.Errorf("registry: retract: scope: %w", err)
	}
	defer func() { _ = ins.Close() }()
	for f := range files {
		if _, err := ins.ExecContext(ctx, f); err != nil {
			return fmt.Errorf("registry: retract: scope: %w", err)
		}
	}
	return nil
}

// chunkIDs splits ids into slices of at most n.
func chunkIDs(ids []int64, n int) [][]int64 {
	var out [][]int64
	for len(ids) > n {
		out = append(out, ids[:n])
		ids = ids[n:]
	}
	if len(ids) > 0 {
		out = append(out, ids)
	}
	return out
}

func (r *Registry) retractStale(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string), protect Protector) (RetractStats, error) {
	var st RetractStats
	// One write transaction holds the scope temp table (it belongs to one
	// connection), the read and the writes.
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return st, fmt.Errorf("registry: retract: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	args := append([]any{runID}, detailArgs(detail)...)
	if files != nil {
		if err := loadRetractScope(ctx, tx, files); err != nil {
			return st, err
		}
		args = append(args, staleMark)
	}
	rows, err := tx.QueryContext(ctx, retractCandidatesSQL(files != nil), args...)
	if err != nil {
		return st, fmt.Errorf("registry: list compiler edges: %w", err)
	}
	type stale struct {
		id       int64
		upgraded bool
	}
	var drop []stale
	var clear []int64
	type noted struct {
		id     int64
		detail string
	}
	var note []noted
	for rows.Next() {
		var (
			id, src, dst int64
			line         int
			kind, file   string
			prior        string
			have, dstF   string
		)
		if err := rows.Scan(&id, &src, &dst, &kind, &file, &line, &prior, &have, &dstF); err != nil {
			_ = rows.Close()
			return st, fmt.Errorf("registry: list compiler edges: scan: %w", err)
		}
		_, carried := StaleReason(have)
		if _, ok := keep[EdgeKey{Src: src, Dst: dst, Kind: kind, File: file, Line: line}]; ok {
			if carried {
				clear = append(clear, id)
			}
			continue
		}
		if files != nil {
			if _, ok := files[file]; !ok {
				continue
			}
		}
		if protect != nil {
			if pkg, ok := protect(file, dstF); ok {
				if want := CarriedDetail(detail, pkg); want != have {
					note = append(note, noted{id: id, detail: want})
				}
				continue
			}
		}
		drop = append(drop, stale{id: id, upgraded: prior != ""})
		if touched != nil {
			touched(file)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return st, err
	}
	_ = rows.Close()
	if len(drop) == 0 && len(clear) == 0 && len(note) == 0 {
		return st, nil
	}

	// Clearing takes the note off and leaves the tier the pass wrote: an edge
	// it proved at exact was raised by its UpgradeEdges already (which wrote
	// the plain detail too), so one still noted here was written no stronger.
	setDetail, err := tx.PrepareContext(ctx, `UPDATE edges SET detail = ? WHERE id = ?`)
	if err != nil {
		return st, fmt.Errorf("registry: retract: prepare: %w", err)
	}
	defer func() { _ = setDetail.Close() }()
	// A noted edge is never exact: the pass could not prove it.
	setNote, err := tx.PrepareContext(ctx, `
		UPDATE edges SET detail = ?, confidence = CASE WHEN confidence = 'exact' THEN 'high' ELSE confidence END
		 WHERE id = ?`)
	if err != nil {
		return st, fmt.Errorf("registry: retract: prepare: %w", err)
	}
	defer func() { _ = setNote.Close() }()
	for _, id := range clear {
		if _, err := setDetail.ExecContext(ctx, detail, id); err != nil {
			return st, fmt.Errorf("registry: clear carried note of edge %d: %w", id, err)
		}
		st.Cleared++
	}
	for _, n := range note {
		if _, err := setNote.ExecContext(ctx, n.detail, n.id); err != nil {
			return st, fmt.Errorf("registry: note carried proof of edge %d: %w", n.id, err)
		}
		st.Carried++
	}
	var restore *sql.Stmt
	var del []int64
	for _, d := range drop {
		if !d.upgraded {
			del = append(del, d.id)
			continue
		}
		if restore == nil {
			//nolint:gosec // G202: SourceID is a constant expression over a column name; values are bound
			if restore, err = tx.PrepareContext(ctx, `
				UPDATE edges SET confidence = prior_confidence, source_id = `+store.SourceID("prior_source")+`,
				       detail = CASE WHEN prior_detail <> '' THEN prior_detail
				                     ELSE 'restored: the compiler pass no longer proves this edge' END,
				       prior_confidence = '', prior_source = '', prior_detail = ''
				 WHERE id = ?`); err != nil {
				return st, fmt.Errorf("registry: retract: prepare: %w", err)
			}
			defer func() { _ = restore.Close() }()
		}
		if _, err := restore.ExecContext(ctx, d.id); err != nil {
			return st, fmt.Errorf("registry: restore edge %d: %w", d.id, err)
		}
		if err := restoreHeuristicSite(ctx, tx, d.id); err != nil {
			return st, err
		}
		st.Restored++
	}
	for _, batch := range chunkIDs(del, retractBatch) {
		ph := make([]string, len(batch))
		ids := make([]any, len(batch))
		for i, id := range batch {
			ph[i], ids[i] = "?", id
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE id IN (`+strings.Join(ph, ",")+`)`, ids...); err != nil { //nolint:gosec // G202: only ? placeholders are joined; the ids are bound
			return st, fmt.Errorf("registry: delete %d edges: %w", len(batch), err)
		}
		st.Deleted += len(batch)
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: retract: commit: %w", err)
	}
	return st, nil
}
