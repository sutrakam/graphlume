package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Join targets. A query that joins a table reads it, whatever it does to the
// table it starts from, and each target is its own statement: the table a
// chain starts from is reported by the ORM's own reader. Only a table the
// call itself names is read. A join over an association
// (`joins(:orders)`, `leftJoinAndSelect("u.orders", "o")`,
// `Joins("Company")`) names a relation, whose table another declaration
// gives, and is not reported.

var (
	// .leftJoin('orders', 'users.id', 'orders.user_id'), .join('orders as o', ...)
	jsJoin = relazy.New(`\.\s*(join|innerJoin|leftJoin|leftOuterJoin|rightJoin|rightOuterJoin|fullJoin|fullOuterJoin|outerJoin|crossJoin)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*[,)]`)
	// ->leftJoin('orders as o', 'users.id', ...), ->join('orders', function
	phpJoin = relazy.New(`->\s*(?:(join|leftJoin|rightJoin|joinWhere|leftJoinWhere|rightJoinWhere)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*,\s*(?:['"]\w+\.[\w.]+['"]|(?:static\s+)?(?:function|fn)\b)|(crossJoin)\s*\(\s*['"](\w+)['"]\s*\))`)
	// .leftJoin(orders, eq(...))
	drizzleJoin = relazy.New(`\.\s*(leftJoin|rightJoin|innerJoin|fullJoin|crossJoin)\s*\(\s*(\w+)\s*[,)]`)
	// join: o in Order, left_join: o in "orders"; join(:left, [u], o in Order, ...)
	ectoJoin     = relazy.New(`\b((?:(?:inner|left|right|cross|full)_)?join):\s*\w+\s+in\s+(?:"(\w+)"|([A-Z][\w.]*))`)
	ectoJoinPipe = relazy.New(`\b(join)\(\s*(?:\w[\w.]*\s*,\s*)?:\w+\s*,\s*\[[^\]]*\]\s*,\s*\w+\s+in\s+(?:"(\w+)"|([A-Z][\w.]*))`)
	// Joins("LEFT JOIN orders o ON o.user_id = users.id")
	sqlJoin = relazy.New(`(?i)\bjoin\s+["\x60]?(?:\w+["\x60]?\.["\x60]?)?(\w+)`)
)

// joinSite is one join target of a chain: the call, the table and the line.
type joinSite struct {
	verb, table string
	line        int
}

// chainJoins reads the joins of the chain that starts at text in line i and
// goes on over the lines that begin with a dot.
func chainJoins(lines []string, i int, text string) []joinSite {
	var out []joinSite
	for j := i; ; {
		for _, m := range jsJoin.FindAllStringSubmatch(text, -1) {
			out = append(out, joinSite{m[1], m[2], j + 1})
		}
		j++
		if j >= len(lines) || j > i+12 {
			return out
		}
		text = strings.TrimSpace(lines[j])
		if ormCommentLine(text) {
			text = ""
			continue
		}
		if !strings.HasPrefix(text, ".") {
			return out
		}
	}
}

// ormJoins reports each target as a read; ref turns the name into what is
// staged, nil for the name itself.
func ormJoins(framework string, joins []joinSite, certain bool, ref func(string) string) []ORMStatement {
	var out []ORMStatement
	for _, s := range joins {
		table := s.table
		if ref != nil {
			table = ref(table)
		}
		if st, ok := emit(framework, framework+"."+s.verb, AccessRead, s.line, certain, table); ok {
			out = append(out, st)
		}
	}
	return out
}

// gormJoins reads the tables of the SQL in db.Joins("LEFT JOIN orders ...").
func gormJoins(c chain) []ORMStatement {
	var out []ORMStatement
	for _, s := range c.segs {
		if !s.called || s.name != "Joins" || len(s.args) == 0 || s.args[0].kind != tokString {
			continue
		}
		for _, m := range sqlJoin.FindAllStringSubmatch(s.args[0].text, -1) {
			switch strings.ToLower(m[1]) {
			case "lateral", "select", "only", "unnest":
				continue
			}
			if st, ok := emit("gorm", "gorm.Joins", AccessRead, s.args[0].line, true, m[1]); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

// pyChainJoins reads query(User).join(Order): the first argument of a join,
// when it is a model and not one of its relations (`join(User.orders)`).
// primary is the table the chain itself was reported for.
func pyChainJoins(c chain, ents pyEntityIndex, vars pyVars, primary ORMStatement) []ORMStatement {
	seen := map[string]bool{}
	for _, t := range primary.Tables {
		seen[t] = true
	}
	var out []ORMStatement
	for _, s := range c.segs {
		if !s.called || !pyJoins[s.name] {
			continue
		}
		for at := 0; at < len(s.args); {
			t := s.args[at]
			if t.kind == tokIdent && (at+1 == len(s.args) || isPunct(s.args[at+1], ",")) {
				if m, ok := pyEntityFrom([]token{t}, ents, vars, c.line); ok {
					if st, ok := mustEmit("sqlalchemy", "sqlalchemy."+s.name, AccessRead, t.line, m); ok && !seen[st.Tables[0]] {
						seen[st.Tables[0]] = true
						out = append(out, st)
					}
				}
			}
			// join_from(User, Order) names both sides; the second argument
			// of the others is the condition.
			if s.name != "join_from" || at > 0 || len(s.args) < 3 || !isPunct(s.args[1], ",") {
				break
			}
			at = 2
		}
	}
	return out
}
