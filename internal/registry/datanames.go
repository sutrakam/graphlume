package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// ConfigKeysReadWithin returns the configuration key names that code in
// within reads, a file or a directory the way EdgeFilter.Within reads it
// ("services/billing/"), most-read first and then by name. Empty within is
// the whole run. Only names: config_usages has no value column.
//
// A key a configuration file declares and no code reads is not listed: the
// question this answers is which settings the code depends on.
func (r *Registry) ConfigKeysReadWithin(ctx context.Context, runID int64, within string) ([]string, error) {
	where, wargs := withinColumnSQL("f.path", within)
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.key_name, COUNT(*)
		  FROM config_usages u JOIN files f ON f.id = u.file_id
		 WHERE u.index_run_id = ?`+where+`
		 GROUP BY u.key_name
		 ORDER BY COUNT(*) DESC, u.key_name`, append([]any{runID}, wargs...)...)
	if err != nil {
		return nil, fmt.Errorf("registry: configuration keys read: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// DataTouch is one table access or configuration read, by name only.
type DataTouch struct {
	// Name is the table (lowercased, unqualified) or the configuration key.
	Name string `json:"name"`
	// Access is READ, WRITE, READ_WRITE, DDL or UNKNOWN for a table, and the
	// read mechanism (env, viper, ...) for a key.
	Access string `json:"access"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	// SymbolID is the definition the access sits in; zero at file scope.
	SymbolID int64 `json:"symbol_id,omitempty"`
	// Certain is false for a statement assembled at run time. Always true
	// for a key.
	Certain bool `json:"certain"`
}

// maxDataTouchArgs bounds the ids and paths one DataTouchedBy call binds.
const maxDataTouchArgs = 400

// DataTouchedBy returns the table accesses and the configuration reads made
// inside the definitions symbolIDs or anywhere in the files paths, each
// ordered by name, path and line. At most maxDataTouchArgs ids and paths are

// unboundModelNote follows the name of an ORM model whose table no file
// here declares, where a table's name would stand.
const unboundModelNote = " (ORM model; no table declared for it here)"

// read; more is an error, not a silently shorter answer.
func (r *Registry) DataTouchedBy(ctx context.Context, runID int64, symbolIDs []int64, paths []string) (tables, keys []DataTouch, err error) {
	if len(symbolIDs)+len(paths) == 0 {
		return nil, nil, nil
	}
	if len(symbolIDs)+len(paths) > maxDataTouchArgs {
		return nil, nil, fmt.Errorf("registry: data touched by %d symbols and files, over the %d one call reads",
			len(symbolIDs)+len(paths), maxDataTouchArgs)
	}
	where := ` WHERE x.index_run_id = ? AND (0`
	args := []any{runID}
	if len(symbolIDs) > 0 {
		where += ` OR x.src_symbol_id IN (?` + strings.Repeat(`,?`, len(symbolIDs)-1) + `)`
		for _, id := range symbolIDs {
			args = append(args, id)
		}
	}
	if len(paths) > 0 {
		where += ` OR f.path IN (?` + strings.Repeat(`,?`, len(paths)-1) + `)`
		for _, p := range paths {
			args = append(args, p)
		}
	}
	where += `)`

	read := func(query string) ([]DataTouch, error) {
		rows, err := r.db.QueryContext(ctx, query+where+` ORDER BY 1, f.path, x.start_line, 2`, args...)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var out []DataTouch
		for rows.Next() {
			var d DataTouch
			if err := rows.Scan(&d.Name, &d.Access, &d.Path, &d.Line, &d.SymbolID, &d.Certain); err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		return out, rows.Err()
	}
	// An access through an ORM model declared in another file is stored as
	// a reference to that model (model.EntityRef), kept so a later resolve
	// can bind it again; it is named here by the table it was bound to.
	tables, err = read(`
		SELECT CASE WHEN x.table_name GLOB '` + model.EntityRefPrefix + `*'
		            THEN COALESCE(lower(t.name), x.table_name) ELSE x.table_name END,
		       x.access, f.path, x.start_line, COALESCE(x.src_symbol_id, 0), x.certain
		  FROM table_accesses x JOIN files f ON f.id = x.file_id
		  LEFT JOIN symbols t ON t.id = x.bound_symbol_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("registry: tables touched: %w", err)
	}
	renamed := false
	kept := tables[:0]
	for _, t := range tables {
		// Not bound: no file here declares the model's table. A receiver
		// that was only a capitalised name (module ormGuessModule, with or
		// without a hint) was never
		// known to be a model, so it is not named at all.
		if _, def, _, ok := model.ParseConventionRef(t.Name); ok {
			t.Name = def
			renamed = true
		} else if mod, class, ok := model.ParseEntityRef(t.Name); ok {
			if strings.HasPrefix(mod, ormGuessModule) || strings.HasPrefix(mod, ormFallbackPrefix) {
				continue
			}
			t.Name = strings.ToLower(class) + unboundModelNote
			renamed = true
		}
		kept = append(kept, t)
	}
	tables = kept
	if renamed {
		sort.SliceStable(tables, func(a, b int) bool {
			x, y := tables[a], tables[b]
			if x.Name != y.Name {
				return x.Name < y.Name
			}
			if x.Path != y.Path {
				return x.Path < y.Path
			}
			if x.Line != y.Line {
				return x.Line < y.Line
			}
			return x.Access < y.Access
		})
	}
	keys, err = read(`
		SELECT x.key_name, x.mechanism, f.path, x.start_line, COALESCE(x.src_symbol_id, 0), 1
		  FROM config_usages x JOIN files f ON f.id = x.file_id`)
	if err != nil {
		return nil, nil, fmt.Errorf("registry: configuration keys read: %w", err)
	}
	return tables, keys, nil
}
