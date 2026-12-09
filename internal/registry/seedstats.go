package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// Seeded planner statistics for an index that is still filling.
//
// Analyze runs after a run is published, so a first build, or a bulk update
// that replaces most of the index, is planned from statistics measured on a
// nearly empty graph (or from none): SQLite then believes every table holds a
// handful of rows and prefers scanning them. The write path and the resolver
// make millions of point lookups during that load, and a scan per lookup is
// the difference between minutes and hours.
//
// SeedPlannerStats writes sqlite_stat1 rows scaled to the number of files the
// run is expected to index, using rough per-file ratios. They only have to be
// right in order of magnitude, which is all the planner uses. The bounded
// ANALYZE after publish still runs and replaces them with measured values.

// Rough rows per indexed file, from the benchmark repositories. Order of
// magnitude is enough: the planner compares a seek against a scan, not two
// seeks.
const (
	symbolsPerFile = 20
	edgesPerFile   = 60
	refsPerFile    = 100
)

// seededTables are the tables the write path and the resolver look up while a
// run fills, with their expected rows per file.
var seededTables = []struct {
	table   string
	perFile int64
}{
	{"files", 1},
	{"symbols", symbolsPerFile},
	{"edges", edgesPerFile},
	{"symbol_references", refsPerFile},
}

// distinctPerColumn estimates how many distinct values a column holds in a
// table of n rows holding files files and syms symbols. The default is
// deliberately selective: an unknown column is assumed to narrow a lookup.
func distinctPerColumn(col string, n, files, syms int64) int64 {
	switch col {
	case "index_run_id":
		return 1
	case "kind", "kind_id", "source_id", "language", "resolution", "confidence", "ref_kind":
		return 8
	case "file_id", "evidence_file_id":
		return files
	case "src_id", "dst_id", "resolved_symbol_id":
		return syms
	case "name", "receiver":
		return max(n/3, 1)
	default:
		return n
	}
}

// SeedPlannerStats writes sqlite_stat1 rows for the write-path tables scaled
// to expectedFiles. A table whose current statistics already describe at
// least as many rows is left alone, so a real measurement is never replaced
// by a smaller guess. A non-positive count does nothing.
func (r *Registry) SeedPlannerStats(ctx context.Context, expectedFiles int) error {
	if expectedFiles <= 0 {
		return nil
	}
	// ANALYZE creates sqlite_stat1 the first time it runs; the bounded form is
	// cheap on a graph that is empty or small, and it is what a refresh does.
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("registry: conn for stats seed: %w", err)
	}
	_, perr := conn.ExecContext(ctx, `PRAGMA analysis_limit=400`)
	var aerr error
	if perr == nil {
		_, aerr = conn.ExecContext(ctx, `ANALYZE sqlite_schema`)
	}
	// Released before the write transaction below: a store with a single
	// connection would otherwise wait on itself.
	_ = conn.Close()
	if perr != nil {
		return fmt.Errorf("registry: seed stats: %w", perr)
	}
	if aerr != nil {
		return fmt.Errorf("registry: seed stats: create statistics table: %w", aerr)
	}

	files := int64(expectedFiles)
	syms := files * symbolsPerFile

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: seed stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, tb := range seededTables {
		n := files * tb.perFile
		idxRows, err := tx.QueryContext(ctx, `SELECT name, "unique" FROM pragma_index_list(?)`, tb.table)
		if err != nil {
			return fmt.Errorf("registry: seed stats: list indexes of %s: %w", tb.table, err)
		}
		type idx struct {
			name   string
			unique bool
		}
		var idxs []idx
		for idxRows.Next() {
			var i idx
			var u int
			if err := idxRows.Scan(&i.name, &u); err != nil {
				_ = idxRows.Close()
				return fmt.Errorf("registry: seed stats: %w", err)
			}
			i.unique = u != 0
			idxs = append(idxs, i)
		}
		if err := idxRows.Err(); err != nil {
			_ = idxRows.Close()
			return fmt.Errorf("registry: seed stats: %w", err)
		}
		_ = idxRows.Close()

		for _, i := range idxs {
			cols, err := indexColumns(ctx, tx, i.name)
			if err != nil {
				return err
			}
			if len(cols) == 0 {
				continue
			}
			var cur string
			err = tx.QueryRowContext(ctx, `SELECT stat FROM sqlite_stat1 WHERE tbl = ? AND idx = ?`, tb.table, i.name).Scan(&cur)
			if err == nil && statRows(cur) >= n {
				continue
			}
			var b strings.Builder
			b.WriteString(strconv.FormatInt(n, 10))
			distinct := int64(1)
			for k, c := range cols {
				distinct = min(n, distinct*distinctPerColumn(c, n, files, syms))
				if i.unique && k == len(cols)-1 {
					distinct = n
				}
				b.WriteByte(' ')
				b.WriteString(strconv.FormatInt(max(n/max(distinct, 1), 1), 10))
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM sqlite_stat1 WHERE tbl = ? AND idx = ?`, tb.table, i.name); err != nil {
				return fmt.Errorf("registry: seed stats: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_stat1(tbl, idx, stat) VALUES (?, ?, ?)`, tb.table, i.name, b.String()); err != nil {
				return fmt.Errorf("registry: seed stats: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: seed stats: commit: %w", err)
	}
	// Connections read sqlite_stat1 when they load the schema. The writer's
	// connection does the write-path lookups, so it reloads now (ANALYZE on a
	// table with no index leaves the seeded rows alone); the reader pool
	// reloads as its idle connections are replaced (see Analyze).
	if _, err := r.db.Writer().ExecContext(ctx, `ANALYZE sqlite_schema`); err != nil {
		return fmt.Errorf("registry: seed stats: reload: %w", err)
	}
	// An in-memory store lives only while a connection is open, so it is not
	// recycled; it has one connection and nothing stale to drop.
	if r.db.Path() != "" {
		r.db.RecycleIdle()
	}
	return nil
}

func indexColumns(ctx context.Context, tx interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, index string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_index_info(?) ORDER BY seqno`, index)
	if err != nil {
		return nil, fmt.Errorf("registry: seed stats: columns of %s: %w", index, err)
	}
	defer func() { _ = rows.Close() }()
	var cols []string
	for rows.Next() {
		var c sql.NullString
		if err := rows.Scan(&c); err != nil {
			return nil, fmt.Errorf("registry: seed stats: %w", err)
		}
		cols = append(cols, c.String)
	}
	return cols, rows.Err()
}

// statRows is the row count a sqlite_stat1 stat string starts with.
func statRows(stat string) int64 {
	first, _, _ := strings.Cut(stat, " ")
	n, _ := strconv.ParseInt(first, 10, 64)
	return n
}
