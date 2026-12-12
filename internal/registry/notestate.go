package registry

import (
	"context"
	"fmt"
)

// The state of a note about a symbol (an agent note or a model-written one)
// against the run it is read from. Each note keeps the symbol's stable key and
// the digest of its content when the note was written or last confirmed; the
// state is computed on every read from those and the run, so a note is never
// shown as current once its symbol changed, even before an index pass ran.
const (
	// NoteCurrent: the symbol is as it was when the note was written.
	NoteCurrent = "current"
	// NoteStale: the symbol's content changed since the note was written.
	NoteStale = "stale"
	// NoteOrphaned: the run holds no symbol under the note's key (deleted,
	// renamed or moved).
	NoteOrphaned = "orphaned"
	// NoteUnverified: the note has no digest (written before notes kept one),
	// so it is neither stale nor current until it is confirmed.
	NoteUnverified = "unverified"
)

// NoteOrphanRetention is how long, in seconds, an index pass keeps a note
// whose symbol it keeps not finding, before deleting it: 30 days.
const NoteOrphanRetention = 30 * 24 * 60 * 60

// noteState is the state of a note with the stored digest against the
// symbol's current digest, present false when the run has no such symbol.
func noteState(stored, current string, present bool) string {
	switch {
	case !present:
		return NoteOrphaned
	case stored == "":
		return NoteUnverified
	case stored == current:
		return NoteCurrent
	}
	return NoteStale
}

// NoteStateMarker is the short marker an answer puts before a note's text in
// the given state, naming the symbol; "" for a current note.
func NoteStateMarker(state, name string) string {
	switch state {
	case NoteStale:
		return "[STALE: " + name + " changed since this note was written; check it against the code, then confirm it with the note action, kind 'confirm']"
	case NoteOrphaned:
		return "[ORPHANED: " + name + " is no longer in the index]"
	case NoteUnverified:
		return "[UNVERIFIED: written before notes recorded " + name + "'s content; check it, then confirm it with the note action, kind 'confirm']"
	}
	return ""
}

// fileKeyRange bounds the stable keys of the symbols in path: every key is
// path, the separator, then the descriptor chain.
func fileKeyRange(path string) (lo, hi string) {
	return path + stableKeySep, path + string(rune(stableKeySep[0]+1))
}

type keyDigest struct {
	digest  string
	present bool
}

func (r *Registry) cachedNoteDigest(ctx context.Context, runID int64, key string, cache map[string]*keyDigest) (*keyDigest, error) {
	if d, ok := cache[key]; ok {
		return d, nil
	}
	digest, present, err := r.currentNoteDigest(ctx, runID, key)
	if err != nil {
		return nil, err
	}
	d := &keyDigest{digest: digest, present: present}
	cache[key] = d
	return d, nil
}

// NoteIdentity returns a symbol's stable key and the digest a note written
// about it today carries.
func (r *Registry) NoteIdentity(ctx context.Context, runID, symbolID int64) (key, digest string, err error) {
	return r.symbolNoteIdentity(ctx, runID, symbolID)
}

// ConfirmNotes re-anchors every note about a symbol of a run, agent and
// model-written, to the symbol as the run holds it: a stale or unverified
// note becomes current. It returns how many notes it changed.
func (r *Registry) ConfirmNotes(ctx context.Context, runID, symbolID int64) (int, error) {
	key, digest, err := r.symbolNoteIdentity(ctx, runID, symbolID)
	if err != nil {
		return 0, err
	}
	if key == "" {
		return 0, nil
	}
	now := r.now()
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: confirm notes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	changed := 0
	for _, table := range []string{"agent_notes", "llm_notes"} {
		res, err := tx.ExecContext(ctx, `UPDATE `+table+` SET digest = ?, confirmed_at = ?, orphaned_at = NULL WHERE symbol_key = ? AND digest <> ?`, digest, now, key, digest) //nolint:gosec // G202: table ranges over the two constant table names, never input
		if err != nil {
			return 0, fmt.Errorf("registry: confirm notes: %w", err)
		}
		n, _ := res.RowsAffected()
		changed += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: confirm notes: commit: %w", err)
	}
	return changed, nil
}

// NoteReconcile is what one index pass found among the stored notes.
type NoteReconcile struct {
	// Stale counts notes whose symbol changed since they were written; they
	// are kept and shown as stale.
	Stale int `json:"stale"`
	// Orphaned counts notes whose symbol the run no longer holds; they are
	// kept for NoteOrphanRetention and shown as orphaned.
	Orphaned int `json:"orphaned"`
	// Deleted counts notes deleted for being orphaned past the retention.
	Deleted int `json:"deleted"`
}

// ReconcileNotes compares every stored note, agent and model-written, with
// the run after an index pass. It deletes nothing that still has a symbol: a
// changed symbol's notes stay, read as stale. A note whose symbol is gone is
// stamped orphaned at the first pass that misses it, unstamped if a later pass
// finds it again, and deleted once it has been orphaned for longer than
// NoteOrphanRetention.
func (r *Registry) ReconcileNotes(ctx context.Context, runID int64) (NoteReconcile, error) {
	var rec NoteReconcile
	type pair struct {
		key, digest string
		n           int
	}
	var all []pair
	for _, table := range []string{"agent_notes", "llm_notes"} {
		rows, err := r.db.QueryContext(ctx, `SELECT symbol_key, digest, count(*) FROM `+table+` GROUP BY 1, 2 ORDER BY 1, 2`) //nolint:gosec // G202: table ranges over the two constant table names, never input
		if err != nil {
			return rec, fmt.Errorf("registry: read %s: %w", table, err)
		}
		for rows.Next() {
			var p pair
			if err := rows.Scan(&p.key, &p.digest, &p.n); err != nil {
				_ = rows.Close()
				return rec, fmt.Errorf("registry: read %s: %w", table, err)
			}
			all = append(all, p)
		}
		if err := rows.Close(); err != nil {
			return rec, err
		}
	}
	cache := map[string]*keyDigest{}
	var gone, back []string
	seen := map[string]bool{}
	for _, p := range all {
		d, err := r.cachedNoteDigest(ctx, runID, p.key, cache)
		if err != nil {
			return rec, err
		}
		if noteState(p.digest, d.digest, d.present) == NoteStale {
			rec.Stale += p.n
		}
		if seen[p.key] {
			continue
		}
		seen[p.key] = true
		if d.present {
			back = append(back, p.key)
		} else {
			gone = append(gone, p.key)
		}
	}
	now := r.now()
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return rec, fmt.Errorf("registry: reconcile notes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"agent_notes", "llm_notes"} {
		for _, key := range back {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET orphaned_at = NULL WHERE symbol_key = ? AND orphaned_at IS NOT NULL`, key); err != nil { //nolint:gosec // G202: table ranges over the two constant table names, never input
				return rec, fmt.Errorf("registry: reconcile notes: %w", err)
			}
		}
		for _, key := range gone {
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET orphaned_at = ? WHERE symbol_key = ? AND orphaned_at IS NULL`, now, key); err != nil { //nolint:gosec // G202: table ranges over the two constant table names, never input
				return rec, fmt.Errorf("registry: reconcile notes: %w", err)
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE symbol_key = ? AND orphaned_at < ?`, key, now-NoteOrphanRetention) //nolint:gosec // G202: table ranges over the two constant table names, never input
			if err != nil {
				return rec, fmt.Errorf("registry: reconcile notes: %w", err)
			}
			n, _ := res.RowsAffected()
			rec.Deleted += int(n)
			var left int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE symbol_key = ?`, key).Scan(&left); err != nil { //nolint:gosec // G202: table ranges over the two constant table names, never input
				return rec, fmt.Errorf("registry: reconcile notes: %w", err)
			}
			rec.Orphaned += left
		}
	}
	if err := tx.Commit(); err != nil {
		return rec, fmt.Errorf("registry: reconcile notes: commit: %w", err)
	}
	return rec, nil
}
