package db

import (
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// The line-oriented ORM extractors (Django, EF Core, TypeORM, ActiveRecord,
// Eloquent, Sequelize, Drizzle, Mongoose, Ent, Doctrine, Exposed) share one shape: a file
// declares models, each model resolves to a table, and a later call on a
// declared model's name is a query site.
//
// Every extractor gates on the framework's own import or base class, and a
// query site is only reported for a receiver the same file declared as a model
// of that framework. `User.find()` on an undeclared `User` proves nothing.

// ormEntity is one model a file declares and the table it resolves to.
type ormEntity struct {
	// receiver is how query sites spell the model: a class name, a variable
	// or a DbSet property.
	receiver string
	line     int
	table    string
	certain  bool
	// verb names the declaration for the report, e.g. "django.model".
	verb string
	// shared marks a model kept in a table another model declares.
	shared bool
}

// ormMethods says which method names read, write or both.
type ormMethods struct {
	read, write, both map[string]bool
	// dyn classifies a method name the ORM generates and no list can hold
	// (ActiveRecord's find_by_<column>); nil when the ORM has none.
	dyn func(name string) Access
}

func methodSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

var ormMethodName = relazy.New(`(?:\.|->|::)\s*(\w+)`)

// ormDeclarations reports each entity as a DDL declaration.
func ormDeclarations(framework string, ents []ormEntity) []ORMStatement {
	var out []ORMStatement
	for _, e := range ents {
		if e.table == "" {
			continue
		}
		if st, ok := emit(framework, e.verb, AccessDDL, e.line, e.certain, e.table); ok {
			st.Existing = e.shared
			out = append(out, st)
		}
	}
	return out
}

// ormCommentLine reports a line that is only a comment.
func ormCommentLine(t string) bool {
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*")
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ormSites finds the lines that call a method of a declared model. A call
// chain continues onto following lines that begin with `.` or `->`.
func ormSites(framework string, lines []string, ents []ormEntity, ms ormMethods) []ORMStatement {
	byRecv := map[string]ormEntity{}
	var names []string
	for _, e := range ents {
		if e.receiver == "" || e.table == "" {
			continue
		}
		if _, dup := byRecv[e.receiver]; !dup {
			names = append(names, e.receiver)
		}
		byRecv[e.receiver] = e
	}
	sort.Strings(names)
	var out []ORMStatement
	for i, line := range lines {
		if ormCommentLine(strings.TrimSpace(line)) {
			continue
		}
		for _, name := range names {
			at := ormFindReceiver(line, name)
			if at < 0 {
				continue
			}
			chain := line[at+len(name):]
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				n := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "->") {
					break
				}
				chain += " " + n
			}
			method, access := ormClassify(chain, ms)
			if access == "" {
				continue
			}
			e := byRecv[name]
			if st, ok := emit(framework, framework+"."+method, access, i+1, e.certain, e.table); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

// ormFindReceiver returns where name starts as a whole word followed by a
// member access, or -1.
func ormFindReceiver(line, name string) int {
	from := 0
	for {
		k := strings.Index(line[from:], name)
		if k < 0 {
			return -1
		}
		at := from + k
		end := at + len(name)
		from = at + 1
		if at > 0 && isWordByte(line[at-1]) {
			continue
		}
		rest := strings.TrimLeft(line[end:], " \t")
		if strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "::") || strings.HasPrefix(rest, "->") {
			return at
		}
	}
}

// ormClassify picks the access a chain performs: the first write if there is
// one, else the first read.
func ormClassify(chain string, ms ormMethods) (string, Access) {
	readM := ""
	for _, m := range ormMethodName.FindAllStringSubmatch(chain, -1) {
		name := m[1]
		switch {
		case ms.write[name]:
			return name, AccessWrite
		case ms.both[name]:
			return name, AccessReadWrite
		case ms.read[name] && readM == "":
			readM = name
		case ms.dyn != nil:
			switch ms.dyn(name) {
			case AccessWrite:
				return name, AccessWrite
			case AccessReadWrite:
				return name, AccessReadWrite
			case AccessRead:
				if readM == "" {
					readM = name
				}
			}
		}
	}
	if readM != "" {
		return readM, AccessRead
	}
	return "", ""
}

// ormGated reports whether src mentions any marker.
func ormGated(src string, markers ...string) bool {
	for _, m := range markers {
		if strings.Contains(src, m) {
			return true
		}
	}
	return false
}

// ormClassTable looks for a table-name assignment in the lines after a class
// declaration, up to the next declaration of the same kind.
func ormBody(lines []string, from int, stop *relazy.Regexp) []string {
	end := from + 1
	for end < len(lines) && end < from+60 {
		if stop.MatchString(lines[end]) {
			break
		}
		end++
	}
	return lines[from+1 : end]
}
