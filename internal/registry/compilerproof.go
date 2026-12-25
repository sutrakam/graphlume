package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// ResolutionSourceRuledOut marks an unbound reference that a compiler indexer
// resolved, at that position, to something that is not defined in this
// repository. The reference keeps the resolver's own verdict in `resolution`;
// this value says that a compiler looked at the same spot and found something
// else, which is what lets an answer stop counting it as a possible use of a
// definition that happens to share the name.
const ResolutionSourceRuledOut = "compiler_other"

// ResolutionSourceInstalled marks an unbound reference at a position where a
// compiler indexer resolved the repository's OWN package to an installed copy
// instead of this checkout (pallets/click's tests run against the click in
// site-packages, a different version). What the compiler said there describes
// that copy: it neither proves the reference is a use of this repository's
// definition nor that it is not, so the reference stays unbound and counted. The
// mark says why, so an answer can tell the reader what to change.
const ResolutionSourceInstalled = "compiler_installed"

// ClearCompilerProof forgets what an earlier import of compiler indexes
// recorded for the run: the files it covered and the references it ruled out.
// An import writes both again, so a second resolve describes the indexes it
// has now and never the ones it had before.
//
// A reference a ruling unbound goes back to pending, so the resolve that
// follows binds it again unless the new indexes rule it out again; any other
// ruled-out reference gets back the verdict it had.
func (r *Registry) ClearCompilerProof(ctx context.Context, runID int64) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: clear compiler proof: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := clearCompilerProofTx(ctx, tx, runID, nil); err != nil {
		return err
	}
	return tx.Commit()
}

// clearCompilerProofTx clears the run's compiler proof, leaving the coverage
// and the ruled-out and installed marks of the files at keep as they are.
func clearCompilerProofTx(ctx context.Context, x execer, runID int64, keep []string) error {
	notKept, args := "", []any(nil)
	if len(keep) > 0 {
		js, err := json.Marshal(keep)
		if err != nil {
			return err
		}
		notKept = ` AND file_id NOT IN (SELECT id FROM files WHERE index_run_id = ? AND path IN (SELECT value FROM json_each(?)))`
		args = []any{runID, string(js)}
	}
	if _, err := x.ExecContext(ctx,
		`DELETE FROM compiler_coverage WHERE index_run_id = ?`+notKept, append([]any{runID}, args...)...); err != nil {
		return fmt.Errorf("registry: clear compiler coverage: %w", err)
	}
	if _, err := x.ExecContext(ctx, `
		UPDATE symbol_references
		   SET resolution        = CASE WHEN prior_resolution = 'resolved' THEN 'pending'
		                                WHEN prior_resolution <> ''        THEN prior_resolution
		                                ELSE resolution END,
		       prior_resolution  = '',
		       resolution_source = ''
		 WHERE index_run_id = ? AND resolution_source IN (?, ?)`+notKept,
		append([]any{runID, ResolutionSourceRuledOut, ResolutionSourceInstalled}, args...)...); err != nil {
		return fmt.Errorf("registry: clear ruled-out references: %w", err)
	}
	return nil
}

// ClearCompilerProofIn is ClearCompilerProof for the files named by repository
// path: their coverage rows, and the ruled-out and installed marks on their
// references (with the same restore of the resolver's verdict). An empty paths
// is a no-op.
func (r *Registry) ClearCompilerProofIn(ctx context.Context, runID int64, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	scope, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: clear compiler proof in: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	const inScope = `file_id IN (SELECT id FROM files WHERE index_run_id = ?1 AND path IN (SELECT value FROM json_each(?2)))`
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM compiler_coverage WHERE index_run_id = ?1 AND `+inScope,
		runID, string(scope)); err != nil {
		return fmt.Errorf("registry: clear compiler coverage in: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE symbol_references
		   SET resolution        = CASE WHEN prior_resolution = 'resolved' THEN 'pending'
		                                WHEN prior_resolution <> ''        THEN prior_resolution
		                                ELSE resolution END,
		       prior_resolution  = '',
		       resolution_source = ''
		 WHERE index_run_id = ?1 AND resolution_source IN (?3, ?4) AND `+inScope,
		runID, string(scope), ResolutionSourceRuledOut, ResolutionSourceInstalled); err != nil {
		return fmt.Errorf("registry: clear ruled-out references in: %w", err)
	}
	return tx.Commit()
}

// RecordCompilerCoverage records that tool read each of the files, named by
// repository path. A path with no indexed file is ignored; the number recorded
// is returned.
func (r *Registry) RecordCompilerCoverage(ctx context.Context, runID int64, tool string, paths []string) (int, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: record compiler coverage: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	n, err := recordCompilerCoverageTx(ctx, tx, runID, tool, paths)
	if err != nil {
		return n, err
	}
	return n, tx.Commit()
}

func recordCompilerCoverageTx(ctx context.Context, tx *sql.Tx, runID int64, tool string, paths []string) (int, error) {
	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO compiler_coverage (index_run_id, file_id, tool)
		SELECT ?, id, ? FROM files WHERE index_run_id = ? AND path = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: record compiler coverage: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	n := 0
	for _, p := range paths {
		res, err := stmt.ExecContext(ctx, runID, tool, runID, p)
		if err != nil {
			return n, fmt.Errorf("registry: record compiler coverage of %s: %w", p, err)
		}
		if c, err := res.RowsAffected(); err == nil {
			n += int(c)
		}
	}
	return n, nil
}

// RefSite is one reference row as the proof pass needs it: where it is, what
// it is spelled as and whether anything bound it.
type RefSite struct {
	ID   int64
	Path string
	Line int
	// Col is the 0-based column the parser recorded: the start of the call
	// expression, which for a call with no receiver is the callee's own column.
	Col int
	// ReceiverKind is what the call was written against (model.ReceiverBare for
	// none), as the parser classified it.
	ReceiverKind string
	Name         string
	Resolved     bool
	// ByCompiler is true when a compiler settled the reference itself.
	ByCompiler bool
	// Kind is the reference's kind as the parser recorded it.
	Kind string
}

// CoveredReferences streams the references of every file a compiler indexer
// covered in this run, in file order, to fn. It stops at the first error fn
// returns.
func (r *Registry) CoveredReferences(ctx context.Context, runID int64, fn func(RefSite) error) error {
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.id, f.path, sr.start_line, sr.start_col, sr.receiver_kind, sr.name, sr.resolution = 'resolved', sr.resolution_source = 'compiler', sr.kind
		  FROM compiler_coverage c
		  JOIN files f ON f.id = c.file_id
		  JOIN symbol_references sr ON sr.file_id = f.id
		 WHERE c.index_run_id = ? AND sr.index_run_id = ? AND sr.start_line > 0
		 ORDER BY f.path, sr.start_line, sr.id`, runID, runID)
	if err != nil {
		return fmt.Errorf("registry: references of covered files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s RefSite
		if err := rows.Scan(&s.ID, &s.Path, &s.Line, &s.Col, &s.ReceiverKind, &s.Name, &s.Resolved, &s.ByCompiler, &s.Kind); err != nil {
			return fmt.Errorf("registry: references of covered files: scan: %w", err)
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return rows.Err()
}

// MarkRuledOut stamps the given references as ruled out by a compiler indexer
// (ResolutionSourceRuledOut). An unbound reference keeps the resolver's verdict
// and gains the stamp. A reference the RESOLVER bound is moved to 'unresolved'
// and loses its binding, because the compiler resolved that very position to
// something this repository does not define: the binding was a name match with
// a stranger, and `json.Valid(...)` beside a `Valid` method is the case. The
// resolver's verdict stays in prior_resolution, which is what the accuracy
// report scores it by. A reference a compiler itself bound is left alone.
//
// It returns how many references were stamped and, of those, how many had been
// bound.
func (r *Registry) MarkRuledOut(ctx context.Context, ids []int64) (marked, unbound int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: mark references ruled out: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if marked, unbound, err = markRuledOut(ctx, tx, ids); err != nil {
		return 0, 0, err
	}
	return marked, unbound, tx.Commit()
}

func markRuledOut(ctx context.Context, x execer, ids []int64) (marked, unbound int, err error) {
	const chunk = 500
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		ph := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		args := make([]any, 0, n+1)
		args = append(args, ResolutionSourceRuledOut)
		for _, id := range ids[:n] {
			args = append(args, id)
		}
		res, err := x.ExecContext(ctx, `
			UPDATE symbol_references
			   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution
			                                 ELSE prior_resolution END,
			       resolution         = 'unresolved',
			       resolved_symbol_id = NULL,
			       resolution_source  = ?
			 WHERE resolution = 'resolved' AND resolution_source <> 'compiler' AND id IN (`+ph+`)`, args...)
		if err != nil {
			return marked, unbound, fmt.Errorf("registry: mark bound references ruled out: %w", err)
		}
		if c, err := res.RowsAffected(); err == nil {
			marked += int(c)
			unbound += int(c)
		}
		res, err = x.ExecContext(ctx, `
			UPDATE symbol_references
			   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution
			                                 ELSE prior_resolution END,
			       resolution         = 'unresolved',
			       resolution_source  = ?
			 WHERE resolution <> 'resolved' AND resolution_source = '' AND id IN (`+ph+`)`, args...)
		if err != nil {
			return marked, unbound, fmt.Errorf("registry: mark references ruled out: %w", err)
		}
		if c, err := res.RowsAffected(); err == nil {
			marked += int(c)
		}
		ids = ids[n:]
	}
	return marked, unbound, nil
}

// MarkInstalledCopy stamps the given unbound references as seen by a compiler
// against an installed copy of the repository's own package
// (ResolutionSourceInstalled). A reference that is bound, or that something else
// already settled, is left alone. It returns how many were stamped.
func (r *Registry) MarkInstalledCopy(ctx context.Context, ids []int64) (int, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: mark references seen against an installed copy: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	n, err := markInstalledCopy(ctx, tx, ids)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

func markInstalledCopy(ctx context.Context, x execer, ids []int64) (int, error) {
	const chunk = 500
	marked := 0
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		ph := strings.TrimSuffix(strings.Repeat("?,", n), ",")
		args := make([]any, 0, n+1)
		args = append(args, ResolutionSourceInstalled)
		for _, id := range ids[:n] {
			args = append(args, id)
		}
		res, err := x.ExecContext(ctx, `
			UPDATE symbol_references
			   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution
			                                 ELSE prior_resolution END,
			       resolution         = 'unresolved',
			       resolution_source  = ?
			 WHERE resolution <> 'resolved' AND resolution_source = '' AND id IN (`+ph+`)`, args...)
		if err != nil {
			return marked, fmt.Errorf("registry: mark references seen against an installed copy: %w", err)
		}
		if c, err := res.RowsAffected(); err == nil {
			marked += int(c)
		}
		ids = ids[n:]
	}
	return marked, nil
}

// MarkCompilerVerdicts writes both kinds of verdict a compiler import makes
// about references in one transaction, so a crash between them cannot leave
// a run with one half of an import's verdicts.
func (r *Registry) MarkCompilerVerdicts(ctx context.Context, ruledOut, installed []int64) (marked, unbound, installedN int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("registry: compiler verdicts: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if marked, unbound, err = markRuledOut(ctx, tx, ruledOut); err != nil {
		return 0, 0, 0, err
	}
	if installedN, err = markInstalledCopy(ctx, tx, installed); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("registry: compiler verdicts: commit: %w", err)
	}
	return marked, unbound, installedN, nil
}

// CheckedLanguage is how much of one language's code a compiler stands
// behind.
type CheckedLanguage struct {
	Language string `json:"language"`
	Files    int64  `json:"files"`
	// Checked is the files a compiler read: the documents of an imported
	// compiler index, or for Go the files the type check wrote an edge in.
	Checked int64 `json:"checked_files"`
	// ExactEdges is the compiler-proven edges whose evidence is in those files
	// and that are stored at exact: an edge the compiler mapped onto a
	// definition (high), or lowered because its proof predates an edit, is not
	// counted.
	ExactEdges int64 `json:"exact_edges"`
	// Tool names the compiler indexer or checker, when there is one.
	Tool string `json:"tool,omitempty"`
}

// CompilerCoverage's and CompilerCoverageFiles' reads of a run's compiler
// edges, through idx_edges_compiler for the reason goTypesCoverageSQL gives.
var (
	goCheckedSQL = `
		SELECT count(DISTINCT ` + evidenceFileSQL + `), COALESCE(sum(e.confidence = 'exact'), 0) FROM edges e
		 WHERE e.index_run_id = ? AND e.source_id = 1 AND ` + detailIs("e.detail")
	goCheckedFilesSQL = `
		SELECT DISTINCT ` + evidenceFileSQL + ` FROM edges e
		 WHERE e.index_run_id = ? AND e.source_id = 1 AND ` + detailIs("e.detail")
	languageExactEdgesSQL = `
		SELECT count(*) FROM edges e
		 WHERE e.index_run_id = ? AND e.source_id = 1 AND e.confidence = 'exact'
		   AND e.evidence_file_id IN (
		       SELECT f.id FROM files f JOIN compiler_coverage c ON c.file_id = f.id
		        WHERE f.index_run_id = ? AND f.language = ?)`
)

// CompilerCoverage reports, for each language with indexed files that carry
// definitions, how many files a compiler read. goDetail is the detail the Go
// type check writes on its edges; a Go file counts as read when one of them has
// its evidence there.
func (r *Registry) CompilerCoverage(ctx context.Context, runID int64, goDetail string) ([]CheckedLanguage, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.language, COUNT(*),
		       SUM(CASE WHEN c.file_id IS NOT NULL THEN 1 ELSE 0 END),
		       COALESCE(MAX(c.tool), '')
		  FROM files f
		  LEFT JOIN compiler_coverage c ON c.file_id = f.id AND c.index_run_id = f.index_run_id
		 WHERE f.index_run_id = ? AND f.language <> ''
		   AND EXISTS (SELECT 1 FROM symbols s WHERE s.file_id = f.id AND s.kind <> 'file')
		 GROUP BY f.language ORDER BY f.language`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: compiler coverage: %w", err)
	}
	var out []CheckedLanguage
	for rows.Next() {
		var l CheckedLanguage
		if err := rows.Scan(&l.Language, &l.Files, &l.Checked, &l.Tool); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: compiler coverage: scan: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	for i := range out {
		l := &out[i]
		switch l.Language {
		case "go":
			l.Checked, l.ExactEdges, l.Tool = 0, 0, ""
			if err := r.db.QueryRowContext(ctx, goCheckedSQL,
				append([]any{runID}, detailArgs(goDetail)...)...).Scan(&l.Checked, &l.ExactEdges); err != nil {
				return nil, fmt.Errorf("registry: count type-checked edges: %w", err)
			}
			if l.Checked > 0 {
				l.Tool = "go/types"
			}
		default:
			if l.Checked == 0 {
				continue
			}
			if err := r.db.QueryRowContext(ctx, languageExactEdgesSQL,
				runID, runID, l.Language).Scan(&l.ExactEdges); err != nil {
				return nil, fmt.Errorf("registry: count compiler edges of %s: %w", l.Language, err)
			}
		}
	}
	return out, nil
}

// CheckedFile is one file CompilerCoverage counts, and whether a compiler
// read it.
type CheckedFile struct {
	Path     string
	Language string
	Checked  bool
}

// CompilerCoverageFiles lists the files CompilerCoverage counts, by the same
// rules, so a caller can count them per directory: a repository's projects of
// one language are covered separately.
func (r *Registry) CompilerCoverageFiles(ctx context.Context, runID int64, goDetail string) ([]CheckedFile, error) {
	goRead := map[string]bool{}
	rows, err := r.db.QueryContext(ctx, goCheckedFilesSQL,
		append([]any{runID}, detailArgs(goDetail)...)...)
	if err != nil {
		return nil, fmt.Errorf("registry: type-checked files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("registry: type-checked files: scan: %w", err)
		}
		goRead[path] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: type-checked files: %w", err)
	}

	files, err := r.db.QueryContext(ctx, `
		SELECT f.path, f.language, c.file_id IS NOT NULL
		  FROM files f
		  LEFT JOIN compiler_coverage c ON c.file_id = f.id AND c.index_run_id = f.index_run_id
		 WHERE f.index_run_id = ? AND f.language <> ''
		   AND EXISTS (SELECT 1 FROM symbols s WHERE s.file_id = f.id AND s.kind <> 'file')
		 ORDER BY f.path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: compiler coverage files: %w", err)
	}
	defer func() { _ = files.Close() }()
	var out []CheckedFile
	for files.Next() {
		var f CheckedFile
		if err := files.Scan(&f.Path, &f.Language, &f.Checked); err != nil {
			return nil, fmt.Errorf("registry: compiler coverage files: scan: %w", err)
		}
		if f.Language == "go" {
			f.Checked = goRead[f.Path]
		}
		out = append(out, f)
	}
	return out, files.Err()
}

// CoveredLanguages lists the languages of the files a compiler indexer covered
// in this run.
func (r *Registry) CoveredLanguages(ctx context.Context, runID int64) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.language FROM compiler_coverage c JOIN files f ON f.id = c.file_id
		 WHERE c.index_run_id = ? AND f.language <> '' ORDER BY f.language`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: covered languages: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, fmt.Errorf("registry: covered languages: scan: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SymbolsNamed returns the ids of the definitions the run indexed in the file at
// path that are spelled name. A compiler definition the index holds no symbol
// for can be told from one the join merely missed only by this: a missed join
// leaves an indexed symbol of that name, which no compiler definition accounts
// for, in that very file.
func (r *Registry) SymbolsNamed(ctx context.Context, runID int64, path, name string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id FROM files f JOIN symbols s ON s.file_id = f.id
		 WHERE f.index_run_id = ? AND f.path = ? AND s.name = ? AND s.kind <> 'file'`,
		runID, path, name)
	if err != nil {
		return nil, fmt.Errorf("registry: definitions of %q in %s: %w", name, path, err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("registry: definitions of %q in %s: scan: %w", name, path, err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DefinitionReadByCompiler reports whether a compiler indexer this tool ran
// read the file a symbol is defined in (compiler_coverage).
func (r *Registry) DefinitionReadByCompiler(ctx context.Context, runID, symbolID int64) (bool, error) {
	var read bool
	err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM symbols t
		                JOIN compiler_coverage c ON c.file_id = t.file_id AND c.index_run_id = ?
		               WHERE t.id = ?)`, runID, symbolID).Scan(&read)
	if err != nil {
		return false, fmt.Errorf("registry: was the file of symbol %d read by a compiler indexer: %w", symbolID, err)
	}
	return read, nil
}
