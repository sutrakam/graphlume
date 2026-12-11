package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/search"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ReplaceOption tunes ReplaceFile.
type ReplaceOption func(*replaceOpts)

type replaceOpts struct {
	content        string
	hasContent     bool
	allowCommitted bool
	vectors        VectorWriter
	stableIdentity bool
	keepGoCompiler bool
	report         *ReplaceReport
	hashes         FileHashes
	hasHashes      bool
}

// WithContent supplies the file's text so its full-text rows are rebuilt.
//
// Without it ReplaceFile still deletes the file's stale FTS rows — leaving them
// would make search return hits against source that no longer exists — but it
// cannot repopulate them, so the file drops out of search until the next full
// index. Watchers that have the bytes in hand should always pass this.
func WithContent(text string) ReplaceOption {
	return func(o *replaceOpts) { o.content, o.hasContent = text, true }
}

// ReplaceFile atomically swaps one file's contribution to a staging run.
//
// This is the incremental path: one file changed on disk, so everything that
// file previously contributed must go and be replaced, in a single transaction.
// Either the whole file's new state lands or none of it does; a half-replaced
// file would be a graph containing symbols from one revision and edges from
// another.
//
// Stale-edge removal is the subtle part, and there are two distinct kinds of
// staleness:
//
//   - Edges *incident* to the file's symbols. Deleting the old file row
//     cascades to its symbols, which cascades to every edge whose src or dst
//     was one of them. This catches inbound edges as well as outbound.
//
//   - Edges *produced by parsing* the file, whose endpoints both live
//     elsewhere — an import wiring two other modules together, say. Nothing
//     cascades to those, and they would survive as claims sourced from a
//     version of the file that no longer exists. They are identified by
//     evidence_file and deleted explicitly. This is why evidence is not
//     decoration: it is also the ownership record that makes incremental
//     update correct.
//
// Note the deliberate asymmetry: inbound edges from *other* files into this
// file's symbols are deleted and not recreated here, because only the resolver
// that reparsed those other files can know whether they still point anywhere.
// Dropping a real edge degrades recall; keeping one that points at a deleted
// symbol corrupts the graph.
//
// Symbol identity for edges: the caller cannot know the rowids of symbols that
// do not exist yet, so symbols in the replacement set are addressed by a
// caller-assigned negative placeholder in Symbol.ID, and edges referring to
// those placeholders are remapped to the real rowids. A positive SrcID/DstID is
// taken as an existing rowid in this run and used as-is.
func prepareReplace(
	file *model.File,
	symbols []model.Symbol,
	edges []model.Edge,
	opts []ReplaceOption,
) (replaceOpts, map[int64]int, error) {
	if file == nil || file.Path == "" {
		return replaceOpts{}, nil, errors.New("registry: ReplaceFile: file path must be set")
	}
	var o replaceOpts
	for _, opt := range opts {
		opt(&o)
	}

	// Validate everything before touching the database. A rejected edge should
	// leave the previous state of the file intact, not a hole where it was.
	for i := range symbols {
		if err := validateReplacementSymbol(&symbols[i]); err != nil {
			return replaceOpts{}, nil, err
		}
	}
	placeholders := map[int64]int{}
	for i := range symbols {
		if symbols[i].ID < 0 {
			if _, dup := placeholders[symbols[i].ID]; dup {
				return replaceOpts{}, nil, fmt.Errorf("registry: ReplaceFile: duplicate placeholder id %d", symbols[i].ID)
			}
			placeholders[symbols[i].ID] = i
		}
	}
	for i := range edges {
		// Invariant 1: no edge reaches storage without passing Validate. Run it
		// on the caller's placeholder ids too — Validate only rejects zero ids,
		// and every other check (kind, confidence, exact-implies-compiler) is
		// independent of how the endpoints are addressed.
		if err := edges[i].Validate(); err != nil {
			return replaceOpts{}, nil, fmt.Errorf("registry: ReplaceFile: %w", err)
		}
		if edges[i].SrcID < 0 {
			if _, ok := placeholders[edges[i].SrcID]; !ok {
				return replaceOpts{}, nil, fmt.Errorf("registry: ReplaceFile: edge src placeholder %d has no symbol", edges[i].SrcID)
			}
		}
		if edges[i].DstID < 0 {
			if _, ok := placeholders[edges[i].DstID]; !ok {
				return replaceOpts{}, nil, fmt.Errorf("registry: ReplaceFile: edge dst placeholder %d has no symbol", edges[i].DstID)
			}
		}
	}
	return o, placeholders, nil
}

func (r *Registry) ReplaceFile(
	ctx context.Context,
	runID int64,
	file *model.File,
	symbols []model.Symbol,
	edges []model.Edge,
	opts ...ReplaceOption,
) error {
	o, placeholders, err := prepareReplace(file, symbols, edges, opts)
	if err != nil {
		return err
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: begin: %w", file.Path, err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.replaceFileTx(ctx, tx, runID, file, symbols, edges, o, placeholders); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: commit: %w", file.Path, err)
	}
	return nil
}

func (r *Registry) replaceFileTx(
	ctx context.Context,
	tx *sql.Tx,
	runID int64,
	file *model.File,
	symbols []model.Symbol,
	edges []model.Edge,
	o replaceOpts,
	placeholders map[int64]int,
) error {

	// The first statement writes, so the transaction holds SQLite's write
	// lock before it reads anything it relies on. A transaction that reads
	// first and writes second fails at once with SQLITE_BUSY_SNAPSHOT when
	// another connection commits in between, and busy_timeout cannot help;
	// one that writes first waits for the other writer instead.
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: bump mutation_seq: %w", file.Path, err)
	}

	var committed int
	err := tx.QueryRowContext(ctx, `SELECT committed FROM index_runs WHERE id = ?`, runID).Scan(&committed)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, ErrRunNotFound)
	}
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: read run: %w", file.Path, err)
	}
	if committed == 1 && !o.allowCommitted {
		// Full indexing must never mutate the live run: that is what the
		// two-phase swap exists for, and an interrupted full index has to
		// leave the previous revision untouched.
		//
		// Incremental indexing opts in with AllowCommittedRun, which trades
		// cross-file consistency during a pass for update cost proportional to
		// what changed. See inplace.go for why that trade is the right one and
		// what it does not give up (per-file atomicity is preserved).
		return fmt.Errorf("registry: ReplaceFile %q: run %d is committed and is not writable "+
			"(pass registry.AllowCommittedRun() for incremental updates)", file.Path, runID)
	}

	meta, err := readSemanticMeta(ctx, tx)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	// The file's vectors before its rows go: a new symbol with an old one's
	// qualified name and text takes its vector rather than being embedded
	// again.
	priorVectors, err := fileVectors(ctx, tx, meta, runID, file.Path, o.vectors)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	// Callers in other files whose callee this write renames or removes: their
	// embedded text lists the callee's name (see EmbeddingSource.Callees).
	staleCallers, err := callersOfGoneNames(ctx, tx, meta, runID, file.Path, symbols)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	st, err := prepareWriterStmts(ctx, tx)
	if err != nil {
		return err
	}
	file.ExtractorVersion = extractorVersionOf(file.Language)
	var rows replacedRows
	done := false
	if o.stableIdentity {
		if done, err = replaceInPlace(ctx, tx, st, runID, file, symbols, o.report, &rows, o.keepGoCompiler, o.content, o.hasContent); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
		}
	}
	if !done {
		if err := replaceByDelete(ctx, tx, st, runID, file, symbols, &rows); err != nil {
			return err
		}
		if o.report != nil {
			o.report.Added = len(symbols)
		}
	}
	removedVectors, realID := rows.removedVectors, rows.realID
	fileID := file.ID
	if o.hasHashes {
		if err := writeFileHashes(ctx, tx, runID, file.ID, o.hashes); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
		}
	}

	for i := range edges {
		e := &edges[i]
		src, dst := e.SrcID, e.DstID
		if id, ok := realID[src]; ok {
			src = id
		}
		if id, ok := realID[dst]; ok {
			dst = id
		}
		if err := st.ensureEdgeNames(ctx, string(e.Kind), string(e.Evidence.Source)); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: insert edge %s: %w", file.Path, e.Kind, err)
		}
		if _, err := st.edge.ExecContext(ctx,
			runID, src, dst, string(e.Kind), string(e.Confidence),
			e.Evidence.FilePath, e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col,
			string(e.Evidence.Source), nullString(e.Evidence.Detail)); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: insert edge %s: %w", file.Path, e.Kind, err)
		}
		e.SrcID, e.DstID, e.IndexRunID = src, dst, runID
	}

	if o.hasContent {
		o.content = searchableText(o.content)
		if !rows.textKept {
			res, err := st.fts.ExecContext(ctx, file.Path, o.content, search.ExpandIdentifiers(o.content))
			if err != nil {
				return fmt.Errorf("registry: ReplaceFile %q: index text: %w", file.Path, err)
			}
			rowid, err := res.LastInsertId()
			if err != nil {
				return fmt.Errorf("registry: ReplaceFile %q: read fts rowid: %w", file.Path, err)
			}
			if _, err := st.ftsMap.ExecContext(ctx, rowid, fileID); err != nil {
				return fmt.Errorf("registry: ReplaceFile %q: map fts row: %w", file.Path, err)
			}
			if err := storeFileBlob(ctx, st.fileBlob, fileID, o.content); err != nil {
				return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
			}
		}
		if err := insertDefinitionTexts(ctx, st.defs, o.content, DefinitionSpansOf(symbols)); err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
		}
	}

	// The new symbols' vectors, in this transaction, so no reader sees the
	// file's symbols without them; and the meta follows what changed.
	addedVectors, err := writeFileVectors(ctx, tx, meta, runID, file.Path, symbols, priorVectors, o.vectors, rows.keptVectors)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	if err := noteVectorChange(ctx, tx, meta, runID, removedVectors, addedVectors); err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	// After the note above: it records the meta this read starts from.
	if err := dropChangedVectors(ctx, tx, staleCallers); err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}

	return nil
}

// replacedRows is what both ways of replacing a file's rows hand the shared
// tail of replaceFileTx: the vectors that went, each placeholder's row id, and
// the symbols whose vector an in-place update kept.
type replacedRows struct {
	removedVectors int64
	realID         map[int64]int64
	keptVectors    map[int64]bool // symbol ids whose vector stayed in place
	// textKept: the in-place path kept the file's stored text, which is
	// already the text the caller supplied (storedTextIsCurrent).
	textKept bool
}

// replaceByDelete is the original replacement: delete the file row (its
// cascade takes every symbol, incident edge and per-file row) and insert it
// and its symbols afresh. Sets file.ID and every symbol's ID and FileID.
func replaceByDelete(ctx context.Context, tx *sql.Tx, st *writerStmts, runID int64,
	file *model.File, symbols []model.Symbol, out *replacedRows) error {
	removedVectors, err := deleteFileRows(ctx, tx, runID, file.Path)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: %w", file.Path, err)
	}
	res, err := st.file.ExecContext(ctx, runID, file.Path, file.Language, file.ContentHash,
		file.SizeBytes, file.ModTimeUnix, defaultParseStatus(file.ParseStatus), nullString(file.ParseError),
		file.DetectedBy, file.ExtractorVersion)
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: insert file: %w", file.Path, err)
	}
	fileID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: read file id: %w", file.Path, err)
	}
	file.ID = fileID
	// The new file row is a file the rollup has not seen. The triggers record
	// it only through a symbol or an edge, so a file left with neither (every
	// definition removed) would keep no dep_file_dirs row, which a clean build
	// writes for every file with a path. replaceInPlace records its file the
	// same way.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
		SELECT ?, ? WHERE EXISTS (SELECT 1 FROM index_runs WHERE id = ? AND committed = 1)`,
		runID, fileID, runID); err != nil {
		return fmt.Errorf("registry: ReplaceFile %q: mark rollup dirty: %w", file.Path, err)
	}
	keys := StableKeys(file.Path, symbols)
	realID := map[int64]int64{}
	for i := range symbols {
		s := &symbols[i]
		placeholder := s.ID
		res, err := st.symbol.ExecContext(ctx,
			runID, fileID, string(s.Kind), s.Name, s.FQN,
			s.Range.Start.Line, s.Range.Start.Col, s.Range.End.Line, s.Range.End.Col,
			nullString(redactSymbolText(s.Signature)), nullString(redactSymbolText(s.Doc)), boolToInt(s.Exported),
			string(s.Confidence), string(s.Source), int(s.ParamCount), s.ReturnType, s.Flags(),
			nullString(keys[i]), store.FoldName(s.Name), nullHash(s.SigHash), nullHash(s.BodyHash))
		if err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: insert symbol %q: %w", file.Path, s.FQN, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("registry: ReplaceFile %q: read symbol id: %w", file.Path, err)
		}
		s.ID, s.FileID = id, fileID
		if placeholder < 0 {
			realID[placeholder] = id
		}
	}
	out.removedVectors, out.realID = removedVectors, realID
	return nil
}

// deleteFileRows removes one file's previous contribution to a run: its FTS
// rows, the edges it produced with endpoints elsewhere, and the file row itself
// (whose cascade takes the symbols, and through them every incident edge and
// every vector). It returns how many vectors went, for the caller to record
// in semantic_meta in the same transaction (noteVectorChange).
func deleteFileRows(ctx context.Context, tx *sql.Tx, runID int64, path string) (int64, error) {
	vectors, err := fileVectorCount(ctx, tx, runID, path)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM files_fts
		 WHERE rowid IN (
		       SELECT m.fts_rowid FROM files_fts_map m
		         JOIN files f ON f.id = m.file_id
		        WHERE f.index_run_id = ? AND f.path = ?)`, runID, path); err != nil {
		return 0, fmt.Errorf("delete fts rows: %w", err)
	}
	if err := deleteDefinitionRows(ctx, tx, runID, path); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM edges WHERE `+store.EdgeAtFile("", "?1", "?2"), runID, path); err != nil { //nolint:gosec // G202: EdgeAtFile is a constant expression over the ?1/?2 parameters
		return 0, fmt.Errorf("delete edges evidenced by file: %w", err)
	}
	// Un-resolve references that were bound to a symbol in this file, BEFORE
	// the file — and so its symbols — are deleted.
	//
	// symbol_references.resolved_symbol_id is ON DELETE SET NULL, which clears
	// the pointer but leaves resolution = 'resolved'. Resolve only visits
	// references marked 'pending', so a reference orphaned this way was never
	// looked at again: the row claimed to be resolved while pointing at
	// nothing, and the call edge stayed missing until a full re-index.
	//
	// Editing a definition therefore silently deleted its callers' edges.
	// `graphlume arch` reported "No violations" on a repo that had one, which
	// for a governance command is the worst possible failure — a false clean
	// bill of health is acted on, an error is investigated.
	//
	// This must run before the DELETE: afterwards the cascade has already
	// erased the link, and nothing identifies which references to repair.
	//
	// The provenance columns from migration 0001 are cleared with it. A row reset to
	// 'pending' has no resolution left to have a source for, and leaving
	// resolution_source = 'compiler' behind would let a later read report that
	// a typechecker bound a reference that is currently bound to nothing.
	// The change, with the names the file defined until now, recorded in
	// this transaction: re-resolution decides which other files a change can
	// rebind from these names, and once the rows below are gone nothing else
	// remembers them. Consumed by the pass that re-resolves (ResetAndQueue);
	// left behind only when that pass never ran. See migration 0008.
	if err := queueFileChange(ctx, tx, runID, path); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET resolution = 'pending', resolved_symbol_id = NULL,
		       resolution_source = '', prior_resolution = ''
		 WHERE resolved_symbol_id IN (
		       SELECT s.id FROM symbols s
		         JOIN files f ON f.id = s.file_id
		        WHERE f.index_run_id = ? AND f.path = ?)`, runID, path); err != nil {
		return 0, fmt.Errorf("un-resolve references into file: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM files WHERE index_run_id = ? AND path = ?`, runID, path); err != nil {
		return 0, fmt.Errorf("delete file: %w", err)
	}
	return vectors, nil
}

// validateReplacementSymbol is validateSymbol without the FileID requirement:
// ReplaceFile assigns the file id itself, since the file row it belongs to is
// created by the same call.
func validateReplacementSymbol(s *model.Symbol) error {
	saved := s.FileID
	s.FileID = 1
	err := validateSymbol(s)
	s.FileID = saved
	return err
}

func defaultParseStatus(s string) string {
	if s == "" {
		return "ok"
	}
	return s
}

// queueFileChange records, in the caller's transaction, that path changed and
// the names it defined until now (see deleteFileRows). Shared by the delete
// and the in-place replacement.
func queueFileChange(ctx context.Context, tx *sql.Tx, runID int64, path string) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO resolve_queue (index_run_id, path, reason, names, enqueued_unix)
		SELECT ?, ?, 'changed',
		       COALESCE((SELECT group_concat(name, char(10)) FROM (
		                   SELECT DISTINCT s.name AS name FROM symbols s JOIN files f ON f.id = s.file_id
		                    WHERE f.index_run_id = ? AND f.path = ?
		                      AND s.kind NOT IN ('file', 'configuration')
		                    ORDER BY s.name)), ''),
		       CAST(strftime('%s', 'now') AS INTEGER)
		ON CONFLICT (index_run_id, reason, path) DO UPDATE SET
		       names = CASE
		                 WHEN excluded.names = '' THEN resolve_queue.names
		                 WHEN resolve_queue.names = '' THEN excluded.names
		                 ELSE resolve_queue.names || char(10) || excluded.names
		               END`, runID, path, runID, path); err != nil {
		return fmt.Errorf("queue the change: %w", err)
	}
	return nil
}
