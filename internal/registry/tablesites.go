package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TableAccessSite is one statement that reads or writes a table: where it
// is, the code that holds it, and how sure the scan is that it runs as
// written.
type TableAccessSite struct {
	Table    string `json:"table"`
	Access   string `json:"access"`
	Verb     string `json:"verb,omitempty"`
	FilePath string `json:"file_path"`
	Line     int    `json:"line"`
	Symbol   string `json:"symbol,omitempty"`
	// Certain is false for a statement assembled at run time.
	Certain bool `json:"certain"`
}

// TableAccessSites lists the statements that touch one table (name as
// stored: lowercased, unqualified), in path and line order, at most limit
// (0: all), counting only files in within when it is set.
//
// The table report counts accesses; this names them, so "what reads table
// X" is answered with the code that does rather than a number.
func (r *Registry) TableAccessSites(ctx context.Context, runID int64, table, within string, limit int) ([]TableAccessSite, error) {
	if limit <= 0 {
		limit = -1
	}
	where, wargs := withinColumnSQL("f.path", within)
	args := append([]any{table, runID, table, table, table}, wargs...)
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, `
		SELECT CASE WHEN b.id IS NULL THEN ? ELSE lower(b.name) END, a.access, a.verb, f.path, a.start_line,
		       COALESCE(s.name, ''), a.certain
		  FROM table_accesses a
		  JOIN files f ON f.id = a.file_id
		  LEFT JOIN symbols s ON s.id = a.src_symbol_id
		  LEFT JOIN symbols b ON b.id = a.bound_symbol_id
		 WHERE a.index_run_id = ?
		   AND (a.table_name = ? OR lower(b.name) = ?
		        OR b.id IS NULL AND a.table_name GLOB '`+model.EntityRefPrefix+`~' || ? || '@*')`+where+`
		 ORDER BY f.path, a.start_line, a.id
		 LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: table access sites: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TableAccessSite
	for rows.Next() {
		var t TableAccessSite
		if err := rows.Scan(&t.Table, &t.Access, &t.Verb, &t.FilePath, &t.Line, &t.Symbol, &t.Certain); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
