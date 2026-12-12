package registry

import (
	"context"
	"fmt"
	"strings"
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
	// Receiver is, for a call, the receiver recorded on it ("" when none,
	// or when the references read disagree on it). A call's arguments are
	// those of its receiver's type, so they speak for the interface only
	// when the receiver is the interface.
	Receiver string
}

// TypeArgsAt reads the generic arguments of the reference behind an edge,
// found by the edge's evidence: the file and line, and the names it may be
// written as. supertype selects a supertype clause (IMPLEMENTS, EXTENDS),
// otherwise a call.
//
// A line can hold several references. Those named one of names are read when
// there are any; for a call, every candidate otherwise. A supertype read with
// no named reference on the line is unknown: the clause there may be for
// another supertype, whose arguments say nothing about this one. The answer
// is known only when all references read recorded the same arguments.
// Anything less is unknown, and an unknown argument never narrows a dispatch.
func (r *Registry) TypeArgsAt(ctx context.Context, runID int64, path string, line int, names []string, supertype bool) (TypeArgs, error) {
	got, err := r.TypeArgsAtLines(ctx, runID, path, []int{line}, names, supertype)
	if err != nil {
		return TypeArgs{}, err
	}
	return got[line], nil
}

// typeArgsLineChunk bounds the lines read by one statement, under SQLite's
// bound-parameter limit.
const typeArgsLineChunk = 400

// TypeArgsAtLines is TypeArgsAt for several lines of one file, read in one
// statement (per chunk of lines) rather than one per line: the callers of a
// widely used generic member are many edges, often in few files. A line with
// nothing known is absent from the map, which reads as unknown.
func (r *Registry) TypeArgsAtLines(ctx context.Context, runID int64, path string, lines []int, names []string, supertype bool) (map[int]TypeArgs, error) {
	kindFilter := `r.kind LIKE 'reference.call%'`
	if supertype {
		kindFilter = `(r.kind LIKE '%implementation%' OR r.kind LIKE '%extend%' OR r.kind LIKE '%inherit%')`
	}
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	type site struct{ name, args, lang, recv string }
	all := map[int][]site{}
	uniq := make([]int, 0, len(lines))
	seen := make(map[int]bool, len(lines))
	for _, l := range lines {
		if !seen[l] {
			seen[l] = true
			uniq = append(uniq, l)
		}
	}
	for start := 0; start < len(uniq); start += typeArgsLineChunk {
		chunk := uniq[start:min(start+typeArgsLineChunk, len(uniq))]
		args := make([]any, 0, len(chunk)+2)
		args = append(args, runID, path)
		for _, l := range chunk {
			args = append(args, l)
		}
		rows, err := r.db.QueryContext(ctx, `
		SELECT r.start_line, r.name, r.type_args, f.language, r.receiver
		  FROM symbol_references r JOIN files f ON f.id = r.file_id
		 WHERE r.index_run_id = ? AND f.path = ? AND r.start_line IN (?`+strings.Repeat(",?", len(chunk)-1)+`) AND `+kindFilter,
			args...)
		if err != nil {
			return nil, fmt.Errorf("registry: type arguments in %s: %w", path, err)
		}
		for rows.Next() {
			var line int
			var s site
			if err := rows.Scan(&line, &s.name, &s.args, &s.lang, &s.recv); err != nil {
				_ = rows.Close()
				return nil, err
			}
			all[line] = append(all[line], s)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}

	out := make(map[int]TypeArgs, len(all))
	for line, sites := range all {
		var named []site
		for _, s := range sites {
			if wanted[s.name] {
				named = append(named, s)
			}
		}
		pick := named
		if len(named) == 0 && !supertype {
			pick = sites
		}
		if len(pick) == 0 || pick[0].args == "" {
			continue
		}
		recv, agree := pick[0].recv, true
		for _, s := range pick[1:] {
			if s.args != pick[0].args {
				agree = false
				break
			}
			if s.recv != recv {
				recv = ""
			}
		}
		if !agree {
			continue
		}
		if supertype {
			recv = ""
		}
		out[line] = TypeArgs{Args: pick[0].args, Language: pick[0].lang, Known: true, Receiver: recv}
	}
	return out, nil
}
