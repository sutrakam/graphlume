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
