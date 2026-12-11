package registry

import (
	"context"
	"fmt"
)

// TypeArgs is the generic argument list recorded at one reference site.
type TypeArgs struct {
	// Args is canonical ("Order,int"); meaningful only when Known.
	Args string
	// Language is the language of the file the reference is in.
	Language string
	// Known is false when no reference is there, when it recorded no
	// arguments (migration 0045: '' is unknown), or when the references
	// there disagree.
	Known bool
}

// TypeArgsAt reads the generic arguments of the reference behind an edge,
// found by the edge's evidence: the file and line, and the names it may be
// written as. supertype selects a supertype clause (IMPLEMENTS, EXTENDS),
// otherwise a call.
//
// A line can hold several references. Those named one of names are read when
// there are any, every candidate otherwise; the answer is known only when all
// of them recorded the same arguments. Anything less is unknown, and an
// unknown argument never narrows a dispatch.
func (r *Registry) TypeArgsAt(ctx context.Context, runID int64, path string, line int, names []string, supertype bool) (TypeArgs, error) {
	kindFilter := `r.kind LIKE 'reference.call%'`
	if supertype {
		kindFilter = `(r.kind LIKE '%implementation%' OR r.kind LIKE '%extend%' OR r.kind LIKE '%inherit%')`
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT r.name, r.type_args, f.language
		  FROM symbol_references r JOIN files f ON f.id = r.file_id
		 WHERE r.index_run_id = ? AND f.path = ? AND r.start_line = ? AND `+kindFilter,
		runID, path, line)
	if err != nil {
		return TypeArgs{}, fmt.Errorf("registry: type arguments at %s:%d: %w", path, line, err)
	}
	defer rows.Close()

	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	type site struct{ name, args, lang string }
	var all, named []site
	for rows.Next() {
		var s site
		if err := rows.Scan(&s.name, &s.args, &s.lang); err != nil {
			return TypeArgs{}, err
		}
		all = append(all, s)
		if wanted[s.name] {
			named = append(named, s)
		}
	}
	if err := rows.Err(); err != nil {
		return TypeArgs{}, err
	}
	pick := all
	if len(named) > 0 {
		pick = named
	}
	if len(pick) == 0 || pick[0].args == "" {
		return TypeArgs{}, nil
	}
	for _, s := range pick[1:] {
		if s.args != pick[0].args {
			return TypeArgs{}, nil
		}
	}
	return TypeArgs{Args: pick[0].args, Language: pick[0].lang, Known: true}, nil
}
