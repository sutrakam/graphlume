package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// CommentEdit is an edit that changed a file's comments and nothing else, as
// pipeline/commentedit.go established: every row the file has stays true once
// its line numbers follow the text.
type CommentEdit struct {
	// File is the file's new row: hash, size and time.
	File model.File
	// OldHash is the content hash of the text the edit was compared with. The
	// index must still hold it.
	OldHash string
	// Lines maps every line of the old text that holds code to its line in the
	// new text.
	Lines map[int]int
	// Symbols are the file's definitions as read from the new text, and OldLines
	// the line each of them started at before.
	Symbols  []model.Symbol
	OldLines []int
	// DocChanged and BodyChanged say which of them have new comment text, in
	// their documentation and in what follows their declaration.
	DocChanged, BodyChanged []bool
	// Content is the new text to search, already redacted.
	Content string
}

// linedTable is a table whose rows say where in a file they were read.
type linedTable struct {
	name string
	// at selects one file's rows; ?1 is the run, ?2 the file's id, ?3 its path.
	at string
	// key is the line column a UNIQUE index covers, moved in two steps so two
	// rows that trade places never meet. The others are moved with it.
	key    string
	others []string
}

// linedTables is every table with a line of a source file in it, for
// ApplyCommentEdit to move. TestEveryLineColumnMovesWithAComment keeps it
// complete.
var linedTables = []linedTable{
	{"symbols", "file_id = ?2", "start_line", []string{"end_line"}},
	{"symbol_references", "file_id = ?2", "start_line", []string{"end_line", "value_line"}},
	{"edges", store.EdgeAtFile("", "?1", "?3"), "evidence_line", nil},
	{"edge_withdrawals", "index_run_id = ?1 AND evidence_file = ?3", "evidence_line", nil},
	{"external_sites", "file_id = ?2", "line", nil},
	{"file_imports", "file_id = ?2", "start_line", nil},
	{"table_accesses", "file_id = ?2", "start_line", nil},
	{"config_usages", "file_id = ?2", "start_line", nil},
	{"client_calls", "file_id = ?2", "start_line", nil},
	{"schema_columns", "file_id = ?2", "start_line", nil},
	{"route_guards", "index_run_id = ?1 AND file_path = ?3", "line", nil},
}

// lineShift is a run of lines that moved by the same amount: from is the first
// of them in the old text.
type lineShift struct{ from, by int }

// shiftsOf reduces a line map to the places where the distance changes.
func shiftsOf(lines map[int]int) []lineShift {
	olds := make([]int, 0, len(lines))
	for l := range lines {
		olds = append(olds, l)
	}
	slices.Sort(olds)
	var out []lineShift
	by := 0
	for _, l := range olds {
		if d := lines[l] - l; d != by {
			by = d
			out = append(out, lineShift{l, d})
		}
	}
	return out
}

// moved is the SQL expression for col's line in the new text.
func moved(col string, shifts []lineShift) string {
	var b strings.Builder
	b.WriteString(col + " + CASE")
	for i := len(shifts) - 1; i >= 0; i-- {
		b.WriteString(" WHEN " + col + " >= " + strconv.Itoa(shifts[i].from) + " THEN " + strconv.Itoa(shifts[i].by))
	}
	b.WriteString(" ELSE 0 END")
	return b.String()
}

// ApplyCommentEdit brings a file's rows to its new text without replacing
// them: their lines move, the comment text is taken anew, and every edge,
// outcome and id stays. It reports false, with nothing written, when the index
// does not hold what the edit was compared with or has a row on a line the edit
// does not account for; the caller then replaces the file.
func (r *Registry) ApplyCommentEdit(ctx context.Context, runID int64, e CommentEdit) (bool, error) {
	applied := false
	fail := func(err error) (bool, error) {
		return false, fmt.Errorf("registry: comment edit of %s: %w", e.File.Path, err)
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()
	// First, so the write lock is held before anything is read; see replaceFileTx.
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return fail(err)
	}
	if applied, err = applyCommentEditTx(ctx, tx, runID, e); err != nil || !applied {
		if err != nil {
			return fail(err)
		}
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return true, nil
}

func applyCommentEditTx(ctx context.Context, tx *sql.Tx, runID int64, e CommentEdit) (bool, error) {
	var fileID int64
	var version string
	err := tx.QueryRowContext(ctx, `
		SELECT id, extractor_version FROM files
		 WHERE index_run_id = ? AND path = ? AND content_hash = ? AND language = ? AND detected_by = ?
		   AND parse_status = 'ok' AND parse_error IS NULL`,
		runID, e.File.Path, e.OldHash, e.File.Language, e.File.DetectedBy).Scan(&fileID, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the file row: %w", err)
	}
	if version != extractorVersionOf(e.File.Language, e.File.Path) {
		return false, nil
	}
	shifts := shiftsOf(e.Lines)
	if len(shifts) > 0 {
		if ok, err := everyLineKnown(ctx, tx, runID, fileID, e); err != nil || !ok {
			return false, err
		}
	}
	ids, err := symbolIDsByPlace(ctx, tx, fileID)
	if err != nil {
		return false, err
	}
	for i := range e.Symbols {
		id, ok := ids[symbolPlace{e.Symbols[i].FQN, e.OldLines[i]}]
		if !ok {
			return false, nil
		}
		e.Symbols[i].ID, e.Symbols[i].FileID = id, fileID
	}

	// The definition rows hang on the symbols and hold their text.
	if err := deleteDefinitionRows(ctx, tx, runID, e.File.Path); err != nil {
		return false, err
	}
	if len(shifts) > 0 {
		for _, t := range linedTables {
			if err := moveLines(ctx, tx, t, runID, fileID, e.File.Path, shifts); err != nil {
				return false, err
			}
		}
	}
	for i, s := range e.Symbols {
		if e.DocChanged[i] {
			if _, err := tx.ExecContext(ctx, `UPDATE symbols SET doc = ? WHERE id = ?`,
				nullString(redactSymbolText(s.Doc)), s.ID); err != nil {
				return false, fmt.Errorf("update documentation of %q: %w", s.FQN, err)
			}
		}
		if e.BodyChanged[i] {
			if _, err := tx.ExecContext(ctx, `UPDATE symbols SET body_hash = ? WHERE id = ?`,
				nullHash(s.BodyHash), s.ID); err != nil {
				return false, fmt.Errorf("update body of %q: %w", s.FQN, err)
			}
		}
	}
	for _, q := range []struct {
		what, sql string
		args      []any
	}{
		{"delete fts rows", `DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`, []any{fileID}},
		{"delete fts map", `DELETE FROM files_fts_map WHERE file_id = ?`, []any{fileID}},
		{"delete file text", `DELETE FROM file_blobs WHERE file_id = ?`, []any{fileID}},
		// Measured on lines of the old text, as every other way of taking an
		// edit in treats it.
		{"delete test coverage", `DELETE FROM symbol_coverage WHERE symbol_id IN (SELECT id FROM symbols WHERE file_id = ?)`, []any{fileID}},
		{"update file", `UPDATE files SET content_hash = ?, size_bytes = ?, mod_time_unix = ? WHERE id = ?`,
			[]any{e.File.ContentHash, e.File.SizeBytes, e.File.ModTimeUnix, fileID}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return false, fmt.Errorf("%s: %w", q.what, err)
		}
	}
	st, err := prepareWriterStmts(ctx, tx)
	if err != nil {
		return false, err
	}
	text := searchableText(e.Content)
	if err := writeFileFTS(e.File.Path, text, "",
		func(p, c, x string) (sql.Result, error) { return st.fts.ExecContext(ctx, p, c, x) },
		func(rowid int64) error { _, err := st.ftsMap.ExecContext(ctx, rowid, fileID); return err }); err != nil {
		return false, fmt.Errorf("index text: %w", err)
	}
	if err := storeFileBlob(ctx, st.fileBlob, fileID, text); err != nil {
		return false, err
	}
	if err := insertDefinitionTexts(ctx, st.defs, text, DefinitionSpansOf(e.Symbols)); err != nil {
		return false, err
	}
	return true, noteParseClock(ctx, tx, e.File.Path, e.File.ContentHash, 0)
}

// everyLineKnown reports whether each line the file's rows name is one the
// edit maps. Line 0 stands for no line, and line 1 of a row about the file
// itself for the file.
func everyLineKnown(ctx context.Context, tx *sql.Tx, runID, fileID int64, e CommentEdit) (bool, error) {
	known := func(line int) bool {
		_, ok := e.Lines[line]
		return ok || line == 0
	}
	for _, t := range linedTables {
		for _, col := range append([]string{t.key}, t.others...) {
			where := t.at
			if t.name == "symbols" {
				where += " AND kind <> '" + FileCallerKind + "'"
			}
			rows, err := tx.QueryContext(ctx,
				"SELECT DISTINCT "+col+" FROM "+t.name+" WHERE "+where, //nolint:gosec // G202: constants from linedTables
				runID, fileID, e.File.Path)
			if err != nil {
				return false, fmt.Errorf("lines of %s: %w", t.name, err)
			}
			ok := true
			for ok && rows.Next() {
				var line int
				if err := rows.Scan(&line); err != nil {
					_ = rows.Close()
					return false, fmt.Errorf("lines of %s: %w", t.name, err)
				}
				ok = known(line)
			}
			err = rows.Err()
			_ = rows.Close()
			if err != nil || !ok {
				return false, err
			}
		}
	}
	return true, nil
}

// pastEveryLine is added to the lines of rows on their way to a new line. No
// file that is indexed has so many, so they meet no row that has yet to move,
// and a CHECK that a line is not negative or an end not before its start holds
// throughout.
const pastEveryLine = 1 << 40

// moveLines moves one table's rows for the file, first past every line and
// then to where they go.
func moveLines(ctx context.Context, tx *sql.Tx, t linedTable, runID, fileID int64, path string, shifts []lineShift) error {
	first := strconv.Itoa(shifts[0].from)
	where := " WHERE " + t.at
	touched := t.key + " >= " + first
	past := strconv.FormatInt(pastEveryLine, 10)
	set := t.key + " = " + past + " + " + moved(t.key, shifts)
	back := t.key + " = " + t.key + " - " + past
	for _, col := range t.others {
		set += ", " + col + " = " + past + " + " + moved(col, shifts)
		back += ", " + col + " = " + col + " - " + past
		touched += " OR " + col + " >= " + first
	}
	if t.name == "symbols" {
		// The row that stands for the file is at line 1 whatever is there.
		where += " AND kind <> '" + FileCallerKind + "'"
	}
	for _, q := range []string{
		"UPDATE " + t.name + " SET " + set + where + " AND (" + touched + ")",
		"UPDATE " + t.name + " SET " + back + where + " AND " + t.key + " >= " + past,
	} {
		if _, err := tx.ExecContext(ctx, q, runID, fileID, path); err != nil {
			return fmt.Errorf("move the lines of %s: %w", t.name, err)
		}
	}
	return nil
}

// symbolPlace names one of a file's symbols as its UNIQUE index does.
type symbolPlace struct {
	fqn  string
	line int
}

func symbolIDsByPlace(ctx context.Context, tx *sql.Tx, fileID int64) (map[symbolPlace]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, fqn, start_line FROM symbols WHERE file_id = ?`, fileID)
	if err != nil {
		return nil, fmt.Errorf("read the file's symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[symbolPlace]int64{}
	for rows.Next() {
		var id int64
		var p symbolPlace
		if err := rows.Scan(&id, &p.fqn, &p.line); err != nil {
			return nil, fmt.Errorf("read the file's symbols: %w", err)
		}
		out[p] = id
	}
	return out, rows.Err()
}
