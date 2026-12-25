package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Per-file binding figures.
//
// The run's language figures (LanguageBindings, ResolutionStats) used to be
// recomputed from every reference of the run after each edit. They are now a
// sum of per-file shares kept in run_file_stats (migration 0025), and the
// run_stats_dirty triggers name the files a write made stale. An edit then
// costs the files it touched:
//
//   - RefreshRunStats counts the dirty files' rows again, replaces their
//     shares and sums the shares by language (refreshRunStatsDelta);
//   - a reader that finds the figures invalid takes the clean files' shares as
//     stored and counts the dirty files live (liveFigures), so the answer is
//     exact while an update pass is still running, without a scan of the run.
//
// A run without shares (an index written before this version) is summed whole
// once, which writes them.

// fileFigures is one file's share of the run's binding figures.
type fileFigures struct {
	Language                                                 string
	Definitions, Relationships, Hierarchy                    int64
	Total, Resolved, Ambiguous, Unresolved, Ignored, Pending int64
	ByCompiler                                               int64
}

// fullFigureScanHook, when set (tests only), runs at the start of every scan of
// the whole run's references that computes binding figures.
var fullFigureScanHook func()

// deltaFileLimit is how many dirty files a refresh recounts before it gives up
// and sums the whole run, which is then cheaper than looking files up one batch
// at a time.
const deltaFileLimit = 5000

// figureChunk is how many file ids one scoped query names.
const figureChunk = 400

func sumByLanguage(files map[int64]fileFigures) map[string]LanguageBinding {
	out := map[string]LanguageBinding{}
	for _, f := range files {
		l := out[f.Language]
		l.Language = f.Language
		l.Files++
		l.Definitions += f.Definitions
		l.Relationships += f.Relationships
		l.Hierarchy += f.Hierarchy
		l.Total += f.Total
		l.Resolved += f.Resolved
		l.Ambiguous += f.Ambiguous
		l.Unresolved += f.Unresolved
		l.Ignored += f.Ignored
		l.Pending += f.Pending
		out[f.Language] = l
	}
	return out
}

// scanFileFigures counts the figures of the named files of a run, or of every
// file when ids is nil. Files with no row in files are absent from the result.
func scanFileFigures(ctx context.Context, q queryer, parallel bool, runID int64, ids []int64) (map[int64]fileFigures, error) {
	out := map[int64]fileFigures{}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
	)
	// Every scan adds into out under mu; the files scan runs first because the
	// others only add to files that exist.
	scoped := ids != nil
	where := func(col string, chunk []int64) (string, []any) {
		if !scoped {
			return "", nil
		}
		return " AND " + col + " IN (" + placeholders(len(chunk)) + ")", int64Args(chunk)
	}
	chunks := [][]int64{nil}
	if scoped {
		chunks = chunks[:0]
		for i := 0; i < len(ids); i += figureChunk {
			chunks = append(chunks, ids[i:min(i+figureChunk, len(ids))])
		}
	}
	for _, chunk := range chunks {
		// files first: it fixes the language and which ids exist.
		w, wargs := where("id", chunk)
		rows, err := q.QueryContext(ctx, `SELECT id, language FROM files WHERE index_run_id = ?`+w,
			append([]any{runID}, wargs...)...)
		if err != nil {
			return nil, fmt.Errorf("registry: file figures: %w", err)
		}
		for rows.Next() {
			var id int64
			var lang string
			if err := rows.Scan(&id, &lang); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: file figures: scan: %w", err)
			}
			out[id] = fileFigures{Language: strings.ToLower(lang)}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, fmt.Errorf("registry: file figures: %w", err)
		}

		run := func(f func() error) {
			if !parallel {
				if err := f(); err != nil && firstErr == nil {
					firstErr = err
				}
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := f(); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
				}
			}()
		}
		add := func(id int64, f func(*fileFigures)) {
			mu.Lock()
			defer mu.Unlock()
			if cur, ok := out[id]; ok {
				f(&cur)
				out[id] = cur
			}
		}
		run(func() error {
			query, args := fileDefinitionsSQL, []any{runID}
			if scoped {
				query, args = scopedFileDefinitionsSQL(len(chunk)), append(args, int64Args(chunk)...)
			}
			rows, err := q.QueryContext(ctx, query, args...)
			if err != nil {
				return fmt.Errorf("registry: file figures: %w", err)
			}
			defer rows.Close()
			for rows.Next() {
				var id, n int64
				if err := rows.Scan(&id, &n); err != nil {
					return fmt.Errorf("registry: file figures: scan: %w", err)
				}
				add(id, func(f *fileFigures) { f.Definitions = n })
			}
			return rows.Err()
		})
		run(func() error {
			query, args := fileEdgesSQL, []any{runID}
			if scoped {
				query, args = scopedFileEdgesSQL(len(chunk)), append(args, int64Args(chunk)...)
			}
			rows, err := q.QueryContext(ctx, query, args...)
			if err != nil {
				return fmt.Errorf("registry: file figures: %w", err)
			}
			defer rows.Close()
			for rows.Next() {
				var id, hier, n int64
				if err := rows.Scan(&id, &hier, &n); err != nil {
					return fmt.Errorf("registry: file figures: scan: %w", err)
				}
				add(id, func(f *fileFigures) {
					f.Relationships += n
					if hier == 1 {
						f.Hierarchy += n
					}
				})
			}
			return rows.Err()
		})
		run(func() error {
			query, args := languageRefsSQL, []any{runID}
			if scoped {
				query, args = scopedFileRefsSQL(len(chunk)), append(args, int64Args(chunk)...)
			}
			rows, err := q.QueryContext(ctx, query, args...)
			if err != nil {
				return fmt.Errorf("registry: file figures: %w", err)
			}
			defer rows.Close()
			for rows.Next() {
				var id, n, c int64
				var res string
				if err := rows.Scan(&id, &res, &n, &c); err != nil {
					return fmt.Errorf("registry: file figures: scan: %w", err)
				}
				add(id, func(f *fileFigures) {
					f.Total += n
					f.ByCompiler += c
					switch Resolution(res) {
					case ResolutionResolved:
						f.Resolved = n
					case ResolutionAmbiguous:
						f.Ambiguous = n
					case ResolutionUnresolved:
						f.Unresolved = n
					case ResolutionIgnored:
						f.Ignored = n
					case ResolutionPending:
						f.Pending = n
					}
				})
			}
			return rows.Err()
		})
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
	}
	return out, nil
}

// fileDefinitionsSQL counts the definitions of every file of a run.
const fileDefinitionsSQL = `SELECT s.file_id, COUNT(*) FROM symbols s
	 WHERE s.index_run_id = ? AND s.kind IN (` + codeKinds + `)
	 GROUP BY s.file_id`

// fileEdgesSQL counts the relationships of every file of a run: one pass over
// the run's edges.
const fileEdgesSQL = `SELECT s.file_id,
	       CASE WHEN e.kind IN ('IMPLEMENTS','EXTENDS') THEN 1 ELSE 0 END,
	       COUNT(*)
	  FROM edges_v e JOIN symbols s ON s.id = e.src_id
	 WHERE e.index_run_id = ? AND e.kind NOT IN ('CONTAINS', 'DOCUMENTS')
	 GROUP BY 1, 2`

// scopedFileEdgesSQL and scopedFileRefsSQL count the figures of n named files.
// A reader recounts the files an update left dirty on every answer that
// states the run's figures, until the figures are stored again: a serve over
// a read-only index does so on every call. Left to itself the planner read
// every edge and every reference of the run and kept those of the named
// files (on a 3,300-file index, 30 ms in C SQLite, three times per explore
// call). An index whose statistics are not loaded did the same for the
// definitions, through idx_symbols_name. INDEXED BY and CROSS JOIN start each
// count from the named files.
func scopedFileDefinitionsSQL(n int) string {
	return `SELECT s.file_id, COUNT(*) FROM symbols s INDEXED BY idx_symbols_file_name
	 WHERE s.index_run_id = ? AND s.kind IN (` + codeKinds + `)
	   AND s.file_id IN (` + placeholders(n) + `)
	 GROUP BY s.file_id`
}

func scopedFileEdgesSQL(n int) string {
	return `SELECT s.file_id,
	       CASE WHEN e.kind IN ('IMPLEMENTS','EXTENDS') THEN 1 ELSE 0 END,
	       COUNT(*)
	  FROM symbols s CROSS JOIN edges_v e
	 WHERE e.index_run_id = ? AND e.src_id = s.id AND e.kind NOT IN ('CONTAINS', 'DOCUMENTS')
	   AND s.file_id IN (` + placeholders(n) + `)
	 GROUP BY 1, 2`
}

func scopedFileRefsSQL(n int) string {
	return `SELECT file_id, resolution, COUNT(*), SUM(resolution_source = 'compiler')
	  FROM symbol_references INDEXED BY idx_refs_file_line
	 WHERE index_run_id = ? AND file_id IN (` + placeholders(n) + `)
	 GROUP BY file_id, resolution`
}

func int64Args(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

const fileStatsCols = `file_id, language, definitions, relationships, hierarchy,
		total, resolved, ambiguous, unresolved, ignored, pending, by_compiler`

// writeFileStats replaces the run's per-file shares with files, inside tx.
func writeFileStats(ctx context.Context, tx *sql.Tx, runID int64, files map[int64]fileFigures) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM run_file_stats WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	return insertFileStats(ctx, tx, runID, files)
}

func insertFileStats(ctx context.Context, tx *sql.Tx, runID int64, files map[int64]fileFigures) error {
	ins, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO run_file_stats (index_run_id, `+fileStatsCols+`)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = ins.Close() }()
	for id, f := range files {
		if _, err := ins.ExecContext(ctx, runID, id, f.Language, f.Definitions, f.Relationships, f.Hierarchy,
			f.Total, f.Resolved, f.Ambiguous, f.Unresolved, f.Ignored, f.Pending, f.ByCompiler); err != nil {
			return fmt.Errorf("registry: run stats: %w", err)
		}
	}
	return nil
}

// dirtyFiles lists the files whose share is stale. ok is false when the run has
// no per-file shares.
func dirtyFiles(ctx context.Context, q queryer, runID int64) (ids []int64, ok bool, err error) {
	var perFile int
	err = q.QueryRowContext(ctx, `SELECT per_file FROM run_stats WHERE index_run_id = ?`, runID).Scan(&perFile)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, false, nil
	case err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "no such column")):
		return nil, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("registry: run stats: %w", err)
	}
	if perFile != 1 {
		return nil, false, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT file_id FROM run_stats_dirty WHERE index_run_id = ? ORDER BY file_id`, runID)
	if err != nil {
		return nil, false, fmt.Errorf("registry: run stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, false, fmt.Errorf("registry: run stats: %w", err)
		}
		ids = append(ids, id)
	}
	if ids == nil {
		ids = []int64{}
	}
	return ids, true, rows.Err()
}

// refreshRunStatsDelta recounts the dirty files, replaces their shares and sums
// the shares into the run's language rows, in one write transaction. It reports
// false, having written nothing, when the run has no shares or more dirty files
// than deltaFileLimit.
//
// The count of unreferenced definitions is the one figure a per-file share
// cannot give (an edge from one file settles a definition in another), so it is
// stored as not computed and the dead-code scan counts it live.
func (r *Registry) refreshRunStatsDelta(ctx context.Context, runID int64) (bool, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	ids, ok, err := dirtyFiles(ctx, tx, runID)
	if err != nil || !ok || len(ids) > deltaFileLimit {
		return false, err
	}
	fresh, err := scanFileFigures(ctx, tx, false, runID, ids)
	if err != nil {
		return false, err
	}
	for _, chunk := range chunked(ids, figureChunk) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM run_file_stats WHERE index_run_id = ? AND file_id IN (`+ //nolint:gosec // G202: only ? placeholders are added; the ids are bound
			placeholders(len(chunk))+`)`, append([]any{runID}, int64Args(chunk)...)...); err != nil {
			return false, fmt.Errorf("registry: run stats: %w", err)
		}
	}
	if err := insertFileStats(ctx, tx, runID, fresh); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM run_stats_dirty WHERE index_run_id = ?`, runID); err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM run_language_stats WHERE index_run_id = ?`, runID); err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO run_language_stats (index_run_id, language, files, definitions, relationships,
		       hierarchy, total, resolved, ambiguous, unresolved, ignored, pending)
		SELECT index_run_id, language, COUNT(*), SUM(definitions), SUM(relationships), SUM(hierarchy),
		       SUM(total), SUM(resolved), SUM(ambiguous), SUM(unresolved), SUM(ignored), SUM(pending)
		  FROM run_file_stats WHERE index_run_id = ? GROUP BY language`, runID); err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE run_stats SET valid = 1, computed_unix = ?, unreferenced = -1,
		       by_compiler = (SELECT COALESCE(SUM(by_compiler), 0) FROM run_file_stats WHERE index_run_id = ?)
		 WHERE index_run_id = ?`, time.Now().Unix(), runID, runID); err != nil {
		return false, fmt.Errorf("registry: run stats: %w", err)
	}
	return true, tx.Commit()
}

func chunked(ids []int64, n int) [][]int64 {
	var out [][]int64
	for i := 0; i < len(ids); i += n {
		out = append(out, ids[i:min(i+n, len(ids))])
	}
	return out
}

// liveFigures is the run's binding figures when run_stats.valid is clear but the
// run has per-file shares: the clean files' shares as stored plus the dirty
// files counted now. It reports false when the run has no shares, and the
// caller scans the run as it always did. Both reads happen in one read
// transaction, so a commit between them cannot be half seen.
func (r *Registry) liveFigures(ctx context.Context, runID int64) (langs map[string]LanguageBinding, byCompiler int64, ok bool, err error) {
	tx, end, err := r.db.ReadTx(ctx)
	if err != nil {
		return nil, 0, false, fmt.Errorf("registry: run stats: %w", err)
	}
	defer end()
	ids, ok, err := dirtyFiles(ctx, tx, runID)
	if err != nil || !ok || len(ids) > deltaFileLimit {
		return nil, 0, false, err
	}
	dirty := map[int64]bool{}
	for _, id := range ids {
		dirty[id] = true
	}
	files := map[int64]fileFigures{}
	rows, err := tx.QueryContext(ctx, `SELECT `+fileStatsCols+` FROM run_file_stats WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, 0, false, fmt.Errorf("registry: run stats: %w", err)
	}
	for rows.Next() {
		var id int64
		var f fileFigures
		if err := rows.Scan(&id, &f.Language, &f.Definitions, &f.Relationships, &f.Hierarchy,
			&f.Total, &f.Resolved, &f.Ambiguous, &f.Unresolved, &f.Ignored, &f.Pending, &f.ByCompiler); err != nil {
			_ = rows.Close()
			return nil, 0, false, fmt.Errorf("registry: run stats: %w", err)
		}
		if !dirty[id] {
			files[id] = f
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, 0, false, err
	}
	fresh, err := scanFileFigures(ctx, tx, false, runID, ids)
	if err != nil {
		return nil, 0, false, err
	}
	for id, f := range fresh {
		files[id] = f
	}
	for _, f := range files {
		byCompiler += f.ByCompiler
	}
	return sumByLanguage(files), byCompiler, true, nil
}

// sharesLanguageBindings and sharesResolutionStats are the figures of a run
// whose stored rows are invalid, read from the per-file shares: exact, and
// they cost the files an update touched, not the run. False means the run has
// no shares.
func (r *Registry) sharesLanguageBindings(ctx context.Context, runID int64) (map[string]LanguageBinding, bool, error) {
	langs, _, ok, err := r.liveFigures(ctx, runID)
	return langs, ok, err
}

func (r *Registry) sharesResolutionStats(ctx context.Context, runID int64) (ResolutionStats, bool, error) {
	langs, byCompiler, ok, err := r.liveFigures(ctx, runID)
	if err != nil || !ok {
		return ResolutionStats{}, false, err
	}
	s := ResolutionStats{ByCompiler: byCompiler}
	for _, l := range langs {
		s.Total += l.Total
		s.Resolved += l.Resolved
		s.Ambiguous += l.Ambiguous
		s.Unresolved += l.Unresolved
		s.Ignored += l.Ignored
		s.Pending += l.Pending
	}
	return s, true, nil
}
