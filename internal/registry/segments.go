package registry

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
)

// The segment index (migration 0019) answers "which receivers and imports of
// a run contain this name segment" without reading every distinct receiver
// and import of the run. It over-approximates: the incremental write only
// adds rows, so it may hold receivers and imports no reference or import
// holds any more, and the exact queries that follow (FilesWithReceivers,
// FileIDsImporting) find no file for those. It never omits a live one: a
// Writer, which does not maintain it, clears the run's built marker, and the
// next lookup rebuilds the run's rows from the tables.

// runWideNameScans counts DistinctReceivers and DistinctImportRows calls.
var runWideNameScans atomic.Int64

// RunWideNameScans is how many times DistinctReceivers or DistinctImportRows
// read a whole run's list in this process.
func RunWideNameScans() int64 { return runWideNameScans.Load() }

// NameSegments is a name, receiver or import path split into lower-case
// segments at / \ . : > - $ @ ( ) * & < space , ' " (the split re-resolution
// has always used; moved here from pipeline.segments).
func NameSegments(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		switch r {
		case '/', '\\', '.', ':', '>', '-', '$', '@', '(', ')', '*', '&', '<', ' ', ',', '\'', '"':
			return true
		}
		return false
	})
}

const (
	segmentBuiltQuery    = `SELECT EXISTS (SELECT 1 FROM segment_index_built WHERE index_run_id = ?)`
	insertReceiverSegSQL = `INSERT OR IGNORE INTO receiver_segments (index_run_id, segment, receiver) VALUES (?,?,?)`
	insertImportSegSQL   = `INSERT OR IGNORE INTO import_segments (index_run_id, segment, path, alias) VALUES (?,?,?,?)`
)

// ensureSegmentIndex builds the run's segment rows if its built marker is
// absent. Must not be called by a goroutine holding a write transaction.
func (r *Registry) ensureSegmentIndex(ctx context.Context, runID int64) error {
	var built bool
	if err := r.db.QueryRowContext(ctx, segmentBuiltQuery, runID).Scan(&built); err != nil {
		return fmt.Errorf("registry: segment index: %w", err)
	}
	if built {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: segment index: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, segmentBuiltQuery, runID).Scan(&built); err != nil {
		return fmt.Errorf("registry: segment index: %w", err)
	}
	if built { // another goroutine built it while this one waited for the writer
		return nil
	}
	for _, q := range []string{
		`DELETE FROM receiver_segments WHERE index_run_id = ?`,
		`DELETE FROM import_segments WHERE index_run_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, runID); err != nil {
			return fmt.Errorf("registry: segment index: clear: %w", err)
		}
	}
	// Read both lists fully before inserting: one connection does not
	// interleave an open query with inserts on the same transaction safely.
	receivers, err := txStrings(ctx, tx, `
		SELECT DISTINCT receiver FROM symbol_references INDEXED BY idx_refs_run_receiver
		 WHERE index_run_id = ? AND receiver <> ''`, runID)
	if err != nil {
		return fmt.Errorf("registry: segment index: receivers: %w", err)
	}
	imports, err := txImportRows(ctx, tx, runID)
	if err != nil {
		return fmt.Errorf("registry: segment index: imports: %w", err)
	}
	st := newTxStmts(tx)
	if err := insertReceiverSegments(ctx, st, runID, receivers); err != nil {
		return err
	}
	if err := insertImportSegments(ctx, st, runID, imports); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO segment_index_built (index_run_id) VALUES (?)`, runID); err != nil {
		return fmt.Errorf("registry: segment index: mark built: %w", err)
	}
	return tx.Commit()
}

func txStrings(ctx context.Context, tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func txImportRows(ctx context.Context, tx *sql.Tx, runID int64) ([]ImportRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT path, alias FROM file_imports WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ImportRow
	for rows.Next() {
		var i ImportRow
		if err := rows.Scan(&i.Path, &i.Alias); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func insertReceiverSegments(ctx context.Context, st *txStmts, runID int64, receivers []string) error {
	for _, recv := range receivers {
		for _, seg := range NameSegments(recv) {
			if _, err := st.exec(ctx, insertReceiverSegSQL, runID, seg, recv); err != nil {
				return fmt.Errorf("registry: receiver segment %q: %w", recv, err)
			}
		}
	}
	return nil
}

func insertImportSegments(ctx context.Context, st *txStmts, runID int64, imports []ImportRow) error {
	for _, imp := range imports {
		for _, seg := range append(NameSegments(imp.Path), NameSegments(imp.Alias)...) {
			if _, err := st.exec(ctx, insertImportSegSQL, runID, seg, imp.Path, imp.Alias); err != nil {
				return fmt.Errorf("registry: import segment %q: %w", imp.Path, err)
			}
		}
	}
	return nil
}

// addSegmentsTx adds the segments of refs' receivers and of imports to the
// run's index when the index is built; an unbuilt index is built whole by the
// next lookup, so there is nothing to add to.
func addSegmentsTx(ctx context.Context, st *txStmts, runID int64, refs []Reference, imports []Import) error {
	// One marker read per call: run it unprepared, so the per-row statements
	// stay the only ones the transaction prepares.
	var built bool
	if err := st.tx.QueryRowContext(ctx, segmentBuiltQuery, runID).Scan(&built); err != nil {
		return fmt.Errorf("registry: segment index: %w", err)
	}
	if !built {
		return nil
	}
	seenRecv := map[string]struct{}{}
	var receivers []string
	for _, ref := range refs {
		if ref.Receiver == "" {
			continue
		}
		if _, ok := seenRecv[ref.Receiver]; ok {
			continue
		}
		seenRecv[ref.Receiver] = struct{}{}
		receivers = append(receivers, ref.Receiver)
	}
	seenImp := map[ImportRow]struct{}{}
	var rows []ImportRow
	for _, imp := range imports {
		row := ImportRow{Path: imp.Path, Alias: imp.Alias}
		if _, ok := seenImp[row]; ok {
			continue
		}
		seenImp[row] = struct{}{}
		rows = append(rows, row)
	}
	if err := insertReceiverSegments(ctx, st, runID, receivers); err != nil {
		return err
	}
	return insertImportSegments(ctx, st, runID, rows)
}

// dedupSegments is segs without repeats or empty strings, in first-seen order.
func dedupSegments(segs []string) []string {
	seen := make(map[string]struct{}, len(segs))
	out := make([]string, 0, len(segs))
	for _, s := range segs {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// ReceiversWithSegments is every receiver of the run's references one of whose
// NameSegments is in segs. It may include receivers no reference holds any
// more (the index only grows between full writes); never omits one that does.
// Must not be called by a goroutine holding a write transaction (it may build
// the index).
func (r *Registry) ReceiversWithSegments(ctx context.Context, runID int64, segs []string) ([]string, error) {
	segs = dedupSegments(segs)
	if len(segs) == 0 {
		return nil, nil
	}
	if err := r.ensureSegmentIndex(ctx, runID); err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	var out []string
	for start := 0; start < len(segs); start += idChunk {
		chunk := segs[start:min(start+idChunk, len(segs))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, s := range chunk {
			args = append(args, s)
		}
		got, err := r.strings(ctx, `SELECT DISTINCT receiver FROM receiver_segments
			WHERE index_run_id = ? AND segment IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for _, s := range got {
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// ImportRowsWithSegments is every distinct (path, alias) of the run's imports
// with a NameSegments of path or alias in segs; same over-approximation as
// ReceiversWithSegments, and the same rule about write transactions.
func (r *Registry) ImportRowsWithSegments(ctx context.Context, runID int64, segs []string) ([]ImportRow, error) {
	segs = dedupSegments(segs)
	if len(segs) == 0 {
		return nil, nil
	}
	if err := r.ensureSegmentIndex(ctx, runID); err != nil {
		return nil, err
	}
	seen := map[ImportRow]struct{}{}
	var out []ImportRow
	for start := 0; start < len(segs); start += idChunk {
		chunk := segs[start:min(start+idChunk, len(segs))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, s := range chunk {
			args = append(args, s)
		}
		if err := func() error {
			rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT path, alias FROM import_segments
				WHERE index_run_id = ? AND segment IN (`+placeholders(len(chunk))+`)`, args...)
			if err != nil {
				return fmt.Errorf("registry: imports with segments: %w", err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var i ImportRow
				if err := rows.Scan(&i.Path, &i.Alias); err != nil {
					return err
				}
				if _, ok := seen[i]; !ok {
					seen[i] = struct{}{}
					out = append(out, i)
				}
			}
			return rows.Err()
		}(); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b ImportRow) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Alias, b.Alias)
	})
	return out, nil
}
