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

// ConventionTable is the signature of a table node whose name is GORM's
// default for a model, not one the source states. Whether such a node stands
// depends on the model's own package, so it can go or come back when another
// file changes.
const ConventionTable = "named by GORM's default convention"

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
