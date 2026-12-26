package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/search"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Definition-level full-text rows (defs_fts, migration 0001).
//
// files_fts answers "which files mention these words"; on a long file that is
// the wrong grain twice over. bm25 ranks the file below short files that say
// a word once, and when it does match, nothing tells its functions apart.
// defs_fts holds one row per function or method, so a context pack can rank
// the definition that uses the task's words rather than the file around it,
// and one per documented type, constant or variable.
//
// A row holds the definition's name, its doc comment and, for a function or
// method, its body. The doc comment is the definition's own account of what
// it is for, in the words a person asks with: "a default blast radius built
// mostly from noise" is in DefaultMinConfidence's comment and nowhere in its
// body, and a Go doc comment sits above the span the body is cut from.

// DefinitionSpan is one definition whose body is indexed: its symbol id, name,
// 1-based inclusive line range and, when the parser knew them, the 0-based
// byte columns where it starts on its first line and ends on its last
// (EndCol 0 means "to the end of the line").
type DefinitionSpan struct {
	ID               int64
	Name             string
	Start, End       int
	StartCol, EndCol int
	// Doc is the definition's doc comment, indexed with its name.
	Doc string
	// DocOnly marks a type, constant or variable: its name and doc comment
	// are indexed, its body is not.
	DocOnly bool
}

// HasDefinitionText reports whether a symbol of this kind gets a defs_fts
// row with its body. Functions and methods: the units a task's change lands
// in. A class would repeat its methods' text, and a test is not where a
// change lands.
func HasDefinitionText(k model.EntityKind) bool {
	return k == model.KindFunction || k == model.KindMethod
}

// hasDocText reports whether a symbol of this kind gets a defs_fts row for
// its doc comment alone, when it has one: the declarations whose comment
// says what a part of the code is for without a body worth indexing.
func hasDocText(k model.EntityKind) bool {
	switch k {
	case model.KindClass, model.KindInterface, model.KindTypeAlias, model.KindConstant, model.KindVariable:
		return true
	}
	return false
}

// DefinitionSpanOf returns the span a symbol is indexed under in defs_fts,
// and false when its kind gets no row: a function or method always, a type,
// constant or variable when it has a doc comment (definitionTexts decides).
func DefinitionSpanOf(s model.Symbol) (DefinitionSpan, bool) {
	sp := DefinitionSpan{ID: s.ID, Name: s.Name, Doc: s.Doc,
		Start: s.Range.Start.Line, End: s.Range.End.Line,
		StartCol: s.Range.Start.Col, EndCol: s.Range.End.Col}
	switch {
	case HasDefinitionText(s.Kind):
		return sp, true
	case hasDocText(s.Kind):
		// Whether it has a comment is decided against the file's text
		// (definitionTexts): a type or constant without one gets no row.
		sp.DocOnly = true
		return sp, true
	}
	return DefinitionSpan{}, false
}

// definitionKinds is every kind DefinitionSpanOf can index, for the queries
// that read spans back from symbols.
var definitionKinds = []model.EntityKind{
	model.KindFunction, model.KindMethod,
	model.KindClass, model.KindInterface, model.KindTypeAlias, model.KindConstant, model.KindVariable,
}

// definitionKindsJSON is definitionKinds for `IN (SELECT value FROM json_each(?))`.
func definitionKindsJSON() string {
	var b strings.Builder
	b.WriteByte('[')
	for i, k := range definitionKinds {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + string(k) + `"`)
	}
	b.WriteByte(']')
	return b.String()
}

// spanFromRow builds the span of a symbol read back from the table, and
// false when DefinitionSpanOf would give its kind no row.
func spanFromRow(id int64, name, kind, doc string, start, end, startCol, endCol int) (DefinitionSpan, bool) {
	return DefinitionSpanOf(model.Symbol{ID: id, Name: name, Kind: model.EntityKind(kind), Doc: doc,
		Range: model.Range{Start: model.Position{Line: start, Col: startCol}, End: model.Position{Line: end, Col: endCol}}})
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
		if sp.DocOnly {
			continue
		}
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
		doc := leadingComment(lines, sp.Start)
		if doc == "" {
			doc = strings.TrimSpace(sp.Doc)
		}
		if sp.DocOnly && doc == "" {
			continue // an undocumented type or constant gets no row
		}
		b.Reset()
		b.WriteString(sp.Name)
		if doc != "" {
			b.WriteByte('\n')
			b.WriteString(doc)
		}
		if body != "" {
			b.WriteByte('\n')
			b.WriteString(body)
		}
		out[i] = search.ExpandIdentifiers(b.String())
	}
	return out
}

// maxCommentBytes bounds the leading comment indexed with a definition.
const maxCommentBytes = 2000

// leadingComment is the comment block that ends on the line above line start
// (1-based), skipping annotation and attribute lines in between, in source
// order and cut to maxCommentBytes from its end. It returns "" when the line
// above is not a comment.
//
// Read from the file, not from the symbol's stored doc: that keeps only the
// first paragraph, and not every extractor records one for a constant. The
// paragraphs after the first are where a comment says why: the words a
// person asking about the code uses.
func leadingComment(lines []string, start int) string {
	if start < 2 || start-2 >= len(lines) {
		return ""
	}
	i := start - 2
	for i >= 0 {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "@") || strings.HasPrefix(t, "#[") {
			i--
			continue
		}
		break
	}
	end := i
	size := 0
	for ; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if !isCommentLine(t) || size+len(t) > maxCommentBytes {
			break
		}
		size += len(t) + 1
	}
	if end < 0 || i == end {
		return ""
	}
	return strings.Join(lines[i+1:end+1], "\n")
}

// isCommentLine reports whether a trimmed line belongs to a line or block
// comment in the common comment syntaxes.
func isCommentLine(t string) bool {
	for _, p := range []string{"//", "#", "/*", "*", "--", ";"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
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
		if s.ID <= 0 {
			continue
		}
		if sp, ok := DefinitionSpanOf(s); ok {
			out = append(out, sp)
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

// DefinitionIDs returns the ids of every definition a full-text query matches,
// in no particular order: reading which rows hold a word costs a fraction of
// ranking them. An id can belong to a run that is not committed.
func (r *Registry) DefinitionIDs(ctx context.Context, query string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT rowid FROM defs_fts WHERE defs_fts MATCH ?`, query)
	if err != nil {
		return nil, fmt.Errorf("registry: definition ids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("registry: definition ids: scan: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// HasDefinitionIndex reports whether definition text is stored and complete.
// An index with no definition rows has none until it is backfilled, and a
// context pack then works from file-level text alone. A backfill commits in
// slices of files, and while one is unfinished its marker row is present
// (definitionBackfillMarker): the index then has some definition rows but
// not all, and reports false so the next refresh resumes it. Outside an
// unfinished backfill this is "any definition row is stored", as it was
// before the backfill was sliced.
func (r *Registry) HasDefinitionIndex(ctx context.Context) (bool, error) {
	var rows, marker bool
	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM defs_fts WHERE rowid > ?1),
		       EXISTS (SELECT 1 FROM defs_fts WHERE rowid = ?1)`, definitionBackfillMarker).Scan(&rows, &marker)
	if err != nil {
		return false, fmt.Errorf("registry: definition index: %w", err)
	}
	return rows && !marker, nil
}

// definitionBackfillMarker is the defs_fts rowid that marks a backfill which
// has committed some slices and not all. Rowids of real rows are symbol ids,
// which start at 1, so no definition owns 0. The row holds no text: it
// matches no query, SearchDefinitions joins symbols and DefinitionsMatching
// asks for symbol ids, so no answer can see it, and the deletes of a file's
// or run's rows go by symbol id and leave it alone. Keeping the mark in the
// table it describes needs no schema change, and it is written and removed
// in the same transactions as the rows it vouches for.
const definitionBackfillMarker = 0

// definitionBackfillSlice is how many files one backfill transaction fills.
// It bounds both the write lock (other writers run between slices) and the
// memory held: one slice's spans and one file's text at a time. A variable so
// a test can cut a small run into several slices.
var definitionBackfillSlice = 256

// BackfillDefinitionText fills defs_fts for a run indexed before it existed,
// from the file text files_fts already stores (redacted when it was written).
// It does nothing when the definition index is complete, so it is safe to
// call on every refresh.
//
// It commits in slices of definitionBackfillSlice files. The first slice also
// writes the marker that makes HasDefinitionIndex report false, and the last
// one removes it, so an interrupted backfill is resumed by the next refresh
// rather than taken for a finished one. A resumed backfill skips every file
// that already has a definition row: each file's rows are written in one
// transaction (here, by the index writer, or by RewriteStoredFileText), so a
// file with any row has all of them. It returns how many definitions it
// wrote text for; a backfill that is not interrupted writes exactly what the
// single-transaction one did.
func (r *Registry) BackfillDefinitionText(ctx context.Context, runID int64) (int, error) {
	if has, err := r.HasDefinitionIndex(ctx); err != nil || has {
		return 0, err
	}
	// A run with no function or method (an empty repository, one of text
	// files only) has nothing to backfill, and every refresh asks: answer
	// without a write transaction. A marker left by an earlier backfill still
	// has to be cleared, which the loop below does.
	var one int
	err := r.db.QueryRowContext(ctx, `
		SELECT 1 FROM symbols WHERE index_run_id = ? AND kind IN (?, ?) LIMIT 1`,
		runID, string(model.KindFunction), string(model.KindMethod)).Scan(&one)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("registry: backfill definitions: symbols: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		var marker bool
		if err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM defs_fts WHERE rowid = ?)`,
			definitionBackfillMarker).Scan(&marker); err != nil {
			return 0, fmt.Errorf("registry: backfill definitions: marker: %w", err)
		}
		if !marker {
			return 0, nil
		}
	}

	n := 0
	var after int64 // the last file id a committed slice covered
	for {
		wrote, last, done, err := r.backfillDefinitionSlice(ctx, runID, after)
		if err != nil {
			return n, err
		}
		n += wrote
		if done {
			return n, nil
		}
		after = last
	}
}

// backfillDefinitionSlice fills the definition rows of the next slice of the
// run's files after file id `after` that have functions or methods and no
// definition row yet, in one transaction. done reports that there was no
// such file: the marker has then been removed and the backfill is complete.
func (r *Registry) backfillDefinitionSlice(ctx context.Context, runID, after int64) (wrote int, last int64, done bool, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	fn, method := string(model.KindFunction), string(model.KindMethod)
	// Files in id order from the cursor, so each slice starts where the last
	// one ended. A file whose functions already have rows was filled by an
	// earlier, interrupted backfill or written by the index since.
	frows, err := tx.QueryContext(ctx, `
		SELECT f.id FROM files f
		 WHERE f.index_run_id = ?1 AND f.id > ?2
		   AND EXISTS (SELECT 1 FROM symbols s
		                WHERE s.file_id = f.id AND s.kind IN (?3, ?4))
		   AND NOT EXISTS (SELECT 1 FROM symbols s, defs_fts d
		                    WHERE s.file_id = f.id AND s.kind IN (?3, ?4) AND d.rowid = s.id)
		 ORDER BY f.id
		 LIMIT ?5`, runID, after, fn, method, definitionBackfillSlice)
	if err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: files: %w", err)
	}
	var fileIDs []int64
	for frows.Next() {
		var id int64
		if err := frows.Scan(&id); err != nil {
			_ = frows.Close()
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: scan: %w", err)
		}
		fileIDs = append(fileIDs, id)
	}
	if err := frows.Close(); err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: files: %w", err)
	}

	if len(fileIDs) == 0 {
		// Every file is filled: the definition index is complete.
		if _, err := tx.ExecContext(ctx, `DELETE FROM defs_fts WHERE rowid = ?`, definitionBackfillMarker); err != nil {
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: marker: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: commit: %w", err)
		}
		return 0, 0, true, nil
	}
	// Until the last slice commits, the rows below are not the whole index.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO defs_fts (rowid, expanded)
		SELECT ?1, '' WHERE NOT EXISTS (SELECT 1 FROM defs_fts WHERE rowid = ?1)`,
		definitionBackfillMarker); err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: marker: %w", err)
	}

	slice := jsonIDs(fileIDs)

	spans := make(map[int64][]DefinitionSpan, len(fileIDs))
	srows, err := tx.QueryContext(ctx, `
		SELECT s.file_id, s.id, s.name, s.kind, COALESCE(s.doc, ''), s.start_line, s.end_line, s.start_col, s.end_col
		  FROM symbols s
		 WHERE s.index_run_id = ? AND s.kind IN (SELECT value FROM json_each(?))
		   AND s.file_id IN (SELECT value FROM json_each(?))
		 ORDER BY s.file_id, s.id`, runID, definitionKindsJSON(), slice)
	if err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: symbols: %w", err)
	}
	for srows.Next() {
		var fileID, id int64
		var name, kind, doc string
		var start, end, startCol, endCol int
		if err := srows.Scan(&fileID, &id, &name, &kind, &doc, &start, &end, &startCol, &endCol); err != nil {
			_ = srows.Close()
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: scan: %w", err)
		}
		if sp, ok := spanFromRow(id, name, kind, doc, start, end, startCol, endCol); ok {
			spans[fileID] = append(spans[fileID], sp)
		}
	}
	if err := srows.Close(); err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: symbols: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, insertDefSQL)
	if err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	trows, err := tx.QueryContext(ctx, `
		SELECT f.id, gl_file_blob(fb.zstd, fb.raw_len)
		  FROM files f
		  JOIN file_blobs fb ON fb.file_id = f.id
		 WHERE f.id IN (SELECT value FROM json_each(?)) AND `+fileHasFTS, slice)
	if err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: files: %w", err)
	}
	// Streamed: one file's text in memory at a time. Writing defs_fts while
	// a cursor over files_fts is open on the same connection is allowed, as
	// they are different tables. A file without stored text gets no rows, as
	// before; it is looked at again only by a backfill that has not finished.
	for trows.Next() {
		var fileID int64
		var content string
		if err := trows.Scan(&fileID, &content); err != nil {
			_ = trows.Close()
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: scan file: %w", err)
		}
		sp := spans[fileID]
		if len(sp) == 0 {
			continue
		}
		if err := insertDefinitionTexts(ctx, stmt, content, sp); err != nil {
			_ = trows.Close()
			return 0, 0, false, fmt.Errorf("registry: backfill definitions: %w", err)
		}
		wrote += len(sp)
	}
	if err := trows.Close(); err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: files: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, false, fmt.Errorf("registry: backfill definitions: commit: %w", err)
	}
	return wrote, fileIDs[len(fileIDs)-1], false, nil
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

// definitionsMatchingSQL finds the definitions a text query matches among a
// list of ids. The + keeps the ids away from the text index, which would run
// the text query again for each of them; this way it runs once and the ids
// filter what it returns.
func definitionsMatchingSQL(ids string) string {
	return `SELECT rowid FROM defs_fts WHERE defs_fts MATCH ? AND +rowid IN (` + ids + `)`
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
	rows, err := r.db.QueryContext(ctx, definitionsMatchingSQL(b.String()), args...)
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
