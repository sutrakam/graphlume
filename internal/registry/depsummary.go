package registry

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

// Dependency summaries (migration 0006): the dependency graph summed for the
// whole-graph policy rules. dep_file_dirs holds each file's directory as the
// rules compute it, dep_dir_edges the strongest dependency between two
// directories, dep_symbol_fanout each definition's distinct targets at each
// floor. They are kept with the file rollups (depsummary_write.go) and read
// only while they describe the run (DependencySummaries.Fresh).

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
