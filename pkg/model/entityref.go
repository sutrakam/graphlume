package model

import "strings"

// EntityRefPrefix marks a staged table access whose "table" is really a
// reference to an ORM model declared in another file: EntityRef(module,
// class). The extractor (internal/analyze/db) writes it; the binding pass
// (internal/registry) resolves it to the table that class declares with
// __tablename__, or leaves it unbound when the repository says nothing or
// says two different things. Kept here so neither has to import the other.
const EntityRefPrefix = "@entity:"

// EntityRef names an ORM model by the module it was imported from and its
// class name.
func EntityRef(module, class string) string { return EntityRefPrefix + module + ":" + class }

// ParseEntityRef splits an EntityRef; ok is false for an ordinary table name.
func ParseEntityRef(s string) (module, class string, ok bool) {
	if !strings.HasPrefix(s, EntityRefPrefix) {
		return "", "", false
	}
	rest := s[len(EntityRefPrefix):]
	i := strings.LastIndexByte(rest, ':')
	if i < 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// ConventionRef is an EntityRef to a type whose table is table unless the
// type says otherwise somewhere in its own package: pkg is the package's
// import path, or "." for the package of the file that uses it. Unlike a
// plain EntityRef it always names a table, the ORM's default one.
func ConventionRef(table, pkg, class string) string {
	return EntityRef("~"+table+"@"+pkg, class)
}

// ConventionTable is the signature of a table node whose name is the ORM's
// default for a model, not one the source states, where another file decides
// whether the default holds: it can go or come back when that file changes.
const ConventionTable = "named by the ORM's default convention"

// InheritRef is an EntityRef to a class of the same file whose table depends
// on what it inherits, and its bases are declared elsewhere. Whether the class
// is a model at all, and whose table it uses, is worked out by the binding
// pass, which can see the bases.
type InheritRef struct {
	Class string
	// Table is the class's own table, the ORM's default name for it.
	Table string
	// Rule says whose table a model that inherits from a concrete model uses.
	Rule InheritRule
	// Bases are the bases the file cannot settle, by the module each is
	// imported from ("" where the language or the file states none).
	Bases []InheritBase
}

// InheritBase is one base class.
type InheritBase struct{ Module, Class string }

// InheritRule is an ORM's rule for a model that inherits from a concrete one.
type InheritRule string

const (
	// InheritOwn: a table of its own (Django's multi-table inheritance).
	InheritOwn InheritRule = "own"
	// InheritShared: the concrete base's table, and its own when every base
	// is abstract (Rails' single-table inheritance).
	InheritShared InheritRule = "shared"
	// InheritProxy: always the base's table (a Django proxy model).
	InheritProxy InheritRule = "proxy"
)

const inheritMark = "~<"

func (r InheritRef) String() string {
	parts := []string{string(r.Rule), r.Table}
	for _, b := range r.Bases {
		parts = append(parts, b.Module+"|"+b.Class)
	}
	return EntityRef(inheritMark+strings.Join(parts, "/"), r.Class)
}

// ParseInheritRef reads an InheritRef back; ok is false for anything else.
func ParseInheritRef(s string) (r InheritRef, ok bool) {
	module, class, ok := ParseEntityRef(s)
	if !ok || !strings.HasPrefix(module, inheritMark) {
		return r, false
	}
	parts := strings.Split(module[len(inheritMark):], "/")
	if len(parts) < 3 {
		return r, false
	}
	r = InheritRef{Class: class, Rule: InheritRule(parts[0]), Table: parts[1]}
	for _, p := range parts[2:] {
		mod, name, ok := strings.Cut(p, "|")
		if !ok {
			return InheritRef{}, false
		}
		r.Bases = append(r.Bases, InheritBase{mod, name})
	}
	return r, true
}

// ParseConventionRef splits a ConventionRef; ok is false for anything else.
func ParseConventionRef(s string) (class, table, pkg string, ok bool) {
	module, class, ok := ParseEntityRef(s)
	if !ok || !strings.HasPrefix(module, "~") {
		return "", "", "", false
	}
	table, pkg, ok = strings.Cut(module[1:], "@")
	if !ok {
		return "", "", "", false
	}
	return class, table, pkg, true
}
