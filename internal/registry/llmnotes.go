package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Kinds of a model-written note, and the provenance every answer shows them
// under. A note is never an edge and never a symbol: it lives in llm_notes and
// is read back only by the code that labels it.
const (
	LLMNoteSummary = "summary"
	LLMNoteRemark  = "remark"

	// LLMProvenance labels a note in an answer: written by a model, not proved
	// by the index.
	LLMProvenance = "llm"

	MaxLLMNoteLen  = 1200
	MaxLLMModelLen = 80
)

// LLMNote is one model-written note about a symbol.
type LLMNote struct {
	SymbolKey string `json:"symbol_key"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Model     string `json:"model,omitempty"`
	WrittenAt int64  `json:"written_at"`
	// Digest is the symbol's content digest when the note was written or
	// last confirmed (NoteIdentity); "" for a note written before digests
	// were kept, which reads as NoteUnverified.
	Digest string `json:"digest,omitempty"`
	// State is the note's state against the run it was read from.
	State string `json:"state,omitempty"`
}

// SymbolStableKey returns the stable key of a symbol of a run, "" when it has
// none (a symbol written before stable keys, or a derived one).
func (r *Registry) SymbolStableKey(ctx context.Context, runID, symbolID int64) (string, error) {
	var key sql.NullString
	err := r.db.QueryRowContext(ctx,
		`SELECT stable_key FROM symbols WHERE index_run_id = ? AND id = ?`, runID, symbolID).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("registry: stable key of symbol %d: %w", symbolID, err)
	}
	return key.String, nil
}

// AddLLMNote stores a note a model wrote about the symbol with this stable
// key. The text is the caller's, trimmed and bounded; GraphLume does not
// judge it. Only llm_notes is written.
func (r *Registry) AddLLMNote(ctx context.Context, n LLMNote) (LLMNote, error) {
	n.SymbolKey = strings.TrimSpace(n.SymbolKey)
	n.Text = strings.TrimSpace(n.Text)
	n.Model = strings.TrimSpace(n.Model)
	if n.Kind == "" {
		n.Kind = LLMNoteSummary
	}
	switch {
	case n.SymbolKey == "":
		return LLMNote{}, errors.New("llm note: symbol key must not be empty")
	case n.Kind != LLMNoteSummary && n.Kind != LLMNoteRemark:
		return LLMNote{}, fmt.Errorf("%w: kind %q is not %s or %s", ErrNoteRefused, n.Kind, LLMNoteSummary, LLMNoteRemark)
	case n.Text == "" || len([]rune(n.Text)) > MaxLLMNoteLen:
		return LLMNote{}, fmt.Errorf("%w: text must be 1..%d characters", ErrNoteRefused, MaxLLMNoteLen)
	case len([]rune(n.Model)) > MaxLLMModelLen:
		return LLMNote{}, fmt.Errorf("%w: model name is longer than %d characters", ErrNoteRefused, MaxLLMModelLen)
	}
	n.WrittenAt = r.now()
	if _, err := r.db.ExecWrite(ctx,
		`INSERT INTO llm_notes (symbol_key, kind, written_at, id, text, model, digest)
		 VALUES (?, ?, ?, (SELECT COALESCE(MAX(id), 0) + 1 FROM llm_notes), ?, ?, ?)`,
		n.SymbolKey, n.Kind, n.WrittenAt, n.Text, n.Model, n.Digest); err != nil {
		return LLMNote{}, fmt.Errorf("registry: insert llm note: %w", err)
	}
	return n, nil
}

// LLMNotesFor returns the newest note of each kind for a symbol key, summary
// first, each with its state against the symbol as run runID holds it. A
// caller that shows them labels them LLMProvenance, and a note that is not
// current with its NoteStateMarker.
func (r *Registry) LLMNotesFor(ctx context.Context, runID int64, symbolKey string) ([]LLMNote, error) {
	current, present, err := r.currentNoteDigest(ctx, runID, symbolKey)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT symbol_key, kind, text, model, written_at, digest FROM llm_notes n
		 WHERE symbol_key = ?
		   AND id = (SELECT id FROM llm_notes m WHERE m.symbol_key = n.symbol_key AND m.kind = n.kind
		              ORDER BY written_at DESC, id DESC LIMIT 1)
		 ORDER BY kind DESC`, symbolKey)
	if err != nil {
		return nil, fmt.Errorf("registry: read llm notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []LLMNote
	for rows.Next() {
		var n LLMNote
		if err := rows.Scan(&n.SymbolKey, &n.Kind, &n.Text, &n.Model, &n.WrittenAt, &n.Digest); err != nil {
			return nil, fmt.Errorf("registry: read llm notes: %w", err)
		}
		n.State = noteState(n.Digest, current, present)
		out = append(out, n)
	}
	return out, rows.Err()
}
