package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Agent notes (gap TK3): what one agent learned about a symbol, kept for the
// next. A note is evidence with a digest: it is stored against the symbol's
// stable key and the digest of the symbol's content when it was written, and
// it is shown only while that digest still matches. An index pass deletes the
// notes whose symbol is gone or changed (PruneAgentNotes). The text is the
// agent's, never proved by the index, and is redacted with the stored-text
// secret filter before it is written.

const (
	// MaxAgentNoteLen bounds a note's text, in characters, as the agent sent it.
	MaxAgentNoteLen = 500
	// MaxAgentNotesPerSymbol bounds the notes kept for one symbol; the oldest
	// go first.
	MaxAgentNotesPerSymbol = 20
)

// AgentNote is one stored agent note.
type AgentNote struct {
	ID        int64  `json:"id"`
	SymbolKey string `json:"symbol_key"`
	Digest    string `json:"digest"`
	Text      string `json:"text"`
	Session   string `json:"session,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// symbolNoteIdentity returns a symbol's stable key and content digest in a
// run. The digest is the signature and body hashes the parser wrote; a symbol
// without them (an older row, a language that does not hash) falls back to
// its file's content hash, which changes whenever the symbol could have.
func (r *Registry) symbolNoteIdentity(ctx context.Context, runID, symbolID int64) (key, digest string, err error) {
	var sk sql.NullString
	var sig, body int64
	var fileHash string
	err = r.db.QueryRowContext(ctx, `
		SELECT s.stable_key, COALESCE(s.sig_hash, 0), COALESCE(s.body_hash, 0), f.content_hash
		  FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.id = ?`, runID, symbolID).Scan(&sk, &sig, &body, &fileHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("registry: identity of symbol %d: %w", symbolID, err)
	}
	return sk.String, noteDigest(sig, body, fileHash), nil
}

// currentNoteDigest is the digest the symbol with this stable key has in a
// run, and false when the run holds no such symbol.
func (r *Registry) currentNoteDigest(ctx context.Context, runID int64, key string) (string, bool, error) {
	path, _, ok := strings.Cut(key, stableKeySep)
	if !ok {
		return "", false, nil
	}
	var sig, body int64
	var fileHash string
	err := r.db.QueryRowContext(ctx, `
		SELECT COALESCE(s.sig_hash, 0), COALESCE(s.body_hash, 0), f.content_hash
		  FROM files f JOIN symbols s ON s.file_id = f.id AND s.index_run_id = f.index_run_id
		 WHERE f.index_run_id = ? AND f.path = ? AND s.stable_key = ?`, runID, path, key).Scan(&sig, &body, &fileHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("registry: digest of %q: %w", key, err)
	}
	return noteDigest(sig, body, fileHash), true, nil
}

func noteDigest(sig, body int64, fileHash string) string {
	if sig == 0 && body == 0 {
		return "file:" + fileHash
	}
	return fmt.Sprintf("sym:%016x%016x", uint64(sig), uint64(body)) //nolint:gosec // G115: printing the hash bits, sign included
}

// AddAgentNote stores a note about a symbol of a run, redacted, and drops the
// symbol's oldest notes beyond MaxAgentNotesPerSymbol. Only agent_notes is
// written.
func (r *Registry) AddAgentNote(ctx context.Context, runID, symbolID int64, text, session string) (AgentNote, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > MaxAgentNoteLen {
		return AgentNote{}, fmt.Errorf("agent note: text must be 1..%d characters", MaxAgentNoteLen)
	}
	if err := requireSymbolTextRedactor(text); err != nil {
		return AgentNote{}, err
	}
	key, digest, err := r.symbolNoteIdentity(ctx, runID, symbolID)
	if err != nil {
		return AgentNote{}, err
	}
	if key == "" {
		return AgentNote{}, errors.New("agent note: the symbol has no stable key")
	}
	n := AgentNote{SymbolKey: key, Digest: digest, Text: symbolTextRedactor(text), Session: session, CreatedAt: r.now()}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return AgentNote{}, fmt.Errorf("registry: add agent note: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO agent_notes (symbol_key, digest, text, session, created_at) VALUES (?, ?, ?, ?, ?)`,
		n.SymbolKey, n.Digest, n.Text, n.Session, n.CreatedAt)
	if err != nil {
		return AgentNote{}, fmt.Errorf("registry: add agent note: %w", err)
	}
	n.ID, _ = res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM agent_notes WHERE symbol_key = ?1 AND id NOT IN (
			SELECT id FROM agent_notes WHERE symbol_key = ?1 ORDER BY created_at DESC, id DESC LIMIT ?2)`,
		key, MaxAgentNotesPerSymbol); err != nil {
		return AgentNote{}, fmt.Errorf("registry: cap agent notes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return AgentNote{}, fmt.Errorf("registry: add agent note: commit: %w", err)
	}
	return n, nil
}

// AgentNotesFor returns the notes about a symbol of a run whose digest matches
// the symbol as the run holds it, oldest first. A note about an earlier
// version of the symbol is never returned.
func (r *Registry) AgentNotesFor(ctx context.Context, runID, symbolID int64) ([]AgentNote, error) {
	key, digest, err := r.symbolNoteIdentity(ctx, runID, symbolID)
	if err != nil || key == "" {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, symbol_key, digest, text, session, created_at FROM agent_notes
		 WHERE symbol_key = ? AND digest = ?
		 ORDER BY created_at, id`, key, digest)
	if err != nil {
		return nil, fmt.Errorf("registry: read agent notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AgentNote
	for rows.Next() {
		var n AgentNote
		if err := rows.Scan(&n.ID, &n.SymbolKey, &n.Digest, &n.Text, &n.Session, &n.CreatedAt); err != nil {
			return nil, fmt.Errorf("registry: read agent notes: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// PruneAgentNotes deletes the notes whose symbol the run no longer holds or
// holds with a different digest, and returns how many it deleted. An index
// pass calls it after publishing; a pass that left a symbol alone leaves its
// notes alone.
func (r *Registry) PruneAgentNotes(ctx context.Context, runID int64) (int, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT symbol_key, digest FROM agent_notes ORDER BY 1, 2`)
	if err != nil {
		return 0, fmt.Errorf("registry: read agent notes: %w", err)
	}
	type pair struct{ key, digest string }
	var all []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.key, &p.digest); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("registry: read agent notes: %w", err)
		}
		all = append(all, p)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	current := map[string]string{}
	var stale []pair
	for _, p := range all {
		cur, seen := current[p.key]
		if !seen {
			d, ok, err := r.currentNoteDigest(ctx, runID, p.key)
			if err != nil {
				return 0, err
			}
			if !ok {
				d = ""
			}
			current[p.key], cur = d, d
		}
		if cur != p.digest {
			stale = append(stale, p)
		}
	}
	if len(stale) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: prune agent notes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	deleted := 0
	for _, p := range stale {
		res, err := tx.ExecContext(ctx, `DELETE FROM agent_notes WHERE symbol_key = ? AND digest = ?`, p.key, p.digest)
		if err != nil {
			return 0, fmt.Errorf("registry: prune agent notes: %w", err)
		}
		n, _ := res.RowsAffected()
		deleted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: prune agent notes: commit: %w", err)
	}
	return deleted, nil
}
