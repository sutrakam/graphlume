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
// stable key and the digest of the symbol's content when it was written (or
// last confirmed). Every read compares that digest with the symbol as the run
// holds it and gives the note a state (notestate.go): current, stale (the
// symbol changed since), orphaned (no symbol under the key) or unverified (no
// digest). A stale note is shown as stale, never as current, until an agent
// confirms it (ConfirmNotes). The text is the agent's, never proved by the
// index, and is redacted with the stored-text secret filter before it is
// written.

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
	// ConfirmedAt is when an agent last confirmed the note against its
	// symbol; zero when never.
	ConfirmedAt int64 `json:"confirmed_at,omitempty"`
	// State is the note's state against the run it was read from: NoteCurrent,
	// NoteStale, NoteOrphaned or NoteUnverified.
	State string `json:"state"`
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

// AgentNotesFor returns every note about a symbol of a run, oldest first,
// each with its state: current when its digest matches the symbol as the run
// holds it, stale when it does not, unverified when it has none.
func (r *Registry) AgentNotesFor(ctx context.Context, runID, symbolID int64) ([]AgentNote, error) {
	key, digest, err := r.symbolNoteIdentity(ctx, runID, symbolID)
	if err != nil || key == "" {
		return nil, err
	}
	notes, err := r.readAgentNotes(ctx, `WHERE symbol_key = ?`, key)
	for i := range notes {
		notes[i].State = noteState(notes[i].Digest, digest, true)
	}
	return notes, err
}

// AgentNotesInFile returns every note whose symbol key is in path, ordered by
// key then age, each with its state; a note whose symbol the run no longer
// holds is orphaned.
func (r *Registry) AgentNotesInFile(ctx context.Context, runID int64, path string) ([]AgentNote, error) {
	lo, hi := fileKeyRange(path)
	notes, err := r.readAgentNotes(ctx, `WHERE symbol_key >= ? AND symbol_key < ?`, lo, hi)
	if err != nil {
		return nil, err
	}
	cur := map[string]*keyDigest{}
	for i := range notes {
		d, err := r.cachedNoteDigest(ctx, runID, notes[i].SymbolKey, cur)
		if err != nil {
			return nil, err
		}
		notes[i].State = noteState(notes[i].Digest, d.digest, d.present)
	}
	return notes, nil
}

func (r *Registry) readAgentNotes(ctx context.Context, where string, args ...any) ([]AgentNote, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, symbol_key, digest, text, session, created_at, COALESCE(confirmed_at, 0) FROM agent_notes
		 `+where+`
		 ORDER BY symbol_key, created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: read agent notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AgentNote
	for rows.Next() {
		var n AgentNote
		if err := rows.Scan(&n.ID, &n.SymbolKey, &n.Digest, &n.Text, &n.Session, &n.CreatedAt, &n.ConfirmedAt); err != nil {
			return nil, fmt.Errorf("registry: read agent notes: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
