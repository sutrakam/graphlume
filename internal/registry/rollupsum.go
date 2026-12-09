package registry

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The full sum of a run's rollups (file_edges) and dependency summaries
// (dep_dir_edges, dep_symbol_fanout, dep_file_out) in one pass: the run's
// definitions and then its edges are read once, in table order, every sum is
// kept in Go, and each table is then brought to the sums by writing only the
// rows that differ. Summed in SQL, each table read every edge again, joined
// to both of its ends, and the run's rows were deleted and written back even
// where nothing had changed; on a 100,000-symbol index that was several
// seconds that `CommitRun` and every `resolve` paid. The scoped update
// (updateTouchedFiles, updateTouchedDepSummaries) stays in SQL: it reads a
// handful of files.
//
// Each sum is what the SQL of the scoped update computes for every file:
// file_edges groups every edge whose two ends are in different files by the
// two files, kind and confidence; the dependency summaries count edges of
// model.DependencyKinds between files of the run that have a path
// (dep_file_dirs), as depDirEdgesSQL, depFanoutSQL and depEdgesFrom describe.
// The parity and doctor tests compare the two.

// rollupSym is what the sum needs of a definition.
type rollupSym struct {
	file int64
	top  bool
	line int
}

// fileEdgeKey is a file_edges primary key within a run.
type fileEdgeKey struct {
	src, dst   int64
	kind, conf string
}

// runSums are a run's rollups and dependency summaries, summed in Go.
type runSums struct {
	fileEdges map[fileEdgeKey]int
	dirEdges  map[[2]string][2]int // (src dir, dst dir) -> rank over all sources, over non-test ones
	fanout    map[int64][4]int     // definition -> n_low, n_medium, n_high, n_exact
	out       map[int64][]byte     // source file -> its packed dependency edges
}

// sumRun reads the run's definitions and edges once and sums them. files are
// the run's files with a path (dep_file_dirs).
func sumRun(ctx context.Context, q rowsQuerier, runID int64, files []fileDir) (*runSums, error) {
	syms := map[int64]rollupSym{}
	if err := readRollupSyms(ctx, q,
		`SELECT id, file_id, kind = 'file', start_line FROM symbols NOT INDEXED WHERE index_run_id = ?`, runID, syms); err != nil {
		return nil, err
	}

	type edge struct {
		src, dst   int64
		kind, conf string
		evFile     string
		evLine     int
	}
	dirOfFile := make(map[int64]fileDir, len(files))
	for _, f := range files {
		dirOfFile[f.id] = f
	}
	dep := map[string]bool{}
	for _, k := range model.DependencyKinds {
		dep[k] = true
	}
	s := &runSums{fileEdges: map[fileEdgeKey]int{}, dirEdges: map[[2]string][2]int{}, fanout: map[int64][4]int{}, out: map[int64][]byte{}}
	type fan struct {
		src, dst int64
		rank     int
	}
	var fans []fan
	// Every dependency edge of the run, by source file, until it is packed:
	// kept compact (the rest of a DependencyEdgeRef is read from syms when
	// each file is packed), since all of them are held at once.
	type depEdge struct {
		src, dst   int64
		evFile     string
		evLine     int
		kind, conf uint8 // indexes into model.DependencyKinds and depConfidences
	}
	kindIdx := map[string]uint8{}
	for i, k := range model.DependencyKinds {
		kindIdx[k] = uint8(i)
	}
	confIdx := map[string]uint8{}
	for i, c := range depConfidences {
		confIdx[string(c)] = uint8(i)
	}
	refs := map[int64][]depEdge{}
	badConf := "" // a dependency edge's confidence no packed form numbers
	// add sums one edge whose two ends are known.
	add := func(e edge) {
		ss, ds := syms[e.src], syms[e.dst]
		if ss.file < 0 || ds.file < 0 {
			return // an end that no longer exists: no join row
		}
		if ss.file != ds.file {
			s.fileEdges[fileEdgeKey{ss.file, ds.file, e.kind, e.conf}]++
		}
		if !dep[e.kind] {
			return
		}
		sd, srcHasDir := dirOfFile[ss.file]
		if !srcHasDir {
			return
		}
		c, ok := confIdx[e.conf]
		if !ok {
			badConf = e.conf
			return
		}
		refs[ss.file] = append(refs[ss.file], depEdge{src: e.src, dst: e.dst,
			evFile: e.evFile, evLine: e.evLine, kind: kindIdx[e.kind], conf: c})
		dd, dstHasDir := dirOfFile[ds.file]
		rank := model.Confidence(e.conf).Rank()
		if !dstHasDir || rank == 0 {
			return
		}
		fans = append(fans, fan{e.src, e.dst, rank})
		if sd.dir != dd.dir {
			k := [2]string{sd.dir, dd.dir}
			r := s.dirEdges[k]
			r[0] = max(r[0], rank)
			if !sd.test {
				r[1] = max(r[1], rank)
			}
			s.dirEdges[k] = r
		}
	}

	rows, err := q.QueryContext(ctx, `
		SELECT src_id, dst_id, `+store.EdgeKindName("")+`, confidence, `+store.EdgeEvidenceFile("")+`, evidence_line
		  FROM edges NOT INDEXED WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: file rollup: read edges: %w", err)
	}
	interned := map[string]string{}
	intern := func(b []byte) string {
		if s, ok := interned[string(b)]; ok {
			return s
		}
		s := string(b)
		interned[s] = s
		return s
	}
	// An edge's end may be a definition of another run (the SQL sums join
	// symbols by id alone): such edges wait until those are read by id.
	var later []edge
	var missing []int64
	var kind, conf, ev sql.RawBytes
	for rows.Next() {
		var e edge
		if err := rows.Scan(&e.src, &e.dst, &kind, &conf, &ev, &e.evLine); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: file rollup: read edges: %w", err)
		}
		e.kind, e.conf, e.evFile = intern(kind), intern(conf), intern(ev)
		_, ok1 := syms[e.src]
		_, ok2 := syms[e.dst]
		if ok1 && ok2 {
			add(e)
			continue
		}
		later = append(later, e)
		for _, id := range [2]int64{e.src, e.dst} {
			if _, ok := syms[id]; !ok {
				missing = append(missing, id)
				syms[id] = rollupSym{file: -1} // placeholder until read
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("registry: file rollup: read edges: %w", err)
	}
	_ = rows.Close()
	if len(missing) > 0 {
		if err := readRollupSyms(ctx, q,
			`SELECT id, file_id, kind = 'file', start_line FROM symbols WHERE id IN (SELECT value FROM json_each(?))`,
			jsonIDs(missing), syms); err != nil {
			return nil, err
		}
	}
	for _, e := range later {
		add(e)
	}

	// Each definition's distinct targets at or above each rank: the
	// strongest edge to each target, then counted per floor.
	slices.SortFunc(fans, func(a, b fan) int {
		if c := cmp.Compare(a.src, b.src); c != 0 {
			return c
		}
		return cmp.Compare(a.dst, b.dst)
	})
	for i := 0; i < len(fans); {
		j, best := i, 0
		for ; j < len(fans) && fans[j].src == fans[i].src && fans[j].dst == fans[i].dst; j++ {
			best = max(best, fans[j].rank)
		}
		c := s.fanout[fans[i].src]
		for r := 0; r < best && r < 4; r++ {
			c[r]++
		}
		s.fanout[fans[i].src] = c
		i = j
	}

	if badConf != "" {
		return nil, fmt.Errorf("registry: dependency summaries: edge confidence %q is not a known tier", badConf)
	}
	var full []DependencyEdgeRef
	for f, rs := range refs {
		full = full[:0]
		for _, e := range rs {
			ss := syms[e.src]
			full = append(full, DependencyEdgeRef{SrcID: e.src, DstID: e.dst,
				Kind: model.EdgeKind(model.DependencyKinds[e.kind]), Confidence: depConfidences[e.conf],
				EvidenceFile: e.evFile, EvidenceLine: e.evLine,
				SrcTopLevel: ss.top, SrcFileID: f, DstFileID: syms[e.dst].file, SrcLine: ss.line})
		}
		packed, err := encodeDepOut(full)
		if err != nil {
			return nil, fmt.Errorf("registry: dependency summaries: pack the edges of file %d: %w", f, err)
		}
		s.out[f] = packed
	}
	return s, nil
}

// readRollupSyms adds the definitions query returns (id, file, top level,
// start line) to syms.
func readRollupSyms(ctx context.Context, q rowsQuerier, query string, arg any, syms map[int64]rollupSym) error {
	rows, err := q.QueryContext(ctx, query, arg)
	if err != nil {
		return fmt.Errorf("registry: file rollup: read definitions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s rollupSym
		if err := rows.Scan(&id, &s.file, &s.top, &s.line); err != nil {
			return fmt.Errorf("registry: file rollup: read definitions: %w", err)
		}
		syms[id] = s
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("registry: file rollup: read definitions: %w", err)
	}
	return nil
}

// writeSums brings the run's file_edges, dep_dir_edges, dep_symbol_fanout
// and dep_file_out rows to s, writing only the rows that differ.
func (s *runSums) write(ctx context.Context, tx rollupTx, runID int64) error {
	// file_edges.
	keep := map[fileEdgeKey]int{}
	var stale []fileEdgeKey
	rows, err := tx.QueryContext(ctx,
		`SELECT src_file_id, dst_file_id, kind, confidence, n FROM file_edges WHERE index_run_id = ?`, runID)
	if err != nil {
		return fmt.Errorf("registry: file rollup: read file edges: %w", err)
	}
	for rows.Next() {
		var k fileEdgeKey
		var n int
		if err := rows.Scan(&k.src, &k.dst, &k.kind, &k.conf, &n); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: file rollup: read file edges: %w", err)
		}
		if want, ok := s.fileEdges[k]; ok && want == n {
			keep[k] = n
		} else if !ok {
			stale = append(stale, k)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("registry: file rollup: read file edges: %w", err)
	}
	_ = rows.Close()
	var fresh []fileEdgeKey
	for k := range s.fileEdges {
		if _, ok := keep[k]; !ok {
			fresh = append(fresh, k)
		}
	}
	// In key order, so the writes go through the primary key in order.
	slices.SortFunc(stale, compareFileEdgeKeys)
	slices.SortFunc(fresh, compareFileEdgeKeys)
	del := make([][]any, len(stale))
	for i, k := range stale {
		del[i] = []any{k.src, k.dst, k.kind, k.conf}
	}
	put := make([][]any, len(fresh))
	for i, k := range fresh {
		put[i] = []any{k.src, k.dst, k.kind, k.conf, s.fileEdges[k]}
	}
	if err := execRows(ctx, tx, runID, del, `
		DELETE FROM file_edges WHERE index_run_id = ?1
		   AND (src_file_id, dst_file_id, kind, confidence) IN
		       (SELECT value->>0, value->>1, value->>2, value->>3 FROM json_each(?2))`); err != nil {
		return fmt.Errorf("registry: file rollup: clear file edges: %w", err)
	}
	if err := execRows(ctx, tx, runID, put, `
		INSERT OR REPLACE INTO file_edges (index_run_id, src_file_id, dst_file_id, kind, confidence, n)
		SELECT ?1, value->>0, value->>1, value->>2, value->>3, value->>4 FROM json_each(?2)`); err != nil {
		return fmt.Errorf("registry: file rollup: sum file edges: %w", err)
	}

	// dep_dir_edges: thousands of rows, rewritten whole.
	if _, err := tx.ExecContext(ctx, `DELETE FROM dep_dir_edges WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear directory edges: %w", err)
	}
	dirKeys := make([][2]string, 0, len(s.dirEdges))
	for k := range s.dirEdges {
		dirKeys = append(dirKeys, k)
	}
	slices.SortFunc(dirKeys, func(a, b [2]string) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return cmp.Compare(a[1], b[1])
	})
	put = put[:0]
	for _, k := range dirKeys {
		r := s.dirEdges[k]
		put = append(put, []any{k[0], k[1], r[0], r[1]})
	}
	if err := execRows(ctx, tx, runID, put, `
		INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)
		SELECT ?1, value->>0, value->>1, value->>2, value->>3 FROM json_each(?2)`); err != nil {
		return fmt.Errorf("registry: dependency summaries: sum directory edges: %w", err)
	}

	// dep_symbol_fanout.
	var delIDs []int64
	keepFan := map[int64]bool{}
	rows, err = tx.QueryContext(ctx,
		`SELECT src_id, n_low, n_medium, n_high, n_exact FROM dep_symbol_fanout WHERE index_run_id = ?`, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read fan-out: %w", err)
	}
	for rows.Next() {
		var id int64
		var c [4]int
		if err := rows.Scan(&id, &c[0], &c[1], &c[2], &c[3]); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: dependency summaries: read fan-out: %w", err)
		}
		if want, ok := s.fanout[id]; ok && want == c {
			keepFan[id] = true
		} else if !ok {
			delIDs = append(delIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("registry: dependency summaries: read fan-out: %w", err)
	}
	_ = rows.Close()
	var fanIDs []int64
	for id := range s.fanout {
		if !keepFan[id] {
			fanIDs = append(fanIDs, id)
		}
	}
	slices.Sort(fanIDs)
	put = put[:0]
	for _, id := range fanIDs {
		c := s.fanout[id]
		put = append(put, []any{id, c[0], c[1], c[2], c[3]})
	}
	if err := execIDs(ctx, tx, runID, delIDs,
		`DELETE FROM dep_symbol_fanout WHERE index_run_id = ?1 AND src_id IN (SELECT value FROM json_each(?2))`); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear fan-out: %w", err)
	}
	if err := execRows(ctx, tx, runID, put, `
		INSERT OR REPLACE INTO dep_symbol_fanout (index_run_id, src_id, n_low, n_medium, n_high, n_exact)
		SELECT ?1, value->>0, value->>1, value->>2, value->>3, value->>4 FROM json_each(?2)`); err != nil {
		return fmt.Errorf("registry: dependency summaries: count fan-out: %w", err)
	}

	// dep_file_out.
	delIDs = delIDs[:0]
	same := map[int64]bool{}
	rows, err = tx.QueryContext(ctx, `SELECT file_id, edges FROM dep_file_out WHERE index_run_id = ?`, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read edges of files: %w", err)
	}
	for rows.Next() {
		var id int64
		var packed sql.RawBytes
		if err := rows.Scan(&id, &packed); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: dependency summaries: read edges of files: %w", err)
		}
		if want, ok := s.out[id]; ok && bytes.Equal(want, packed) {
			same[id] = true
		} else {
			delIDs = append(delIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("registry: dependency summaries: read edges of files: %w", err)
	}
	_ = rows.Close()
	if err := execIDs(ctx, tx, runID, delIDs,
		`DELETE FROM dep_file_out WHERE file_id IN (SELECT value FROM json_each(?2)) AND index_run_id = ?1`); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear edges of files: %w", err)
	}
	ids := make([]int64, 0, len(s.out))
	for id := range s.out {
		if !same[id] {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO dep_file_out (file_id, index_run_id, edges) VALUES (?, ?, ?)`, id, runID, s.out[id]); err != nil {
			return fmt.Errorf("registry: dependency summaries: store the edges of file %d: %w", id, err)
		}
	}
	return nil
}

// rowBatch is how many rows one statement writes: large enough that a
// statement's cost is its rows (each statement journals the pages it first
// touches), small enough to keep each JSON argument a few megabytes.
const rowBatch = 65536

// execRows runs query once per batch of rows, with the run as ?1 and the
// batch as a JSON array of arrays as ?2.
func execRows(ctx context.Context, tx execer, runID int64, rows [][]any, query string) error {
	for start := 0; start < len(rows); start += rowBatch {
		b, err := json.Marshal(rows[start:min(start+rowBatch, len(rows))])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, query, runID, string(b)); err != nil {
			return err
		}
	}
	return nil
}

// execIDs is execRows for a list of ids (?2 a JSON array of integers).
func execIDs(ctx context.Context, tx execer, runID int64, ids []int64, query string) error {
	for start := 0; start < len(ids); start += rowBatch {
		if _, err := tx.ExecContext(ctx, query, runID, jsonIDs(ids[start:min(start+rowBatch, len(ids))])); err != nil {
			return err
		}
	}
	return nil
}

// compareFileEdgeKeys orders file_edges keys as its primary key does.
func compareFileEdgeKeys(a, b fileEdgeKey) int {
	if c := cmp.Compare(a.src, b.src); c != 0 {
		return c
	}
	if c := cmp.Compare(a.dst, b.dst); c != 0 {
		return c
	}
	if c := cmp.Compare(a.kind, b.kind); c != 0 {
		return c
	}
	return cmp.Compare(a.conf, b.conf)
}
