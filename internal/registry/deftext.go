package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Definition-level full-text rows (defs_fts, migration 0001).
//
// files_fts answers "which files mention these words"; on a long file that is
// the wrong grain twice over. bm25 ranks the file below short files that say
// a word once, and when it does match, nothing tells its functions apart.
// defs_fts holds one row per function or method, so a context pack can rank
// the definition that uses the task's words rather than the file around it.

// DefinitionSpan is one definition whose body is indexed: its symbol id, name,
// 1-based inclusive line range and, when the parser knew them, the 0-based
// byte columns where it starts on its first line and ends on its last
// (EndCol 0 means "to the end of the line").
type DefinitionSpan struct {
	ID               int64
	Name             string
	Start, End       int
	StartCol, EndCol int
}

// HasDefinitionText reports whether a symbol of this kind gets a defs_fts
// row. Functions and methods: the units a task's change lands in. A class
// would repeat its methods' text, and a test is not where a change lands.
func HasDefinitionText(k model.EntityKind) bool {
	return k == model.KindFunction || k == model.KindMethod
}

// definitionTextBudget is how many bytes of body text, across all of a
// file's definitions, are expanded and stored, as a multiple of the file's
// size. Definitions that nest or share a line (a minified file holds all of
// them on one) would otherwise each copy the same text: N definitions on one
// L-byte line cost O(N x L) time and FTS storage, which did not finish on a
// 590 KB one-line file of 20,000 functions.
const definitionTextBudget = 2

// definitionTexts returns the indexed text of each span: the identifier parts
// of its name and body, de-duplicated. The file is split into lines once.
// A span is cut to its columns when they are known, and the bodies together
// are held to definitionTextBudget times the file's size by capping the
// longest ones first, so a definition shorter than the cap keeps all of it.
func definitionTexts(content string, spans []DefinitionSpan) []string {
	if len(spans) == 0 {
		return nil
	}
	lines := strings.Split(content, "\n")
	bodies := make([]string, len(spans))
	lens := make([]int, len(spans))
	total := 0
	for i, sp := range spans {
		bodies[i] = spanBody(lines, sp)
		lens[i] = len(bodies[i])
		total += lens[i]
	}
	limit := definitionTextBudget * len(content)
	capLen := -1 // no cap
	if total > limit {
		capLen = waterLevel(lens, limit)
	}
	out := make([]string, len(spans))
	var b strings.Builder
	for i, sp := range spans {
		body := bodies[i]
		if capLen >= 0 && len(body) > capLen {
			body = cutAtWord(body, capLen)
		}
		b.Reset()
		b.WriteString(sp.Name)
		if body != "" {
			b.WriteByte('\n')
			b.WriteString(body)
		}
		out[i] = search.ExpandIdentifiers(b.String())
	}
	return out
}

// spanBody is the text of the span's lines, cut to its columns where they are
// known and fall inside the line (redaction can shorten a line, so a column
// past its end means the end).
func spanBody(lines []string, sp DefinitionSpan) string {
	start, end := sp.Start, sp.End
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start > end {
		return ""
	}
	seg := lines[start-1 : end]
	first, last := 0, len(seg)-1
	from := 0
	if sp.StartCol > 0 && sp.StartCol < len(seg[first]) {
		from = sp.StartCol
	}
	to := len(seg[last])
	if sp.EndCol > 0 && sp.EndCol < to && (first != last || sp.EndCol > from) {
		to = sp.EndCol
	}
	if first == last {
		return seg[0][from:to]
	}
	var b strings.Builder
	b.WriteString(seg[first][from:])
	for _, l := range seg[1:last] {
		b.WriteByte('\n')
		b.WriteString(l)
	}
	b.WriteByte('\n')
	b.WriteString(seg[last][:to])
	return b.String()
}

// waterLevel returns the largest cap c such that the sum of min(len, c) over
// lens is at most limit.
func waterLevel(lens []int, limit int) int {
	sorted := append([]int(nil), lens...)
	sort.Ints(sorted)
	remaining := limit
	for i, l := range sorted {
		left := len(sorted) - i
		if l*left > remaining {
			return remaining / left
		}
		remaining -= l
	}
	return sorted[len(sorted)-1]
}

// cutAtWord shortens s to at most n bytes, backing off to the start of a word
// so no partial identifier (or partial UTF-8 sequence) is indexed.
func cutAtWord(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && isWordByte(s[cut]) && isWordByte(s[cut-1]) {
		cut--
	}
	return s[:cut]
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// DefinitionSpansOf picks the symbols that get definition text, in order.
func DefinitionSpansOf(symbols []model.Symbol) []DefinitionSpan {
	var out []DefinitionSpan
	for _, s := range symbols {
		if s.ID > 0 && HasDefinitionText(s.Kind) {
			out = append(out, DefinitionSpan{ID: s.ID, Name: s.Name,
				Start: s.Range.Start.Line, End: s.Range.End.Line,
				StartCol: s.Range.Start.Col, EndCol: s.Range.End.Col})
		}
	}
	return out
}

// insertDefinitionTexts writes the rows for one file's definitions.
func insertDefinitionTexts(ctx context.Context, stmt *sql.Stmt, content string, spans []DefinitionSpan) error {
	for i, text := range definitionTexts(searchableText(content), spans) {
		if text == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, spans[i].ID, text); err != nil {
			return fmt.Errorf("index definition %d: %w", spans[i].ID, err)
		}
	}
	return nil
}

const insertDefSQL = `INSERT INTO defs_fts (rowid, expanded) VALUES (?, ?)`

// IndexDefinitionText writes the definition rows of the file just indexed.
// content is the text given to IndexFileText, already redacted.
func (w *Writer) IndexDefinitionText(ctx context.Context, content string, spans []DefinitionSpan) error {
	if w.failed != nil {
		return w.failed
	}
	if len(spans) == 0 {
		return nil
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if err := insertDefinitionTexts(ctx, w.st.defs, content, spans); err != nil {
		return w.fail(fmt.Errorf("registry: %w", err))
	}
	return w.rotate(ctx)
}

// DefinitionMatch is one definition a full-text query matched.
type DefinitionMatch struct {
	SymbolID int64
	FileID   int64
	// Score is FTS5 bm25: negative, more negative is better.
	Score float64
}

// SearchDefinitions runs a full-text query over function and method bodies
// of the committed run, best first.
func (r *Registry) SearchDefinitions(ctx context.Context, query string, limit int) ([]DefinitionMatch, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.file_id, bm25(defs_fts)
		  FROM defs_fts
		  JOIN symbols s    ON s.id = defs_fts.rowid
		  JOIN index_runs r ON r.id = s.index_run_id AND r.committed = 1
		 WHERE defs_fts MATCH ?
		 ORDER BY bm25(defs_fts), s.id
		 LIMIT ?`, query, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: search definitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DefinitionMatch
	for rows.Next() {
		var m DefinitionMatch
		if err := rows.Scan(&m.SymbolID, &m.FileID, &m.Score); err != nil {
			return nil, fmt.Errorf("registry: search definitions: scan: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// HasDefinitionIndex reports whether any definition text is stored. An index
// with no definition rows has none until it is backfilled, and a context
// pack then works from file-level text alone.
func (r *Registry) HasDefinitionIndex(ctx context.Context) (bool, error) {
	var one int
	err := r.db.QueryRowContext(ctx, `SELECT 1 FROM defs_fts LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("registry: definition index: %w", err)
	}
	return true, nil
}

// BackfillDefinitionText fills defs_fts for a run indexed before it existed,
// from the file text files_fts already stores (redacted when it was written).
// It does nothing when any definition text is present, so it is safe to call
// on every refresh. One transaction: an interrupted backfill leaves none, and
// the next refresh starts it again.
func (r *Registry) BackfillDefinitionText(ctx context.Context, runID int64) (int, error) {
	if has, err := r.HasDefinitionIndex(ctx); err != nil || has {
		return 0, err
	}
	// A run with no function or method (an empty repository, one of text
	// files only) has nothing to backfill, and every refresh asks: answer
	// without a write transaction.
	var one int
	err := r.db.QueryRowContext(ctx, `
		SELECT 1 FROM symbols WHERE index_run_id = ? AND kind IN (?, ?) LIMIT 1`,
		runID, string(model.KindFunction), string(model.KindMethod)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: symbols: %w", err)
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	spans := map[int64][]DefinitionSpan{}
	srows, err := tx.QueryContext(ctx, `
		SELECT s.file_id, s.id, s.name, s.start_line, s.end_line, s.start_col, s.end_col
		  FROM symbols s
		 WHERE s.index_run_id = ? AND s.kind IN (?, ?)
		 ORDER BY s.file_id, s.id`,
		runID, string(model.KindFunction), string(model.KindMethod))
	if err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: symbols: %w", err)
	}
	for srows.Next() {
		var fileID int64
		var sp DefinitionSpan
		if err := srows.Scan(&fileID, &sp.ID, &sp.Name, &sp.Start, &sp.End, &sp.StartCol, &sp.EndCol); err != nil {
			_ = srows.Close()
			return 0, fmt.Errorf("registry: backfill definitions: scan: %w", err)
		}
		spans[fileID] = append(spans[fileID], sp)
	}
	if err := srows.Close(); err != nil {
		return 0, err
	}
	if len(spans) == 0 {
		return 0, nil
	}

	stmt, err := tx.PrepareContext(ctx, insertDefSQL)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	frows, err := tx.QueryContext(ctx, `
		SELECT m.file_id, gl_file_text(files_fts.content, ft.codec, ft.z)
		  FROM files_fts
		  JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		  LEFT JOIN file_text ft ON ft.file_id = m.file_id
		  JOIN files f         ON f.id = m.file_id
		 WHERE f.index_run_id = ?`, runID)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: files: %w", err)
	}
	// Streamed: one file's text in memory at a time. Writing defs_fts while
	// a cursor over files_fts is open on the same connection is allowed, as
	// they are different tables.
	n := 0
	for frows.Next() {
		var fileID int64
		var content string
		if err := frows.Scan(&fileID, &content); err != nil {
			_ = frows.Close()
			return 0, fmt.Errorf("registry: backfill definitions: scan file: %w", err)
		}
		sp := spans[fileID]
		if len(sp) == 0 {
			continue
		}
		if err := insertDefinitionTexts(ctx, stmt, content, sp); err != nil {
			_ = frows.Close()
			return 0, fmt.Errorf("registry: backfill definitions: %w", err)
		}
		n += len(sp)
	}
	if err := frows.Close(); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: backfill definitions: commit: %w", err)
	}
	return n, nil
}

// deleteDefinitionRows removes the defs_fts rows of a run's symbols, or of one
// file's when path is set. FTS5 has no foreign key to cascade through, so this
// runs before the symbols are deleted.
func deleteDefinitionRows(ctx context.Context, tx *sql.Tx, runID int64, path string) error {
	var err error
	if path == "" {
		_, err = tx.ExecContext(ctx, `
			DELETE FROM defs_fts
			 WHERE rowid IN (SELECT s.id FROM symbols s WHERE s.index_run_id = ?)`, runID)
	} else {
		_, err = tx.ExecContext(ctx, `
			DELETE FROM defs_fts
			 WHERE rowid IN (
			       SELECT s.id FROM symbols s
			         JOIN files f ON f.id = s.file_id
			        WHERE f.index_run_id = ? AND f.path = ?)`, runID, path)
	}
	if err != nil {
		return fmt.Errorf("delete definition text: %w", err)
	}
	return nil
}

// DefinitionsMatching returns which of ids a full-text query matches. It is
// how a caller learns which words each definition of a ranked result
// contains, without a ranked query per word over the whole index.
func (r *Registry) DefinitionsMatching(ctx context.Context, query string, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var b strings.Builder
	args := make([]any, 0, len(ids)+1)
	args = append(args, query)
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT rowid FROM defs_fts WHERE defs_fts MATCH ? AND rowid IN (`+b.String()+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: definitions matching: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
