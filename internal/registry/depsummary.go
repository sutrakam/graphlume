package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Dependency summaries (migration 0006): the dependency graph summed for the
// whole-graph policy rules. dep_file_dirs holds each file's directory as the
// rules compute it, dep_dir_edges the strongest dependency between two
// directories, dep_symbol_fanout each definition's distinct targets at each
// floor, dep_file_out each file's own dependency edges packed in one row
// (depout.go), which the rules read their evidence from. They are kept with
// the file rollups (depsummary_write.go) and read only while they describe
// the run (DependencySummaries.Fresh).

// dirOf is a file's directory and whether it is a Go test file, exactly as
// the policy rules compute them from its path: slash form, then path.Dir,
// which also cleans ("a//b.go" is in "a", a root-level file in "."). ok is
// false for an empty path, which the rules leave out of their graph.
func dirOf(p string) (dir string, test, ok bool) {
	s := filepath.ToSlash(p)
	if s == "" {
		return "", false, false
	}
	return path.Dir(s), strings.HasSuffix(s, "_test.go"), true
}

// DependencySummaries is one read transaction over a run's dependency
// summaries: every read through it sees the same snapshot, the freshness
// check included. Close it when done. On an in-memory store, which has one
// connection, nothing else can read the index while it is open.
type DependencySummaries struct {
	tx    *sql.Tx
	runID int64
	fresh bool
}

// DependencySummaries opens a read transaction on the run's summaries and
// records whether they describe its edges: the run is the published one and
// file_rollup_dirty holds no row for it (no touched file, and no whole-run
// mark, which migration 0006 sets on the run it upgrades). An unpublished run
// is never fresh: its writes are not recorded, and it is summed when
// CommitRun publishes it. A caller reads the edges when Fresh is false.
func (r *Registry) DependencySummaries(ctx context.Context, runID int64) (*DependencySummaries, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("registry: dependency summaries: begin: %w", err)
	}
	var fresh bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM index_runs WHERE id = ?1 AND committed = 1)
		   AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = ?1)`, runID).Scan(&fresh); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("registry: dependency summaries: freshness: %w", err)
	}
	return &DependencySummaries{tx: tx, runID: runID, fresh: fresh}, nil
}

// Fresh reports whether the summaries describe the run's edges.
func (s *DependencySummaries) Fresh() bool { return s.fresh }

// Close ends the read transaction.
func (s *DependencySummaries) Close() error { return s.tx.Rollback() }

// FilePaths is the path of every file of the run, keyed by id.
func (s *DependencySummaries) FilePaths(ctx context.Context) (map[int64]string, error) {
	return filePathsFrom(ctx, s.tx, s.runID)
}

// DirEdge is one row of dep_dir_edges: the strongest dependency from a file
// of directory Src to a file of directory Dst, over every source file
// (RankAll) and over those that are not Go test files (RankNonTest, 0 when
// none). Ranks are model.Confidence.Rank.
type DirEdge struct {
	Src, Dst             string
	RankAll, RankNonTest int
}

// DirEdges is every directory pair of the run.
func (s *DependencySummaries) DirEdges(ctx context.Context) ([]DirEdge, error) {
	rows, err := s.tx.QueryContext(ctx,
		`SELECT src_dir, dst_dir, rank_all, rank_nontest FROM dep_dir_edges WHERE index_run_id = ?`, s.runID)
	if err != nil {
		return nil, fmt.Errorf("registry: directory dependencies: %w", err)
	}
	defer rows.Close()
	var out []DirEdge
	for rows.Next() {
		var d DirEdge
		if err := rows.Scan(&d.Src, &d.Dst, &d.RankAll, &d.RankNonTest); err != nil {
			return nil, fmt.Errorf("registry: directory dependencies: scan: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// VerifyDependencySummaries recomputes the run's summaries in Go from its
// dependency edges, read the way the policy rules read them, and lists every
// stored row that disagrees, sorted. inUse is false, and nothing is
// compared, when the summaries do not describe the run (see Fresh): the
// rules do not read them then.
func (r *Registry) VerifyDependencySummaries(ctx context.Context, runID int64) (diff []string, inUse bool, err error) {
	s, err := r.DependencySummaries(ctx, runID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = s.Close() }()
	if !s.Fresh() {
		return nil, false, nil
	}
	refs, err := dependencyEdgeRefs(ctx, s.tx, runID, policy.DependencyKinds)
	if err != nil {
		return nil, true, err
	}
	paths, err := filePathsFrom(ctx, s.tx, runID)
	if err != nil {
		return nil, true, err
	}

	type dirPair struct{ src, dst string }
	type ranks struct{ all, nontest int }
	liveDirs := map[dirPair]ranks{}
	liveFan := map[int64]map[int64]int{} // source -> target -> strongest rank
	for _, e := range refs {
		sd, test, ok1 := dirOf(paths[e.SrcFileID])
		dd, _, ok2 := dirOf(paths[e.DstFileID])
		rank := e.Confidence.Rank()
		if !ok1 || !ok2 || rank == 0 {
			continue
		}
		to := liveFan[e.SrcID]
		if to == nil {
			to = map[int64]int{}
			liveFan[e.SrcID] = to
		}
		to[e.DstID] = max(to[e.DstID], rank)
		if sd == dd {
			continue
		}
		k := dirPair{sd, dd}
		cur := liveDirs[k]
		cur.all = max(cur.all, rank)
		if !test {
			cur.nontest = max(cur.nontest, rank)
		}
		liveDirs[k] = cur
	}

	kept, err := s.DirEdges(ctx)
	if err != nil {
		return nil, true, err
	}
	for _, d := range kept {
		k := dirPair{d.Src, d.Dst}
		live, ok := liveDirs[k]
		switch {
		case !ok:
			diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: kept %d/%d, no such dependency", d.Src, d.Dst, d.RankAll, d.RankNonTest))
		case live.all != d.RankAll || live.nontest != d.RankNonTest:
			diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: kept %d/%d, live %d/%d", d.Src, d.Dst, d.RankAll, d.RankNonTest, live.all, live.nontest))
		}
		delete(liveDirs, k)
	}
	for k, live := range liveDirs {
		diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: missing, live %d/%d", k.src, k.dst, live.all, live.nontest))
	}

	// Each file's packed edges, compared as sorted lists.
	liveOut := map[int64][]string{}
	for _, e := range refs {
		if _, _, ok := dirOf(paths[e.SrcFileID]); ok {
			liveOut[e.SrcFileID] = append(liveOut[e.SrcFileID], fmt.Sprintf("%+v", e))
		}
	}
	outRows, err := s.tx.QueryContext(ctx, `SELECT file_id, edges FROM dep_file_out WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, true, fmt.Errorf("registry: verify edges of files: %w", err)
	}
	for outRows.Next() {
		var id int64
		var packed []byte
		if err := outRows.Scan(&id, &packed); err != nil {
			_ = outRows.Close()
			return nil, true, fmt.Errorf("registry: verify edges of files: scan: %w", err)
		}
		live := liveOut[id]
		delete(liveOut, id)
		got, err := decodeDepOut(id, packed)
		if err != nil {
			diff = append(diff, fmt.Sprintf("dep_file_out %s: %v", paths[id], err))
			continue
		}
		kept := make([]string, len(got))
		for i, e := range got {
			kept[i] = fmt.Sprintf("%+v", e)
		}
		sort.Strings(kept)
		sort.Strings(live)
		if strings.Join(kept, "\n") != strings.Join(live, "\n") {
			diff = append(diff, fmt.Sprintf("dep_file_out %s: kept %d edges, live %d, not the same", paths[id], len(kept), len(live)))
		}
	}
	if err := outRows.Err(); err != nil {
		_ = outRows.Close()
		return nil, true, fmt.Errorf("registry: verify edges of files: %w", err)
	}
	_ = outRows.Close()
	for id, live := range liveOut {
		diff = append(diff, fmt.Sprintf("dep_file_out %s: missing, live %d edges", paths[id], len(live)))
	}

	// counts is n_low, n_medium, n_high, n_exact of a definition's targets.
	counts := func(to map[int64]int) [4]int {
		var c [4]int
		for _, rank := range to {
			for i := 0; i < rank && i < 4; i++ {
				c[i]++
			}
		}
		return c
	}
	rows, err := s.tx.QueryContext(ctx,
		`SELECT src_id, n_low, n_medium, n_high, n_exact FROM dep_symbol_fanout WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, true, fmt.Errorf("registry: verify fan-out: %w", err)
	}
	for rows.Next() {
		var id int64
		var c [4]int
		if err := rows.Scan(&id, &c[0], &c[1], &c[2], &c[3]); err != nil {
			_ = rows.Close()
			return nil, true, fmt.Errorf("registry: verify fan-out: scan: %w", err)
		}
		to, ok := liveFan[id]
		switch {
		case !ok:
			diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: kept %v, no dependency", id, c))
		case counts(to) != c:
			diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: kept %v, live %v", id, c, counts(to)))
		}
		delete(liveFan, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, true, fmt.Errorf("registry: verify fan-out: %w", err)
	}
	_ = rows.Close()
	for id, to := range liveFan {
		diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: missing, live %v", id, counts(to)))
	}
	sort.Strings(diff)
	return diff, true, nil
}

// SymbolFanout is a definition with more distinct dependencies than a limit:
// N targets reached by an edge at or above the floor asked for. FileID and
// SrcLine place it; SrcTopLevel marks a file's top-level code.
type SymbolFanout struct {
	SrcID, FileID int64
	SrcLine       int
	SrcTopLevel   bool
	N             int
}

// fanoutColumn is the dep_symbol_fanout count for a floor. Below low (a floor
// the policy did not name validly) every edge counts, as the rules count it.
func fanoutColumn(floor model.Confidence) string {
	switch r := floor.Rank(); {
	case r >= 4:
		return "n_exact"
	case r == 3:
		return "n_high"
	case r == 2:
		return "n_medium"
	}
	return "n_low"
}

// FanoutAbove is every definition with more than limit distinct targets at or
// above floor.
func (s *DependencySummaries) FanoutAbove(ctx context.Context, floor model.Confidence, limit int) ([]SymbolFanout, error) {
	col := fanoutColumn(floor)
	q := `SELECT f.src_id, s.file_id, s.start_line, s.kind = 'file', f.` + col + `
	        FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id
	       WHERE f.index_run_id = ? AND f.` + col + ` > ?`
	rows, err := s.tx.QueryContext(ctx, q, s.runID, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: fan-out: %w", err)
	}
	defer rows.Close()
	var out []SymbolFanout
	for rows.Next() {
		var f SymbolFanout
		if err := rows.Scan(&f.SrcID, &f.FileID, &f.SrcLine, &f.SrcTopLevel, &f.N); err != nil {
			return nil, fmt.Errorf("registry: fan-out: scan: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FilePair is a source and a target file with a dependency between them.
type FilePair struct{ Src, Dst int64 }

// FilePairs is every pair of files (from file_edges) with a dependency of the
// given kinds at or above floor, from one of srcFiles into one of dstFiles; a
// nil list means every file.
func (s *DependencySummaries) FilePairs(ctx context.Context, kinds []string, floor model.Confidence, srcFiles, dstFiles []int64) ([]FilePair, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	q := `SELECT DISTINCT src_file_id, dst_file_id FROM file_edges
	       WHERE index_run_id = ? AND kind IN (` + sqlList(kinds) + `)
	         AND confidence IN (` + sqlList(tiersAtLeast(floor)) + `)`
	args := []any{s.runID}
	if srcFiles != nil {
		q += ` AND src_file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(srcFiles))
	}
	if dstFiles != nil {
		q += ` AND dst_file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(dstFiles))
	}
	rows, err := s.tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: file dependencies: %w", err)
	}
	defer rows.Close()
	var out []FilePair
	for rows.Next() {
		var p FilePair
		if err := rows.Scan(&p.Src, &p.Dst); err != nil {
			return nil, fmt.Errorf("registry: file dependencies: scan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EdgesBetween is every edge of the given kinds from a definition in one of
// srcFiles to one in one of dstFiles, as DependencyEdgeRefs returns them.
//
// The join order is fixed: the source files' definitions, then their edges
// through idx_edges_src, each target checked against dstFiles' definitions
// before anything else is read for it. Left to choose, SQLite reads every
// edge of the run (through idx_edges_conf or the unique key) to save a
// lookup, which costs as much as the whole-graph read this replaces. The
// unary + keeps the target and confidence terms off an index for that
// reason.
func (s *DependencySummaries) EdgesBetween(ctx context.Context, srcFiles, dstFiles []int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(srcFiles) == 0 || len(dstFiles) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	q := `SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
	        FROM json_each(?2) t
	        CROSS JOIN symbols ss ON ss.file_id = t.value
	        CROSS JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
	        CROSS JOIN symbols ds ON ds.id = e.dst_id
	       WHERE e.kind IN (` + sqlList(kinds) + `)
	         AND +e.dst_id IN (SELECT id FROM symbols WHERE file_id IN (SELECT value FROM json_each(?3)))`
	rows, err := s.tx.QueryContext(ctx, q, s.runID, jsonIDs(srcFiles), jsonIDs(dstFiles))
	if err != nil {
		return nil, fmt.Errorf("registry: edges between files: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: edges between files: %w", err)
	}
	return out, nil
}

// EdgesWrittenIn is every edge of the given kinds whose evidence is in one of
// paths (slash paths, compared with the evidence in slash form, as the rules
// compare them), and every one with no evidence whose source is in one of
// srcFiles (the rules place such an edge at its source).
func (s *DependencySummaries) EdgesWrittenIn(ctx context.Context, paths []string, srcFiles []int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	ev := `e.evidence_file`
	if filepath.Separator != '/' {
		ev = `replace(e.evidence_file, '` + string(filepath.Separator) + `', '/')`
	}
	list, err := json.Marshal(paths)
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	kl := sqlList(kinds)
	q := `SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
	        FROM edges e
	        JOIN symbols ss ON ss.id = e.src_id
	        JOIN symbols ds ON ds.id = e.dst_id
	       WHERE e.index_run_id = ?1 AND ` + ev + ` IN (SELECT value FROM json_each(?2))
	         AND e.kind IN (` + kl + `)
	      UNION ALL
	      SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
	        FROM symbols ss
	        JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
	        JOIN symbols ds ON ds.id = e.dst_id
	       WHERE ss.file_id IN (SELECT value FROM json_each(?3)) AND e.evidence_file = ''
	         AND e.kind IN (` + kl + `)`
	rows, err := s.tx.QueryContext(ctx, q, s.runID, string(list), jsonIDs(srcFiles))
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	return out, nil
}

// SymbolNames is Registry.SymbolNames inside the transaction.
func (s *DependencySummaries) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return symbolNames(ctx, s.tx, ids)
}
