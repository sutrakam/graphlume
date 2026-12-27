package db

import (
	"slices"
	"strings"
)

// tableRef is one table a clause names: its name, the alias written after it
// or "", both lowercased, and the token index of the name.
type tableRef struct {
	name, alias string
	at          int
}

// is reports whether the statement can call the table s.
func (r tableRef) is(s string) bool { return r.alias == s || r.name == s }

// setAccess fills Tables, Access and the access of each table. written are
// the tables the statement writes, read those its clauses read; a table in
// both is read and written.
func (s *Statement) setAccess(written, read []string) {
	s.Tables = dedupeLower(append(slices.Clone(written), read...))
	written, read = dedupeLower(written), dedupeLower(read)
	s.modes = make([]Access, len(s.Tables))
	for i, t := range s.Tables {
		switch w, r := slices.Contains(written, t), slices.Contains(read, t); {
		case w && r:
			s.modes[i] = AccessReadWrite
		case w:
			s.modes[i] = AccessWrite
		default:
			s.modes[i] = AccessRead
		}
	}
	switch {
	case len(read) == 0:
		s.Access = AccessWrite
	case len(written) == 0:
		s.Access = AccessRead
	default:
		s.Access = AccessReadWrite
	}
}

// statementAccess splits the tables of a SELECT, INSERT, UPDATE, DELETE or
// MERGE into those it writes and those it reads.
//
// The clause that names what is written is not a read of it: the FROM of a
// DELETE, or the FROM that only declares the alias being updated
// (`UPDATE o SET ... FROM orders o`).
func statementAccess(verb string, toks []string) (written, read []string) {
	from := []string{"FROM", "JOIN"}
	if verb == "DELETE" || verb == "MERGE" {
		from = append(from, "USING")
	}
	refs := tableRefsAfter(toks, from...)
	declares := map[int]bool{} // positions in toks that name a written table
	write := func(r tableRef) {
		written = append(written, r.name)
		declares[r.at] = true
	}

	main := mainVerbAt(toks)
	switch verb {
	case "INSERT":
		written = tablesAfter(toks, "INTO")
	case "MERGE":
		if r, ok := refAt(toks, main+1); ok { // MERGE INTO t, or SQL Server's MERGE t
			write(r)
		}
	case "UPDATE":
		target, ok := refAt(toks, main+1)
		if !ok {
			break
		}
		if i := slices.IndexFunc(refs, func(r tableRef) bool { return r.alias == target.name && r.name != target.name }); i >= 0 {
			write(refs[i])
			break
		}
		// MySQL's multi-table form writes the tables its SET assigns to.
		all, assigned := joinedUpdate(toks, target)
		for _, q := range assigned {
			if i := slices.IndexFunc(all, func(r tableRef) bool { return r.is(q) }); i >= 0 {
				write(all[i])
			}
		}
		if len(written) == 0 {
			write(target)
		} else if !declares[target.at] {
			read = append(read, target.name)
		}
	case "DELETE":
		at := main + 1
		var listed []string // DELETE o, l FROM orders o JOIN lines l
		for ; at < len(toks) && upperASCII(toks[at]) != "FROM"; at++ {
			listed = append(listed, strings.ToLower(unqualifiedIdent(strings.TrimSuffix(toks[at], ".*"))))
		}
		for _, r := range refs {
			if r.at > at && r.name != "" && slices.ContainsFunc(listed, r.is) {
				write(r)
			}
		}
		if len(written) > 0 {
			break
		}
		target, ok := refAt(toks, at+1)
		if !ok {
			break
		}
		declares[target.at] = true
		// DELETE FROM o USING orders o: the alias of a later clause.
		if i := slices.IndexFunc(refs, func(r tableRef) bool { return r.alias == target.name && r.name != target.name }); i >= 0 {
			target = refs[i]
		}
		write(target)
	}

	// A data-modifying expression of the WITH writes its table whatever the
	// statement does with the rows it returns.
	for i := 1; i < main; i++ {
		if toks[i-1] != "(" {
			continue
		}
		at := 0
		switch up := upperASCII(toks[i]); {
		case up == "UPDATE":
			at = i + 1
		case (up == "DELETE" || up == "INSERT") && i+1 < main:
			at = i + 2
		default:
			continue
		}
		if r, ok := refAt(toks, at); ok {
			write(r)
		}
	}

	for _, r := range refs {
		if !declares[r.at] {
			read = append(read, r.name)
		}
	}
	return written, read
}

// refAt is the table named at or after token i.
func refAt(toks []string, i int) (tableRef, bool) {
	name, at := nextIdentifier(toks, i)
	if name == "" {
		return tableRef{}, false
	}
	return tableRef{name: strings.ToLower(name), alias: aliasAfter(toks, at), at: at}, true
}

// mainVerbAt is the index of the statement's own verb, past a leading WITH.
func mainVerbAt(toks []string) int {
	if len(toks) > 0 && upperASCII(toks[0]) == "WITH" {
		_, at := verbAfterCTE(toks)
		return at
	}
	return 0
}

// joinedUpdate reads `UPDATE a JOIN b ON ... SET b.x = 1`: the tables before
// the SET, and the qualifier of each column it assigns to. Both are nil for
// an UPDATE of one table, and when an assigned column is written bare, which
// does not say whose it is.
func joinedUpdate(toks []string, target tableRef) (tables []tableRef, assigned []string) {
	depth, set := 0, -1
	for i := target.at + 1; i < len(toks); i++ {
		switch up := upperASCII(toks[i]); {
		case up == "(":
			depth++
		case up == ")":
			depth--
		case depth == 0 && up == "SET":
			set = i
		}
		if set >= 0 {
			break
		}
	}
	if set < 0 {
		return nil, nil
	}
	tables = tableRefsAfter(toks[:set], "JOIN")
	if len(tables) == 0 {
		return nil, nil
	}
	tables = append(tables, target)

	depth = 0
	column := true // the next word at depth 0 is an assigned column
	for _, tok := range toks[set+1:] {
		switch up := upperASCII(tok); {
		case up == "(":
			depth++
		case up == ")":
			depth--
		case depth > 0:
		case up == ",":
			column = true
		case up == "WHERE" || up == "ORDER" || up == "LIMIT":
			return tables, assigned
		case column:
			column = false
			name, _, _ := strings.Cut(tok, "=")
			parts, ok := nameParts(name)
			if !ok || len(parts) < 2 {
				return nil, nil
			}
			assigned = append(assigned, strings.ToLower(parts[len(parts)-2].text))
		}
	}
	return tables, assigned
}

// notAlias are the words that follow a table and are not its alias, beside
// the sqlKeywords.
var notAlias = map[string]bool{
	"NATURAL": true, "STRAIGHT_JOIN": true, "FOR": true, "FETCH": true, "WINDOW": true,
	"OUTPUT": true, "PARTITION": true, "TABLESAMPLE": true, "FORCE": true, "USE": true, "IGNORE": true,
	"INTERSECT": true, "EXCEPT": true, "MINUS": true,
}

// aliasAfter is the alias written after the table at toks[at], lowercased, or
// "" when a clause follows it.
func aliasAfter(toks []string, at int) string {
	i := at + 1
	if i < len(toks) && upperASCII(toks[i]) == "AS" {
		i++
	}
	if i >= len(toks) || !isIdentifier(toks[i]) || notAlias[upperASCII(toks[i])] {
		return ""
	}
	return strings.ToLower(unqualifiedIdent(toks[i]))
}
