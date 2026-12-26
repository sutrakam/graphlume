package registry

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/search"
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
	// Kind is what the note records: one of NoteKinds.
	Kind string `json:"kind"`
	// Tags are the writer's own words for it, lowercased, without repeats.
	Tags []string `json:"tags,omitempty"`
	// Commit is the commit the working tree was at when it was written.
	Commit string `json:"commit,omitempty"`
	// State is the note's state against the run it was read from: NoteCurrent,
	// NoteStale, NoteOrphaned or NoteUnverified.
	State string `json:"state"`
}

// NoteKinds are the kinds of agent note, NoteKinds[0] the one a note has when
// none is given.
var NoteKinds = []string{"note", "gotcha", "decision", "bugfix", "pattern"}

// Bounds of a note's tags.
const (
	maxNoteTags   = 8
	maxNoteTagLen = 32
)

// NewNote is a note to store: about the symbol SymbolID, or about the file
// Path when SymbolID is 0.
type NewNote struct {
	SymbolID int64
	Path     string
	Text     string
	Kind     string // "" is NoteKinds[0]
	Tags     []string
	Session  string
	Commit   string
}

// fileNoteKey is the key of a note about a file: that of its symbols with no
// descriptor, so the notes in a file are one range of keys.
func fileNoteKey(path string) string { return path + stableKeySep }

// noteTags checks and normalises a note's tags.
func noteTags(in []string) ([]string, error) {
	var out []string
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || slices.Contains(out, t) {
			continue
		}
		if len(t) > maxNoteTagLen || strings.ContainsAny(t, " \t\r\n,") {
			return nil, fmt.Errorf("%w: a tag is one word of at most %d bytes", ErrNoteRefused, maxNoteTagLen)
		}
		out = append(out, t)
	}
	if len(out) > maxNoteTags {
		return nil, fmt.Errorf("%w: at most %d tags", ErrNoteRefused, maxNoteTags)
	}
	return out, nil
}

// ErrNoteRefused is a note that cannot be stored as it is: the writer's to
// fix.
var ErrNoteRefused = errors.New("the note cannot be stored")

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
	path, chain, ok := strings.Cut(key, stableKeySep)
	if !ok {
		return "", false, nil
	}
	if chain == "" {
		return r.fileNoteDigest(ctx, runID, path)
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

// fileNoteDigest is the digest of a note about a whole file, and false when
// the run does not hold it.
func (r *Registry) fileNoteDigest(ctx context.Context, runID int64, path string) (string, bool, error) {
	var hash string
	err := r.db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE index_run_id = ? AND path = ?`, runID, path).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("registry: digest of %q: %w", path, err)
	}
	return noteDigest(0, 0, hash), true, nil
}

func noteDigest(sig, body int64, fileHash string) string {
	if sig == 0 && body == 0 {
		return "file:" + fileHash
	}
	return fmt.Sprintf("sym:%016x%016x", uint64(sig), uint64(body)) //nolint:gosec // G115: printing the hash bits, sign included
}

// noteTerms is what a note is found by: its kind and tags, its place, and its
// text, every identifier with its parts.
func noteTerms(n AgentNote) string {
	place := strings.NewReplacer(stableKeySep, " ", stableKeyPart, " ").Replace(n.SymbolKey)
	return n.Kind + " " + strings.Join(n.Tags, " ") + " " + search.ExpandIdentifiers(place+" "+n.Text) + " " + n.Text
}

// AddAgentNote stores a note about a symbol or a file of a run, redacted, and
// drops the oldest notes about it beyond MaxAgentNotesPerSymbol. Only
// agent_notes is written. A note that cannot be stored as it is wraps
// ErrNoteRefused; a file the run does not hold is ErrNotFound.
func (r *Registry) AddAgentNote(ctx context.Context, runID int64, in NewNote) (AgentNote, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" || len([]rune(text)) > MaxAgentNoteLen {
		return AgentNote{}, fmt.Errorf("%w: text must be 1..%d characters", ErrNoteRefused, MaxAgentNoteLen)
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = NoteKinds[0]
	}
	if !slices.Contains(NoteKinds, kind) {
		return AgentNote{}, fmt.Errorf("%w: kind is one of %s", ErrNoteRefused, strings.Join(NoteKinds, ", "))
	}
	tags, err := noteTags(in.Tags)
	if err != nil {
		return AgentNote{}, err
	}
	if err := requireSymbolTextRedactor(text); err != nil {
		return AgentNote{}, err
	}
	var key, digest string
	if in.SymbolID == 0 {
		var ok bool
		key = fileNoteKey(in.Path)
		if digest, ok, err = r.fileNoteDigest(ctx, runID, in.Path); err == nil && !ok {
			err = ErrNotFound
		}
	} else {
		key, digest, err = r.symbolNoteIdentity(ctx, runID, in.SymbolID)
	}
	if err != nil {
		return AgentNote{}, err
	}
	if key == "" {
		return AgentNote{}, errors.New("agent note: the symbol has no stable key")
	}
	n := AgentNote{SymbolKey: key, Digest: digest, Text: symbolTextRedactor(text), Session: in.Session, CreatedAt: r.now(),
		Kind: kind, Tags: tags, Commit: in.Commit, State: NoteCurrent}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return AgentNote{}, fmt.Errorf("registry: add agent note: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO agent_notes (symbol_key, digest, text, session, created_at, kind, tags, source_commit, terms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.SymbolKey, n.Digest, n.Text, n.Session, n.CreatedAt, n.Kind, strings.Join(n.Tags, " "), n.Commit, symbolTextRedactor(noteTerms(n)))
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
	return notes, r.setNoteStates(ctx, runID, notes)
}

// setNoteStates gives each note its state against a run.
func (r *Registry) setNoteStates(ctx context.Context, runID int64, notes []AgentNote) error {
	cur := map[string]*keyDigest{}
	for i := range notes {
		d, err := r.cachedNoteDigest(ctx, runID, notes[i].SymbolKey, cur)
		if err != nil {
			return err
		}
		notes[i].State = noteState(notes[i].Digest, d.digest, d.present)
	}
	return nil
}

// AgentNoteByID returns one note with its state, or ErrNotFound.
func (r *Registry) AgentNoteByID(ctx context.Context, runID, id int64) (AgentNote, error) {
	notes, err := r.readAgentNotes(ctx, `WHERE id = ?`, id)
	if err != nil {
		return AgentNote{}, err
	}
	if len(notes) == 0 {
		return AgentNote{}, ErrNotFound
	}
	return notes[0], r.setNoteStates(ctx, runID, notes)
}

// NoteSearch asks for agent notes.
type NoteSearch struct {
	// Match is a full-text expression over the notes' terms; "" returns the
	// newest notes.
	Match string
	// Within keeps the notes of files under a directory, or of one file.
	Within string
	// Kind keeps one kind of note.
	Kind  string
	Limit int
}

// staleNotePenalty divides the relevance of a note that is not current, so a
// note that may no longer hold ranks below one that does and matches nearly
// as well.
const staleNotePenalty = 2

// SearchAgentNotes returns the notes that match, best first: by bm25, halved
// for a note that is not current, then the newest. more reports notes left
// out by the limit.
func (r *Registry) SearchAgentNotes(ctx context.Context, runID int64, q NoteSearch) (notes []AgentNote, more bool, err error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	where, args := []string{"1 = 1"}, []any{}
	if q.Kind != "" {
		where, args = append(where, "n.kind = ?"), append(args, q.Kind)
	}
	if in := strings.Trim(q.Within, "/"); in != "" {
		// The file itself, and every file under the directory.
		lo, hi := fileKeyRange(in)
		where = append(where, "((n.symbol_key >= ? AND n.symbol_key < ?) OR (n.symbol_key >= ? AND n.symbol_key < ?))")
		args = append(args, lo, hi, in+"/", in+"0") // '0' follows '/'
	}
	from, rank := "agent_notes n", "0.0"
	if q.Match != "" {
		from = "agent_notes_fts JOIN agent_notes n ON n.id = agent_notes_fts.rowid"
		rank = "bm25(agent_notes_fts)"
		where, args = append(where, "agent_notes_fts MATCH ?"), append(args, q.Match)
	}
	// Read past the limit, since a note's state, which its place depends on,
	// is only known once it is compared with the run.
	args = append(args, 4*limit+1)
	rows, err := r.db.QueryContext(ctx, `SELECT n.id, `+rank+` FROM `+from+` WHERE `+strings.Join(where, " AND ")+ //nolint:gosec // G202: every part is a constant of this function; values are bound
		` ORDER BY 2, n.created_at DESC, n.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("registry: search agent notes: %w", err)
	}
	type hit struct {
		id   int64
		rank float64
	}
	var hits []hit
	for rows.Next() {
		var h hit
		if err := rows.Scan(&h.id, &h.rank); err != nil {
			_ = rows.Close()
			return nil, false, fmt.Errorf("registry: search agent notes: %w", err)
		}
		hits = append(hits, h)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, false, fmt.Errorf("registry: search agent notes: %w", err)
	}
	if len(hits) == 0 {
		return nil, false, nil
	}
	ids := make([]int64, len(hits))
	ranks := make(map[int64]float64, len(hits))
	for i, h := range hits {
		ids[i], ranks[h.id] = h.id, h.rank
	}
	notes, err = r.readAgentNotes(ctx, `WHERE id IN (SELECT value FROM json_each(?))`, jsonIDs(ids))
	if err != nil {
		return nil, false, err
	}
	if err := r.setNoteStates(ctx, runID, notes); err != nil {
		return nil, false, err
	}
	score := func(n AgentNote) float64 {
		if n.State != NoteCurrent {
			return ranks[n.ID] / staleNotePenalty // bm25 is negative: nearer zero is worse
		}
		return ranks[n.ID]
	}
	slices.SortFunc(notes, func(a, b AgentNote) int {
		return cmp.Or(cmp.Compare(score(a), score(b)), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	if len(notes) > limit {
		notes, more = notes[:limit], true
	}
	return notes, more, nil
}

func (r *Registry) readAgentNotes(ctx context.Context, where string, args ...any) ([]AgentNote, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, symbol_key, digest, text, session, created_at, COALESCE(confirmed_at, 0), kind, tags, source_commit
		  FROM agent_notes
		 `+where+`
		 ORDER BY symbol_key, created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: read agent notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AgentNote
	for rows.Next() {
		var n AgentNote
		var tags string
		if err := rows.Scan(&n.ID, &n.SymbolKey, &n.Digest, &n.Text, &n.Session, &n.CreatedAt, &n.ConfirmedAt, &n.Kind, &tags, &n.Commit); err != nil {
			return nil, fmt.Errorf("registry: read agent notes: %w", err)
		}
		n.Tags = strings.Fields(tags)
		out = append(out, n)
	}
	return out, rows.Err()
}
