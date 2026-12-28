package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ActiveRecord. `self.table_name = "x"` states the table; otherwise Rails
// pluralises the snake_cased class name, which is configurable and so never
// certain.

var (
	arClass     = relazy.New(`^class\s+(\w+)\s*<\s*(?:::)?((?:\w+::)*\w+)`)
	arAbstract  = relazy.New(`^(?:self\.abstract_class\s*=\s*true|primary_abstract_class)\b`)
	arTableName = relazy.New(`^self\.table_name\s*=\s*["':]([\w.]+)["']?`)
	rbClassLine = relazy.New(`^class\s+\w+`)
)

var arMethods = ormMethods{
	read: methodSet("where", "find", "find_by", "all", "count", "pluck", "first", "last", "exists", "select", "order",
		"joins", "includes", "take", "find_each", "sum", "maximum", "minimum", "average", "limit"),
	write: methodSet("create", "update", "update_all", "delete", "delete_all", "destroy", "destroy_all", "insert",
		"insert_all", "upsert", "upsert_all", "update_column", "update_columns", "increment_counter"),
	both: methodSet("find_or_create_by", "first_or_create"),
	dyn:  arDynamicFinder,
}

// arDynamicFinder classifies the finders ActiveRecord generates per column:
// find_by_<column> reads, find_or_create_by_<column> may insert,
// find_or_initialize_by reads and builds an unsaved record.
func arDynamicFinder(name string) Access {
	switch {
	case strings.HasPrefix(name, "find_or_create_by_"), strings.HasPrefix(name, "create_with"):
		return AccessReadWrite
	case strings.HasPrefix(name, "find_by_"), strings.HasPrefix(name, "find_all_by_"),
		strings.HasPrefix(name, "find_or_initialize_by"), name == "find_sole_by", name == "find_by_sql":
		return AccessRead
	}
	return ""
}

// rbNotModels are core and framework constants whose methods share a query
// method's name (`File.exists?`, `Time.first`): never a model.
var rbNotModels = methodSet("File", "Dir", "Time", "Date", "DateTime", "Rails", "JSON", "YAML", "Array", "Hash",
	"String", "Integer", "Float", "Kernel", "Struct", "ENV", "Set", "Range", "IO", "Pathname", "FileUtils",
	"Process", "Thread", "Math", "Regexp", "Symbol", "Object", "Class", "Module", "Enumerable", "Comparable",
	"ActiveRecord", "ActiveSupport", "ActionController", "ApplicationRecord", "I18n", "Logger", "URI", "Net",
	"Digest", "Base64", "SecureRandom", "Marshal", "ObjectSpace", "GC", "Gem", "Bundler", "Rake", "Redis", "JWT")

// arModels is every model the file declares that has a table.
//
// A class on ApplicationRecord has its own, one marked abstract has none, and
// one on another model shares that model's (single-table inheritance). A base
// of another file is staged (model.InheritRef) from app/models, where models
// are kept: whether it is a model, and an abstract one, is that file's to say.
func arModels(path string, lines []string) []ormEntity {
	type class struct {
		base     string
		abstract bool
		ent      ormEntity
	}
	classes := map[string]*class{}
	var order []string
	for i, l := range lines {
		m := arClass.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		c := &class{base: m[2], ent: ormEntity{receiver: m[1], line: i + 1, table: pluralise(snakeCase(m[1])), verb: "activerecord.model"}}
		for _, b := range ormBody(lines, i, rbClassLine) {
			b = strings.TrimSpace(b)
			if t := arTableName.FindStringSubmatch(b); t != nil {
				c.ent.table, c.ent.certain = t[1], true
			}
			c.abstract = c.abstract || arAbstract.MatchString(b)
		}
		if _, dup := classes[m[1]]; !dup {
			order = append(order, m[1])
		}
		classes[m[1]] = c
	}
	inModels := strings.Contains("/"+strings.ToLower(strings.ReplaceAll(path, `\`, "/")), "/app/models/")
	var ents []ormEntity
	for _, name := range order {
		c := classes[name]
		if c.abstract {
			continue
		}
		e, base, seen := c.ent, c.base, map[string]bool{name: true}
		for {
			if base == "ApplicationRecord" || base == "ActiveRecord::Base" {
				ents = append(ents, e)
				break
			}
			up := classes[base]
			if up == nil {
				if inModels {
					if !e.certain {
						e.table = model.InheritRef{Class: name, Table: e.table, Rule: model.InheritShared,
							Bases: []model.InheritBase{{Class: base[strings.LastIndexByte(base, ':')+1:]}}}.String()
					}
					ents = append(ents, e)
				}
				break
			}
			if seen[base] {
				break
			}
			seen[base] = true
			if !up.abstract && !e.certain {
				e.table, e.certain, e.shared = up.ent.table, up.ent.certain, true
			}
			base = up.base
		}
	}
	return ents
}

func activeRecordStatements(path, src string) []ORMStatement {
	lines := strings.Split(src, "\n")
	// A model class is a global constant with no import; a use of one is
	// read only in application code (railsAppFile).
	guesses := railsAppFile(path)
	ents := arModels(path, lines)
	if len(ents) == 0 && !ormGated(src, "ApplicationRecord", "ActiveRecord::Base") {
		// No model is declared here: a controller, a job, a service. A
		// query on a model class is staged by the class's name.
		if !guesses {
			return nil
		}
		return append(ormGuessSites("activerecord", lines, rbNotModels, ".", arMethods), arInstanceWrites(lines)...)
	}
	local := map[string]bool{}
	for name := range rbNotModels {
		local[name] = true
	}
	for _, e := range ents {
		local[e.receiver] = true
	}
	out := append(ormDeclarations("activerecord", ents), ormSites("activerecord", lines, ents, arMethods)...)
	if !guesses {
		return out
	}
	out = append(out, ormGuessSites("activerecord", lines, local, ".", arMethods)...)
	return append(out, arInstanceWrites(lines)...)
}

var (
	arVarFromClass = relazy.New(`(@{0,2}[a-z_]\w*)\s*(?:\|\|)?=\s*((?:[A-Z]\w*::)*[A-Z]\w*)\.[a-z_]\w*`)
	arVarFromAssoc = relazy.New(`(@{0,2}[a-z_]\w*)\s*(?:\|\|)?=\s*[@\w.]+\.([a-z_]\w*)\.(?:new|build|create|find|find_by|first|last)\b`)
	arInstanceCall = relazy.New(`(@{0,2}[a-z_]\w*)\.(save|destroy|delete|update|update_attributes|update_attribute|update_column|update_columns|toggle|increment|decrement|touch)\b[!]?`)
)

// arInstanceWrites reads writes through a record held in a variable:
// `@article = Article.find_by_slug!(…)` then `@article.destroy`. The
// variable's model is the class it was assigned from, or, for a record
// built through an association (`@comment = @article.comments.new(…)`), the
// class Rails derives from the association's name (`comments` -> Comment).
// Both are staged by the class's name; a name no model declares binds to
// nothing.
func arInstanceWrites(lines []string) []ORMStatement {
	vars := map[string]string{}
	for _, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		if m := arVarFromClass.FindStringSubmatch(l); m != nil {
			class := m[2][strings.LastIndex(m[2], ":")+1:]
			if !rbNotModels[class] {
				vars[m[1]] = class
			}
		} else if m := arVarFromAssoc.FindStringSubmatch(l); m != nil {
			if class := rbClassify(m[2]); class != "" {
				vars[m[1]] = class
			}
		}
	}
	if len(vars) == 0 {
		return nil
	}
	var out []ORMStatement
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, ix := range arInstanceCall.FindAllStringSubmatchIndex(l, -1) {
			if ix[0] > 0 && (isWordByte(l[ix[0]-1]) || l[ix[0]-1] == '.') {
				continue
			}
			class, ok := vars[l[ix[2]:ix[3]]]
			if !ok {
				continue
			}
			if st, ok := emit("activerecord", "activerecord."+l[ix[4]:ix[5]], AccessWrite, i+1, true, EntityRef(ormGuess, class)); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

// rbClassify is ActiveSupport's classify for an association name:
// `comments` -> `Comment`, `line_items` -> `LineItem`, `people` -> `Person`.
func rbClassify(assoc string) string {
	s := singularise(assoc)
	if s == "" {
		return ""
	}
	var b strings.Builder
	up := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			up = true
			continue
		}
		if up && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		up = false
		b.WriteByte(c)
	}
	return b.String()
}

// singularise undoes pluralise's regular rules and its irregulars.
func singularise(s string) string {
	for one, many := range irregularPlurals {
		if s == many {
			return one
		}
	}
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 3:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "ses"), strings.HasSuffix(s, "xes"), strings.HasSuffix(s, "zes"),
		strings.HasSuffix(s, "ches"), strings.HasSuffix(s, "shes"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "s") && !strings.HasSuffix(s, "ss") && len(s) > 1:
		return s[:len(s)-1]
	}
	return s
}
