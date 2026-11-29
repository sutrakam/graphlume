package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

// depKindsSQL is policy.DependencyKinds as an SQL list: the edge kinds the
// summaries count. Changing that list changes what stored rows mean, so it
// needs a migration that marks every run for a full sum.
var depKindsSQL = sqlList(policy.DependencyKinds)

// rankSQL is model.Confidence.Rank of the confidence column col.
func rankSQL(col string) string {
	return `CASE ` + col + ` WHEN 'exact' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END`
}

// rollupTx is the part of *sql.Tx the rollup statements need: they write,
// and the dependency summaries also read the files' paths.
type rollupTx interface {
	execer
	rowsQuerier
}

// fileDir is a row of dep_file_dirs.
type fileDir struct {
	id   int64
	dir  string
	test bool
}

// writeFileDirs stores the files' directories, replacing any row they had,
// in one statement.
func writeFileDirs(ctx context.Context, tx execer, runID int64, files []fileDir) error {
	if len(files) == 0 {
		return nil
	}
	rows := make([][3]any, len(files))
	for i, f := range files {
		test := 0
		if f.test {
			test = 1
		}
		rows[i] = [3]any{f.id, f.dir, test}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: encode directories: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO dep_file_dirs (file_id, index_run_id, dir, is_test)
		SELECT json_extract(value, '$[0]'), ?1, json_extract(value, '$[1]'), json_extract(value, '$[2]')
		  FROM json_each(?2)`, runID, string(b)); err != nil {
		return fmt.Errorf("registry: dependency summaries: store directories: %w", err)
	}
	return nil
}

// depDirEdgesSQL sums file_edges to directory pairs. dirs is an extra
// condition on the source directory (sd.dir), "" for every directory.
// Arguments: ?1 the run, then whatever dirs names.
func depDirEdgesSQL(dirs string) string {
	return `
		INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)
		SELECT ?1, sd.dir, dd.dir, max(` + rankSQL("fe.confidence") + `),
		       max(CASE WHEN sd.is_test = 1 THEN 0 ELSE ` + rankSQL("fe.confidence") + ` END)
		  FROM dep_file_dirs sd
		  JOIN file_edges fe ON fe.index_run_id = ?1 AND fe.src_file_id = sd.file_id
		  JOIN dep_file_dirs dd ON dd.file_id = fe.dst_file_id AND dd.index_run_id = ?1
		 WHERE sd.index_run_id = ?1 AND fe.kind IN (` + depKindsSQL + `) AND sd.dir <> dd.dir` + dirs + `
		 GROUP BY sd.dir, dd.dir`
}

// depFanoutSQL counts each source definition's distinct targets at or above
// each rank, over edges whose two ends are in files of the run with a path,
// as the rules read them; two definitions of one file count. sources yields
// the source files as sf (dep_file_dirs rows). Arguments: ?1 the run, then
// whatever sources names.
//
// scoped fixes the join order from the source files to their definitions to
// their edges. Left to choose, SQLite reads every edge of the run in
// (src_id, dst_id) order to save the GROUP BY a sort, which for a handful of
// touched files costs hundreds of milliseconds instead of a few.
func depFanoutSQL(sources string, scoped bool) string {
	join := "JOIN"
	if scoped {
		join = "CROSS JOIN"
	}
	return `
		INSERT INTO dep_symbol_fanout (index_run_id, src_id, n_low, n_medium, n_high, n_exact)
		SELECT ?1, src_id, count(*), sum(r >= 2), sum(r >= 3), sum(r >= 4)
		  FROM (SELECT e.src_id AS src_id, max(` + rankSQL("e.confidence") + `) AS r
		          FROM ` + sources + `
		          ` + join + ` symbols ss ON ss.file_id = sf.file_id
		          ` + join + ` edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
		          JOIN symbols ds ON ds.id = e.dst_id
		          JOIN dep_file_dirs df ON df.file_id = ds.file_id AND df.index_run_id = ?1
		         WHERE sf.index_run_id = ?1 AND e.kind IN (` + depKindsSQL + `)
		         GROUP BY e.src_id, e.dst_id)
		 WHERE r > 0
		 GROUP BY src_id`
}

// rebuildDepSummaries replaces every summary row of the run. It runs after
// file_edges is summed, which the directory pairs are summed from.
func rebuildDepSummaries(ctx context.Context, tx rollupTx, runID int64) error {
	paths, err := filePathsFrom(ctx, tx, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: %w", err)
	}
	files := make([]fileDir, 0, len(paths))
	for id, p := range paths {
		if dir, test, ok := dirOf(p); ok {
			files = append(files, fileDir{id, dir, test})
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dep_file_dirs WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear directories: %w", err)
	}
	if err := writeFileDirs(ctx, tx, runID, files); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dep_file_out WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear edges of files: %w", err)
	}
	refs, err := dependencyEdgeRefs(ctx, tx, runID, policy.DependencyKinds)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: %w", err)
	}
	withDir := make(map[int64]bool, len(files))
	for _, f := range files {
		withDir[f.id] = true
	}
	if err := writeDepOut(ctx, tx, runID, refs, func(id int64) bool { return withDir[id] }); err != nil {
		return err
	}
	for _, stmt := range []struct{ what, sql string }{
		{"clear directory edges", `DELETE FROM dep_dir_edges WHERE index_run_id = ?1`},
		{"sum directory edges", depDirEdgesSQL("")},
		{"clear fan-out", `DELETE FROM dep_symbol_fanout WHERE index_run_id = ?1`},
		{"count fan-out", depFanoutSQL(`dep_file_dirs sf`, false)},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID); err != nil {
			return fmt.Errorf("registry: dependency summaries: %s: %w", stmt.what, err)
		}
	}
	return nil
}

// updateTouchedDepSummaries brings the summaries up to date with the files
// file_rollup_dirty records, after file_edges and before the records are
// forgotten.
//
// Every changed edge records the file at each end that survives, and a
// deleted file records itself, so the source file of every changed edge is
// recorded. Its definitions' fan-out is counted again (a deleted definition's
// row went with it, by foreign key), and every directory pair whose source
// directory holds, or held, a recorded file is summed again. A deleted file's
// directory is known only from the row dep_file_dirs kept for it; the row is
// then removed.
func updateTouchedDepSummaries(ctx context.Context, tx rollupTx, runID int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT d.file_id, f.path
		  FROM file_rollup_dirty d
		  LEFT JOIN files f ON f.id = d.file_id AND f.index_run_id = d.index_run_id
		 WHERE d.index_run_id = ? AND d.file_id <> 0`, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
	}
	var touched, present []int64
	var files []fileDir
	for rows.Next() {
		var id int64
		var p sql.NullString
		if err := rows.Scan(&id, &p); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
		}
		touched = append(touched, id)
		if !p.Valid {
			continue // deleted since
		}
		if dir, test, ok := dirOf(p.String); ok {
			files = append(files, fileDir{id, dir, test})
			present = append(present, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
	}
	_ = rows.Close()
	if len(touched) == 0 {
		return nil
	}

	dirs := map[string]bool{}
	for _, f := range files {
		dirs[f.dir] = true
	}
	old, err := tx.QueryContext(ctx,
		`SELECT DISTINCT dir FROM dep_file_dirs WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(touched))
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
	}
	for old.Next() {
		var d string
		if err := old.Scan(&d); err != nil {
			_ = old.Close()
			return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
		}
		dirs[d] = true
	}
	if err := old.Err(); err != nil {
		_ = old.Close()
		return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
	}
	_ = old.Close()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM dep_file_dirs WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(touched)); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear touched directories: %w", err)
	}
	if err := writeFileDirs(ctx, tx, runID, files); err != nil {
		return err
	}
	// The touched files' own edges: every changed edge recorded its source
	// file, so no other file's packed edges changed.
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM dep_file_out WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(touched)); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear touched files' edges: %w", err)
	}
	refs, err := depEdgesFrom(ctx, tx, runID, present)
	if err != nil {
		return err
	}
	if err := writeDepOut(ctx, tx, runID, refs, func(int64) bool { return true }); err != nil {
		return err
	}

	dirList := make([]string, 0, len(dirs))
	for d := range dirs {
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	dirJSON, err := json.Marshal(dirList)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: encode directories: %w", err)
	}
	for _, stmt := range []struct{ what, sql, arg string }{
		{"clear touched directories' edges",
			`DELETE FROM dep_dir_edges WHERE index_run_id = ?1 AND src_dir IN (SELECT value FROM json_each(?2))`, string(dirJSON)},
		{"sum touched directories' edges",
			depDirEdgesSQL(` AND sd.dir IN (SELECT value FROM json_each(?2))`), string(dirJSON)},
		{"clear touched files' fan-out",
			`DELETE FROM dep_symbol_fanout WHERE index_run_id = ?1
			    AND src_id IN (SELECT s.id FROM symbols s WHERE s.file_id IN (SELECT value FROM json_each(?2)))`, jsonIDs(present)},
		{"count touched files' fan-out",
			depFanoutSQL(`json_each(?2) t CROSS JOIN dep_file_dirs sf ON sf.file_id = t.value`, true), jsonIDs(present)},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID, stmt.arg); err != nil {
			return fmt.Errorf("registry: dependency summaries: %s: %w", stmt.what, err)
		}
	}
	return nil
}
