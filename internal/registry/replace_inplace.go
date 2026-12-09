package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/namefold"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// WithStableIdentity updates an existing file in place: the files row and
// every symbol MatchSymbols pairs with a new one keep their ids, so edges from
// other files into them survive and need not be re-resolved. Without it,
// ReplaceFile deletes and re-inserts (the v1 behaviour).
func WithStableIdentity() ReplaceOption {
	return func(o *replaceOpts) { o.stableIdentity = true }
}

// WithKeptGoCompilerEdges keeps, for a Go file updated in place, the
// compiler-proven edges it evidences on lines the edit did not touch, moved to
// their new line numbers. The caller promises the Go type check re-judges them
// in the same pass, or calls RevertKeptCompilerEdges (keptedges.go). It needs
// WithContent: the lines are compared as text.
func WithKeptGoCompilerEdges() ReplaceOption {
	return func(o *replaceOpts) { o.keepGoCompiler = true }
}

// WithReport receives what the replacement did.
func WithReport(r *ReplaceReport) ReplaceOption {
	return func(o *replaceOpts) { o.report = r }
}

// ReplaceReport says what one ReplaceFile did to a file's symbols.
type ReplaceReport struct {
	Kept, Removed, Added int
	// BodyOnly is how many kept definitions changed their body and not
	// their signature (symbols.body_hash moved, sig_hash did not): the edits
	// that keep every edge into them and send no other file to resolution.
	BodyOnly int
	// Touching is the other files that evidenced an edge into a removed
	// symbol or into a kept one whose signature changed. Those edges are
	// gone, and those files must be resolved again. Set by the in-place path
	// only; after a delete-and-insert the caller still uses
	// EdgeEvidenceTouching, read before the write.
	Touching []string
	// Rereads is the files whose run-wide facts (tables, configuration,
	// client calls, events, routes) changed and must be bound again. Task 16
	// fills it.
	Rereads []string
	// Fallback: the in-place write failed a UNIQUE constraint and the file
	// was deleted and re-inserted instead. The caller logs and counts it.
	Fallback bool
	// KeptCompilerEdges are the edge ids kept by WithKeptGoCompilerEdges.
	KeptCompilerEdges []int64
}

// perFileTables hold rows that belong to one file and that the incremental
// path writes afresh after ReplaceFile (writeIncrementalAnalysis,
// writeIncrementalReferences, AddGeneratedFrom, AddSchemaColumns). The v1
// path clears them by deleting the files row; the in-place path keeps the row
// and clears them itself. TestEveryFileChildTableIsClassified keeps this list
// complete.
var perFileTables = []string{
	"symbol_references", "file_imports", "table_accesses", "config_usages", "client_calls",
	"infra_units", "infra_keys", "infra_problems", "generated_from", "schema_columns",
	"file_hashes", "file_import_targets", "external_sites",
}

// inPlaceFault, when set, is called after the matched rows are updated and its
// error treated as the write's. Tests use it to force the UNIQUE fallback.
var inPlaceFault func() error

// replaceInPlace updates an existing file's rows in place. It reports false,
// with nothing written, when the file has no row yet or when the write failed
// a UNIQUE constraint (then rep.Fallback is set); the caller then deletes and
// inserts. Sets file.ID and every symbol's ID and FileID when it reports true.
func replaceInPlace(ctx context.Context, tx *sql.Tx, st *writerStmts, runID int64,
	file *model.File, symbols []model.Symbol, rep *ReplaceReport, out *replacedRows,
	keepGo bool, content string, hasContent bool) (bool, error) {
	var fileID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM files WHERE index_run_id = ? AND path = ?`,
		runID, file.Path).Scan(&fileID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the file row: %w", err)
	}
	saved := make([]int64, len(symbols))
	for i := range symbols {
		saved[i] = symbols[i].ID
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT replace_inplace`); err != nil {
		return false, fmt.Errorf("savepoint: %w", err)
	}
	var local ReplaceReport
	err = inPlaceRows(ctx, tx, st, runID, fileID, file, symbols, &local, out, keepGo, content, hasContent)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `RELEASE replace_inplace`); err != nil {
			return false, fmt.Errorf("release savepoint: %w", err)
		}
		file.ID = fileID
		if rep != nil {
			*rep = local
		}
		return true, nil
	}
	if _, rbErr := tx.ExecContext(ctx, `ROLLBACK TO replace_inplace`); rbErr != nil {
		return false, fmt.Errorf("%w (and rolling back: %w)", err, rbErr)
	}
	if _, relErr := tx.ExecContext(ctx, `RELEASE replace_inplace`); relErr != nil {
		return false, fmt.Errorf("release savepoint: %w", relErr)
	}
	if !isUniqueViolation(err) {
		return false, err
	}
	for i := range symbols {
		symbols[i].ID, symbols[i].FileID = saved[i], 0
	}
	*out = replacedRows{}
	if rep != nil {
		*rep = ReplaceReport{Fallback: true}
	}
	return false, nil
}

// isUniqueViolation: SQLite's UNIQUE constraint error, as modernc reports it.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

type sqlStep struct {
	what string
	q    string
	args []any
}

func inPlaceRows(ctx context.Context, tx *sql.Tx, st *writerStmts, runID, fileID int64,
	file *model.File, symbols []model.Symbol, rep *ReplaceReport, out *replacedRows,
	keepGo bool, content string, hasContent bool) error {
	stored, err := loadFileSymbols(ctx, tx, fileID)
	if err != nil {
		return err
	}
	// Rows with no key were derived by a resolver pass (file callers, mounted
	// routes). The pass that follows derives them again, as after v1.
	var old []model.Symbol
	var oldIDs, gone []int64
	for _, s := range stored {
		if !s.Key.Valid {
			gone = append(gone, s.ID)
			continue
		}
		old = append(old, s.Sym)
		oldIDs = append(oldIDs, s.ID)
	}
	m := MatchSymbols(file.Path, old, symbols)
	for _, i := range m.Removed {
		gone = append(gone, oldIDs[i])
	}
	var changed, keepVec []int64
	bodyOnly := 0
	for _, p := range m.Pairs {
		o, n := old[p[0]], symbols[p[1]]
		switch {
		case SignatureOf(o) != SignatureOf(n):
			// A hash not computed on either side (a row written before
			// symbols.sig_hash) compares as a change: unknown is not equal.
			changed = append(changed, oldIDs[p[0]])
		case o.SigHash != 0 && o.BodyHash != 0 && n.BodyHash != 0 && o.BodyHash != n.BodyHash:
			bodyOnly++
		}
		if Embeddable(symbols[p[1]].Kind) && sameEmbeddedText(old[p[0]], symbols[p[1]]) {
			keepVec = append(keepVec, oldIDs[p[0]])
		}
	}
	affected := append(append([]int64(nil), gone...), changed...)

	// Who loses an edge, read before anything is deleted.
	touching, err := evidenceFilesInto(ctx, tx, runID, file.Path, affected)
	if err != nil {
		return err
	}
	// The change and the names the file defined until now, as the delete path
	// records them, before any symbol goes.
	if err := queueFileChange(ctx, tx, runID, file.Path); err != nil {
		return err
	}
	if err := deleteDefinitionRows(ctx, tx, runID, file.Path); err != nil {
		return err
	}
	var kept []int64
	if keepGo && hasContent && file.Language == "go" {
		if kept, err = keepGoCompilerEdges(ctx, tx, runID, fileID, file.Path, content, affected); err != nil {
			return err
		}
	}
	keptJSON := jsonIDs(kept)
	affectedJSON, changedJSON, goneJSON := jsonIDs(affected), jsonIDs(changed), jsonIDs(gone)
	// The file's stored text (files_fts, its map row, file_blobs) stays when the
	// file's bytes are the ones it was stored from: a file read again only for
	// its event edges (pipeline withEventRereads) is unchanged on disk, and
	// deleting and re-tokenising its text bought nothing. Kept only when the
	// row's content hash equals the new one, the caller has text to store and
	// the file has a text row now, so a file that had none, or whose text is
	// no longer indexed, is handled as before. The kept text is what an
	// unchanged file that was not read again holds; the definition rows are
	// still rebuilt, since they hang on the symbols.
	keepText, err := storedTextIsCurrent(ctx, tx, fileID, file.ContentHash, hasContent)
	if err != nil {
		return err
	}
	out.textKept = keepText
	var steps []sqlStep
	if !keepText {
		steps = append(steps,
			sqlStep{"delete fts rows", `DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`, []any{fileID}},
			sqlStep{"delete fts map", `DELETE FROM files_fts_map WHERE file_id = ?`, []any{fileID}},
			sqlStep{"delete file text", `DELETE FROM file_blobs WHERE file_id = ?`, []any{fileID}},
		)
	}
	steps = append(steps, []sqlStep{
		{"delete edges evidenced by file", `
			DELETE FROM edges WHERE ` + store.EdgeAtFile("", "?1", "?2") + `
			   AND id NOT IN (SELECT value FROM json_each(?3))`, []any{runID, file.Path, keptJSON}},
		{"delete edges of changed signatures", `
			DELETE FROM edges WHERE index_run_id = ?
			   AND (src_id IN (SELECT value FROM json_each(?)) OR dst_id IN (SELECT value FROM json_each(?)))`,
			[]any{runID, changedJSON, changedJSON}},
		// A withdrawal records what the resolver claimed about text that is
		// gone; the cascade of a deleted symbol would take it, and a kept
		// symbol keeps no claim about old text.
		{"delete withdrawals evidenced by file", `DELETE FROM edge_withdrawals WHERE index_run_id = ? AND evidence_file = ?`, []any{runID, file.Path}},
		{"delete withdrawals of changed signatures", `
			DELETE FROM edge_withdrawals WHERE index_run_id = ?
			   AND (src_id IN (SELECT value FROM json_each(?)) OR dst_id IN (SELECT value FROM json_each(?)))`,
			[]any{runID, changedJSON, changedJSON}},
		// Same reset as deleteFileRows, for the same reason (see there), over
		// the symbols that go or whose signature changed.
		{"un-resolve references", `
			UPDATE symbol_references
			   SET resolution = 'pending', resolved_symbol_id = NULL,
			       resolution_source = '', prior_resolution = ''
			 WHERE resolved_symbol_id IN (SELECT value FROM json_each(?))`, []any{affectedJSON}},
		{"delete test coverage", `DELETE FROM symbol_coverage WHERE symbol_id IN (SELECT id FROM symbols WHERE file_id = ?)`, []any{fileID}},
		{"delete compiler coverage", `DELETE FROM compiler_coverage WHERE file_id = ?`, []any{fileID}},
	}...)
	for _, t := range perFileTables {
		steps = append(steps, sqlStep{"clear " + t, `DELETE FROM ` + t + ` WHERE file_id = ?`, []any{fileID}})
	}
	steps = append(steps,
		sqlStep{"delete removed symbols", `DELETE FROM symbols WHERE id IN (SELECT value FROM json_each(?))`, []any{goneJSON}},
		sqlStep{"update file", `
			UPDATE files SET language = ?, content_hash = ?, size_bytes = ?, mod_time_unix = ?,
			       parse_status = ?, parse_error = ?, detected_by = ?, extractor_version = ?
			 WHERE id = ?`,
			[]any{file.Language, file.ContentHash, file.SizeBytes, file.ModTimeUnix,
				defaultParseStatus(file.ParseStatus), nullString(file.ParseError), file.DetectedBy,
				file.ExtractorVersion, fileID}},
	)
	// The vectors of symbols whose embedded text is unchanged stay; the rest go.
	res, err := tx.ExecContext(ctx, `
		DELETE FROM symbol_embeddings
		 WHERE symbol_id IN (SELECT id FROM symbols WHERE file_id = ?)
		   AND symbol_id NOT IN (SELECT value FROM json_each(?))`, fileID, jsonIDs(keepVec))
	if err != nil {
		return fmt.Errorf("delete vectors: %w", err)
	}
	removedVectors, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete vectors: %w", err)
	}
	// Kept means a vector is still there, not only that the text is the same:
	// an unchanged symbol that never got one (an interrupted embedding) is
	// filled in below like a changed one.
	keptVec, err := keptVectorIDs(ctx, tx, keepVec)
	if err != nil {
		return err
	}
	for _, s := range steps {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return fmt.Errorf("%s: %w", s.what, err)
		}
	}

	// Matched rows, in two phases: first out of the way of every UNIQUE index
	// (a negative start line and no key are never taken), then to their final
	// values, so two kept symbols that swap lines or keys never collide.
	// Each statement is prepared once for all the pairs: modernc compiles a
	// statement again on every ExecContext, and a file keeps most of its
	// symbols on an edit.
	var park, update *sql.Stmt
	if len(m.Pairs) > 0 {
		if park, err = tx.PrepareContext(ctx,
			`UPDATE symbols SET start_line = -id, stable_key = NULL WHERE id = ?`); err != nil {
			return fmt.Errorf("prepare park symbol: %w", err)
		}
		defer func() { _ = park.Close() }()
		if update, err = tx.PrepareContext(ctx, `
			UPDATE symbols SET kind = ?, name = ?, fqn = ?, start_line = ?, start_col = ?, end_line = ?, end_col = ?,
			       signature = ?, doc = ?, exported = ?, confidence = ?, source = ?, param_count = ?,
			       return_type = ?, flags = ?, stable_key = ?, sig_hash = ?, body_hash = ?
			 WHERE id = ?`); err != nil {
			return fmt.Errorf("prepare update symbol: %w", err)
		}
		defer func() { _ = update.Close() }()
	}
	for _, p := range m.Pairs {
		if _, err := park.ExecContext(ctx, oldIDs[p[0]]); err != nil {
			return fmt.Errorf("park symbol %d: %w", oldIDs[p[0]], err)
		}
	}
	keys := StableKeys(file.Path, symbols)
	realID := map[int64]int64{}
	for _, p := range m.Pairs {
		s, id := &symbols[p[1]], oldIDs[p[0]]
		if _, err := update.ExecContext(ctx,
			string(s.Kind), s.Name, s.FQN, s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(redactSymbolText(s.Signature)), nullString(redactSymbolText(s.Doc)), boolToInt(s.Exported),
			string(s.Confidence), string(s.Source),
			int(s.ParamCount), s.ReturnType, s.Flags(), nullString(keys[p[1]]),
			nullHash(s.SigHash), nullHash(s.BodyHash), id); err != nil {
			return fmt.Errorf("update symbol %q: %w", s.FQN, err)
		}
		if s.ID < 0 {
			realID[s.ID] = id
		}
		s.ID, s.FileID = id, fileID
	}
	if inPlaceFault != nil {
		if err := inPlaceFault(); err != nil {
			return err
		}
	}
	for _, i := range m.Added {
		s := &symbols[i]
		res, err := st.symbol.ExecContext(ctx,
			runID, fileID, string(s.Kind), s.Name, s.FQN,
			s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(redactSymbolText(s.Signature)), nullString(redactSymbolText(s.Doc)), boolToInt(s.Exported),
			string(s.Confidence), string(s.Source), int(s.ParamCount), s.ReturnType, s.Flags(),
			nullString(keys[i]), namefold.Fold(s.Name), nullHash(s.SigHash), nullHash(s.BodyHash))
		if err != nil {
			return fmt.Errorf("insert symbol %q: %w", s.FQN, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("read symbol id: %w", err)
		}
		if s.ID < 0 {
			realID[s.ID] = id
		}
		s.ID, s.FileID = id, fileID
	}
	// The figures and rollups the files triggers would have invalidated.
	if _, err := tx.ExecContext(ctx,
		`UPDATE run_stats SET valid = 0 WHERE index_run_id = ? AND valid = 1`, runID); err != nil {
		return fmt.Errorf("invalidate run stats: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM index_runs WHERE id = ? AND committed = 1)`,
		runID, fileID, runID); err != nil {
		return fmt.Errorf("mark rollup dirty: %w", err)
	}
	*rep = ReplaceReport{Kept: len(m.Pairs), Removed: len(m.Removed), Added: len(m.Added), BodyOnly: bodyOnly,
		Touching: touching, KeptCompilerEdges: kept}
	out.removedVectors, out.realID, out.keptVectors = removedVectors, realID, keptVec
	return nil
}

// storedTextIsCurrent reports whether the file's stored text was stored from
// the bytes whose hash is contentHash, so an in-place replace that would store
// the same text again can keep it: the caller has text to store (hasContent),
// the hash is known, it equals the file row's, and the file has a text row.
// The text is the redacted, searchable form of the bytes, a function of them,
// and an unchanged file not read again keeps the same rows.
func storedTextIsCurrent(ctx context.Context, tx *sql.Tx, fileID int64, contentHash string, hasContent bool) (bool, error) {
	if !hasContent || contentHash == "" {
		return false, nil
	}
	var stored string
	var mapped bool
	if err := tx.QueryRowContext(ctx, `
		SELECT content_hash, EXISTS (SELECT 1 FROM files_fts_map WHERE file_id = ?1)
		  FROM files WHERE id = ?1`, fileID).Scan(&stored, &mapped); err != nil {
		return false, fmt.Errorf("read the stored content hash: %w", err)
	}
	return mapped && stored == contentHash, nil
}

// keptVectorIDs is the ids among ids that hold a row in symbol_embeddings.
func keptVectorIDs(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64]bool, error) {
	kept := map[int64]bool{}
	if len(ids) == 0 {
		return kept, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT symbol_id FROM symbol_embeddings
		 WHERE symbol_id IN (SELECT value FROM json_each(?))`, jsonIDs(ids))
	if err != nil {
		return nil, fmt.Errorf("read kept vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read kept vectors: %w", err)
		}
		kept[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read kept vectors: %w", err)
	}
	return kept, nil
}

// sameEmbeddedText reports whether a stored symbol and its replacement embed the
// same text: kind, name and qualified name equal, and the stored (redacted)
// signature and doc equal the replacement's after redactSymbolText. The path is
// the file's and does not change in place; lines are not embedded.
func sameEmbeddedText(stored, next model.Symbol) bool {
	return stored.Kind == next.Kind && stored.Name == next.Name && stored.FQN == next.FQN &&
		stored.Signature == redactSymbolText(next.Signature) && stored.Doc == redactSymbolText(next.Doc)
}

// evidenceFilesInto is the files other than path whose edges have an endpoint
// in ids, sorted.
func evidenceFilesInto(ctx context.Context, tx *sql.Tx, runID int64, path string, ids []int64) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	js := jsonIDs(ids)
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT evidence_file FROM edges_v
		 WHERE index_run_id = ? AND evidence_file <> ?
		   AND (src_id IN (SELECT value FROM json_each(?)) OR dst_id IN (SELECT value FROM json_each(?)))`,
		runID, path, js, js)
	if err != nil {
		return nil, fmt.Errorf("files evidencing edges into the file: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	slices.Sort(out)
	return out, rows.Err()
}

// keptCompilerEdgesSQL lists one file's compiler edges whose endpoints are
// not in the affected ids. Its arguments: run, file id, path, affected ids
// twice (JSON arrays). The edges come from idx_edges_compiler by the file's
// id: a file that is indexed has no edge evidenced by its path alone, since
// indexing it deleted those.
const keptCompilerEdgesSQL = `
		SELECT id, evidence_line FROM edges_v
		 WHERE id IN (SELECT id FROM edges
		               WHERE index_run_id = ? AND evidence_file_id = ? AND source_id = 1)
		   AND evidence_file = ?
		   AND src_id NOT IN (SELECT value FROM json_each(?))
		   AND dst_id NOT IN (SELECT value FROM json_each(?))`

// keepGoCompilerEdges keeps the file's compiler edges whose line survived the
// edit and whose endpoints are kept with an unchanged signature, moves them
// to their new lines (in two phases, past the UNIQUE key), and clears their
// prior claim so the heuristic pass that follows records its own (see
// insertEdgesSQL). Returns the kept edge ids.
func keepGoCompilerEdges(ctx context.Context, tx *sql.Tx, runID, fileID int64, path, content string,
	affected []int64) ([]int64, error) {
	var old string
	err := tx.QueryRowContext(ctx, `
		SELECT gl_file_blob(fb.zstd, fb.raw_len) FROM files_fts JOIN files_fts_map m ON m.fts_rowid = files_fts.rowid
		 JOIN file_blobs fb ON fb.file_id = m.file_id
		 WHERE m.file_id = ?`, fileID).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the file's previous text: %w", err)
	}
	lm := NewLineMap(old, content)
	aff := jsonIDs(affected)
	rows, err := tx.QueryContext(ctx, keptCompilerEdgesSQL, runID, fileID, path, aff, aff)
	if err != nil {
		return nil, fmt.Errorf("read the file's compiler edges: %w", err)
	}
	type move struct {
		id   int64
		line int
	}
	var moves []move
	for rows.Next() {
		var id int64
		var line int
		if err := rows.Scan(&id, &line); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if nl := lm.Map(line); nl > 0 {
			moves = append(moves, move{id, nl})
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(moves) == 0 {
		return nil, nil
	}
	// Prepared once for every edge: modernc compiles a statement again on
	// every ExecContext.
	park, err := tx.PrepareContext(ctx, `UPDATE edges SET evidence_line = -id WHERE id = ?`)
	if err != nil {
		return nil, fmt.Errorf("prepare park edge: %w", err)
	}
	defer func() { _ = park.Close() }()
	moveStmt, err := tx.PrepareContext(ctx, `
		UPDATE edges SET evidence_line = ?, prior_confidence = '', prior_source = '' WHERE id = ?`)
	if err != nil {
		return nil, fmt.Errorf("prepare move edge: %w", err)
	}
	defer func() { _ = moveStmt.Close() }()
	var kept []int64
	for _, mv := range moves {
		if _, err := park.ExecContext(ctx, mv.id); err != nil {
			return nil, fmt.Errorf("park edge %d: %w", mv.id, err)
		}
	}
	for _, mv := range moves {
		if _, err := moveStmt.ExecContext(ctx, mv.line, mv.id); err != nil {
			return nil, fmt.Errorf("move edge %d: %w", mv.id, err)
		}
		kept = append(kept, mv.id)
	}
	return kept, nil
}
