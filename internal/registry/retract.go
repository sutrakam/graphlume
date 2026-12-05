package registry

import (
	"context"
	"fmt"
	"strings"
)

// EdgeKey identifies an edge the way the edges table's unique constraint does.
type EdgeKey struct {
	Src, Dst int64
	Kind     string
	File     string
	Line     int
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
	// belong to did not parse, and so left standing with a note (see
	// CarriedDetail).
	Carried int
	// Cleared are edges that carried that note and were proved again.
	Cleared int
}

// carriedMark is what CarriedDetail puts between an edge's detail and the name
// of the package that stopped parsing.
const carriedMark = "; compiler proof carried from the last build that could parse package "

// CarriedDetail is the detail of an edge whose compiler proof was kept, not
// re-proved, because package pkg did not parse in the build that left it
// standing: the base detail the pass writes, then the reason. The tier and
// source of the edge are not touched; only its explanation says so.
func CarriedDetail(base, pkg string) string {
	return base + carriedMark + pkg
}

// CarriedPackage is the package a detail says its proof was carried for, and
// whether it says so.
func CarriedPackage(detail string) (string, bool) {
	i := strings.Index(detail, carriedMark)
	if i < 0 {
		return "", false
	}
	return detail[i+len(carriedMark):], true
}

// detailIs is the SQL test that col holds detail, with or without the note
// CarriedDetail appends; detailArgs are its two placeholders' values.
func detailIs(col string) string { return "(" + col + " = ? OR instr(" + col + ", ?) = 1)" }

func detailArgs(detail string) []any { return []any{detail, detail + carriedMark} }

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

// RetractStaleProtected is RetractStaleIn that leaves standing, with a note,
// an edge protect says the pass could not judge, and that takes the note off
// an edge the pass proved again.
func (r *Registry) RetractStaleProtected(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string), protect Protector) (RetractStats, error) {
	return r.retractStale(ctx, runID, detail, keep, files, touched, protect)
}

func (r *Registry) retractStale(ctx context.Context, runID int64, detail string, keep map[EdgeKey]struct{}, files map[string]struct{}, touched func(file string), protect Protector) (RetractStats, error) {
	var st RetractStats
	args := append([]any{runID}, detailArgs(detail)...)
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.id, e.src_id, e.dst_id, e.kind, e.evidence_file, e.evidence_line, e.prior_confidence,
		       COALESCE(e.detail, ''), COALESCE(df.path, '')
		  FROM edges e
		  LEFT JOIN symbols ds ON ds.id = e.dst_id
		  LEFT JOIN files df ON df.id = ds.file_id
		 WHERE e.index_run_id = ? AND e.source = 'compiler' AND `+detailIs("e.detail"), args...)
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
		_, carried := CarriedPackage(have)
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

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return st, fmt.Errorf("registry: retract: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range clear {
		if _, err := tx.ExecContext(ctx, `UPDATE edges SET detail = ? WHERE id = ?`, detail, id); err != nil {
			return st, fmt.Errorf("registry: clear carried note of edge %d: %w", id, err)
		}
		st.Cleared++
	}
	for _, n := range note {
		if _, err := tx.ExecContext(ctx, `UPDATE edges SET detail = ? WHERE id = ?`, n.detail, n.id); err != nil {
			return st, fmt.Errorf("registry: note carried proof of edge %d: %w", n.id, err)
		}
		st.Carried++
	}
	for _, d := range drop {
		if d.upgraded {
			if _, err := tx.ExecContext(ctx, `
				UPDATE edges SET confidence = prior_confidence, source = prior_source,
				       detail = CASE WHEN prior_detail <> '' THEN prior_detail
				                     ELSE 'restored: the compiler pass no longer proves this edge' END,
				       prior_confidence = '', prior_source = '', prior_detail = ''
				 WHERE id = ?`, d.id); err != nil {
				return st, fmt.Errorf("registry: restore edge %d: %w", d.id, err)
			}
			st.Restored++
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE id = ?`, d.id); err != nil {
			return st, fmt.Errorf("registry: delete edge %d: %w", d.id, err)
		}
		st.Deleted++
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: retract: commit: %w", err)
	}
	return st, nil
}
