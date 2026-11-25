package cli

import (
	stdctx "context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
)

// indexSize is where the space under .graphlume goes: the index database by
// table (each table with its indexes), its write-ahead log and free pages, and
// the other files beside it (compiler indexes, caches).
//
// Measured before anything is made smaller: an index of 1.6 GB on a
// 22,000-file repository could be search text, reference rows or a WAL that
// was never checkpointed, and each has a different fix.
type indexSize struct {
	Database  int64            `json:"database_bytes"`
	WAL       int64            `json:"wal_bytes"`
	FreePages int64            `json:"free_bytes"`
	Runs      int64            `json:"runs"`
	Tables    []tableSize      `json:"tables"`
	Other     map[string]int64 `json:"other_bytes"`
	Total     int64            `json:"total_bytes"`
}

type tableSize struct {
	Table   string `json:"table"`
	Rows    int64  `json:"rows"`
	Data    int64  `json:"data_bytes"`
	Indexes int64  `json:"index_bytes"`
}

// measureIndexSize reads dbstat over the index at dbPath and walks the
// directory that holds it.
func measureIndexSize(ctx stdctx.Context, dbPath string) (indexSize, error) {
	var out indexSize
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return out, err
	}
	defer func() { _ = db.Close() }()

	owner := map[string]string{} // index name -> table
	rows, err := db.QueryContext(ctx, `SELECT name, tbl_name FROM sqlite_schema WHERE type IN ('table','index')`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var n, t string
		if err := rows.Scan(&n, &t); err != nil {
			_ = rows.Close()
			return out, err
		}
		owner[n] = t
	}
	_ = rows.Close()

	byTable := map[string]*tableSize{}
	rows, err = db.QueryContext(ctx, `SELECT name, SUM(pgsize) FROM dbstat GROUP BY name`)
	if err != nil {
		return out, fmt.Errorf("read page sizes (dbstat): %w", err)
	}
	for rows.Next() {
		var name string
		var bytes int64
		if err := rows.Scan(&name, &bytes); err != nil {
			_ = rows.Close()
			return out, err
		}
		table := owner[name]
		if table == "" {
			table = name
		}
		// FTS5 keeps its text and index in shadow tables (files_fts_content,
		// files_fts_data, ...): reported under the virtual table they serve.
		for _, suffix := range []string{"_content", "_data", "_idx", "_docsize", "_config"} {
			if strings.HasSuffix(table, suffix) {
				if base := strings.TrimSuffix(table, suffix); owner[base] != "" {
					table = base
				}
			}
		}
		ts := byTable[table]
		if ts == nil {
			ts = &tableSize{Table: table}
			byTable[table] = ts
		}
		if name == table || owner[name] == name {
			ts.Data += bytes
		} else {
			ts.Indexes += bytes
		}
	}
	_ = rows.Close()

	for t, ts := range byTable {
		if strings.HasPrefix(t, "sqlite_") {
			continue
		}
		var n int64
		// Row counts only for ordinary tables; a quoted name from the schema.
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM "`+strings.ReplaceAll(t, `"`, `""`)+`"`).Scan(&n); err == nil {
			ts.Rows = n
		}
		out.Tables = append(out.Tables, *ts)
	}
	sort.Slice(out.Tables, func(i, j int) bool {
		return out.Tables[i].Data+out.Tables[i].Indexes > out.Tables[j].Data+out.Tables[j].Indexes
	})

	var pageSize, freeList int64
	_ = db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize)
	_ = db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freeList)
	out.FreePages = pageSize * freeList
	_ = db.QueryRowContext(ctx, `SELECT count(*) FROM index_runs`).Scan(&out.Runs)

	if fi, err := os.Stat(dbPath); err == nil {
		out.Database = fi.Size()
	}
	if fi, err := os.Stat(dbPath + "-wal"); err == nil {
		out.WAL = fi.Size()
	}

	out.Other = map[string]int64{}
	dir := filepath.Dir(dbPath)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unreadable entry is left out of the sizes
		}
		info, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		out.Total += info.Size()
		base := filepath.Base(p)
		if strings.HasPrefix(base, filepath.Base(dbPath)) {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		top := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		out.Other[top] += info.Size()
		return nil
	})
	return out, nil
}

// writeIndexSize renders measureIndexSize for a person.
func writeIndexSize(w io.Writer, s indexSize) {
	_, _ = fmt.Fprintf(w, "Index directory: %s in all\n", humanBytes(s.Total))
	_, _ = fmt.Fprintf(w, "  Database:      %s (%d run%s)\n", humanBytes(s.Database), s.Runs, map[bool]string{true: "", false: "s"}[s.Runs == 1])
	_, _ = fmt.Fprintf(w, "  Write-ahead:   %s\n", humanBytes(s.WAL))
	_, _ = fmt.Fprintf(w, "  Free pages:    %s\n", humanBytes(s.FreePages))
	others := make([]string, 0, len(s.Other))
	for k := range s.Other {
		others = append(others, k)
	}
	sort.Slice(others, func(i, j int) bool { return s.Other[others[i]] > s.Other[others[j]] })
	for _, k := range others {
		_, _ = fmt.Fprintf(w, "  %-14s %s\n", k+":", humanBytes(s.Other[k]))
	}
	_, _ = fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TABLE\tROWS\tDATA\tINDEXES\tTOTAL")
	for _, t := range s.Tables {
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\n", t.Table, t.Rows, humanBytes(t.Data), humanBytes(t.Indexes), humanBytes(t.Data+t.Indexes))
	}
	_ = tw.Flush()
	if s.Runs > 1 {
		_, _ = fmt.Fprintf(w, "\n%d runs are stored; one is current. The next `graphlume index` reclaims the rest.\n", s.Runs)
	}
	if s.FreePages > 64<<20 && s.FreePages*5 > s.Database {
		_, _ = fmt.Fprintln(w, "\nMore than a fifth of the database is free pages: `graphlume doctor --vacuum` returns them to the disk.")
	}
}
