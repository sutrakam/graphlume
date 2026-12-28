package analyze

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/db"
	"github.com/sutrakam/graphlume/internal/sqltext"
)

// Finding SQL in a file means two different jobs.
//
// A .sql file IS SQL: split it on statement boundaries and analyse each one. A
// source file CONTAINS SQL, inside string literals, mixed with every other
// string the program uses — log messages, error text, format templates — and
// picking the queries out of that is where a naive scan invents tables.
//
// Both paths end at db.Parse. What differs is how a candidate is found and how
// hard it has to work to be believed.

// maxScanBytes bounds how much of one file is scanned for SQL. A file larger
// than this is generated or a data dump; the queries a person wrote are not in
// its third megabyte, and scanning it would cost more than the answer is worth.
const maxScanBytes = 4 << 20

// statementsIn returns every SQL statement found in a file, with the line it
// starts on.
func statementsIn(path string, src []byte) []located {
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".csv") {
		// Only the path is read: a seed of any size declares its table.
		return dbtSeedStatement(path)
	}
	if len(src) == 0 || len(src) > maxScanBytes {
		return nil
	}
	if strings.HasSuffix(lower, ".sql") {
		if isDBTSQL(string(src)) {
			return dbtStatements(path, string(src))
		}
		return sqlFileStatements(string(sqltext.BlankPsql(src)))
	}
	if strings.HasSuffix(lower, ".xml") {
		return mapperStatements(path, src)
	}
	// Markdown, documentation, and prose files do not run embedded SQL queries.
	if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") ||
		strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".rst") ||
		strings.HasSuffix(lower, ".adoc") {
		return nil
	}

	// A third job, and the one that covers most real data access: a file may
	// reach the database through an ORM and contain no SQL text at all. GORM,
	// JPA and SQLAlchemy accesses are recovered by db.ORMStatements and staged
	// through exactly the same path as embedded SQL — same attribution to the
	// enclosing symbol, same table binding in the second pass, same unbound
	// record when the table is declared somewhere this repository does not own.
	//
	// Raw SQL first: a file can legitimately do both, and a query written by
	// hand states its table directly, where an ORM access usually states it by
	// convention.
	out := embeddedStatements(path, string(src))
	if strings.HasSuffix(lower, ".java") || strings.HasSuffix(lower, ".kt") || strings.HasSuffix(lower, ".kts") {
		out = jpqlEntityRefs(string(src), out)
	}
	for _, o := range db.ORMStatements(path, src) {
		out = append(out, located{Statement: o.Statement, Line: o.Line, Framework: o.Framework})
	}
	return out
}

// sqlFileStatements splits a .sql file on top-level semicolons.
//
// Quote and comment state is tracked so a semicolon inside a string literal or
// a comment does not split a statement in half — which would leave two
// fragments, neither of which parses, and silently lose the table.
func sqlFileStatements(src string) []located {
	var out []located
	var cur strings.Builder
	line, startLine := 1, 1

	// started is false until the statement has a character that is neither
	// white space nor part of a comment. A comment before a statement belongs
	// to the chunk, so it is kept in the text, but the statement starts on the
	// line of its first real character: `-- accounts` above `CREATE TABLE
	// accounts` would report the table on the comment's line.
	started := false
	begin := func() {
		if !started {
			startLine, started = line, true
		}
	}

	var inSingle, inDouble, inLine, inBlock bool
	flush := func() {
		text := strings.TrimSpace(cur.String())
		cur.Reset()
		started = false
		if text == "" {
			return
		}
		if st, ok := db.Parse(text); ok {
			out = append(out, located{Statement: st, Line: startLine})
		}
	}

	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			line++
		}

		switch {
		case inLine:
			cur.WriteByte(c)
			if c == '\n' {
				inLine = false
			}
			continue
		case inBlock:
			cur.WriteByte(c)
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				cur.WriteByte('/')
				i++
				inBlock = false
			}
			continue
		case inSingle:
			cur.WriteByte(c)
			if c == '\'' {
				if i+1 < len(src) && src[i+1] == '\'' {
					cur.WriteByte('\'')
					i++
					continue
				}
				inSingle = false
			}
			continue
		case inDouble:
			cur.WriteByte(c)
			if c == '"' {
				inDouble = false
			}
			continue
		}

		switch {
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			inLine = true
			cur.WriteString("--")
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			inBlock = true
			cur.WriteString("/*")
			i++
		case c == '\'':
			begin()
			inSingle = true
			cur.WriteByte(c)
		case c == '"':
			begin()
			inDouble = true
			cur.WriteByte(c)
		case c == ';':
			flush()
			startLine = line
		default:
			space := c == ' ' || c == '\t' || c == '\n' || c == '\r'
			if cur.Len() == 0 && space {
				// Leading whitespace: not part of the statement, and not where
				// a reader would point.
				startLine = line
				continue
			}
			if !space {
				begin()
			}
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}

// embeddedStatements finds SQL inside string literals in source.
//
// Every literal is a candidate and almost none are queries, so db.LooksLikeSQL
// runs first as the cheap, strict gate; only what survives is parsed. That
// ordering matters on a real repository: a 27k-line tree holds tens of
// thousands of literals and a handful of queries.
//
// Multi-line literals are handled because that is how readable SQL is written
// in every language that has them — Go's backticks, Java 15+ text blocks,
// Python's triple quotes, and the forms litSyntax adds for one language.
func embeddedStatements(path, src string) []located {
	var out []located
	seen := make(map[string]struct{})

	for _, lit := range joinAdjacent(src, stringLiterals(path, src)) {
		text := strings.TrimSpace(lit.text)
		if !db.LooksLikeSQL(text) {
			continue
		}
		st, ok := db.Parse(text)
		if !ok {
			continue
		}
		// One query written once but concatenated across branches can appear
		// twice with identical text; counting it twice would inflate a usage
		// report without adding a fact.
		key := st.Verb + "|" + strings.Join(st.Tables, ",")
		if _, dup := seen[key+"|"+itoa(lit.line)]; dup {
			continue
		}
		seen[key+"|"+itoa(lit.line)] = struct{}{}
		out = append(out, located{Statement: st, Line: lit.line})
	}
	return out
}

type literal struct {
	text string
	line int
	// open is the offset of the opening quote, close the offset just past the
	// closing one: what lies between two literals decides whether they are
	// one string written in pieces.
	open, close int
	// alone: a heredoc, a string of its own beside any other.
	alone bool
}

// stringLiterals extracts quoted strings from source, tracking line numbers.
//
// Language-agnostic on purpose, but for the string forms of litSyntax. A per-language tokeniser would be more precise,
// but the imprecision here is bounded and harmless: at worst a comment
// containing a quoted SQL statement is treated as a literal, and a comment
// documenting a query is describing a query the file really does run. The
// alternative — six tokenisers maintained against six grammars — buys accuracy
// nobody would notice.
func stringLiterals(path, src string) []literal {
	var out []literal
	line := 1
	syntax := litSyntaxOf(path)
	// resume is where scanning goes on after the current line, past the
	// bodies of the heredocs opened on it.
	resume := 0

	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			line++
			if resume > i {
				line += strings.Count(src[i+1:resume], "\n")
				i = resume - 1
				resume = 0
			}
			continue
		}
		if word, past, ok := syntax.heredocAt(src, i); ok {
			from := resume
			if from <= i {
				if from = strings.IndexByte(src[i:], '\n'); from >= 0 {
					from += i + 1
				}
			}
			if from > 0 {
				if text, end, ok := heredocBody(src, from, word); ok {
					out = append(out, literal{text: text, line: line, open: i, close: past, alone: true})
					resume = end
					i = past - 1
					continue
				}
			}
		}
		if text, end, ok := syntax.special(src, i); ok {
			out = append(out, literal{text: text, line: line, open: i, close: end})
			line += strings.Count(src[i:end], "\n")
			i = end - 1
			continue
		}
		if syntax.rust && c == '\'' && !(i+2 < len(src) && (src[i+1] == '\\' || src[i+2] == '\'')) {
			continue // a lifetime: `&'static str`
		}
		if c != '"' && c != '\'' && c != '`' {
			continue
		}

		// Java text blocks and Python triple quotes: three identical quotes
		// open a literal that runs until the matching three.
		if i+2 < len(src) && src[i+1] == c && src[i+2] == c {
			start := i + 3
			end := indexTriple(src, start, c)
			if end < 0 {
				return out
			}
			out = append(out, literal{text: src[start:end], line: line, open: i, close: end + 3})
			line += strings.Count(src[i:end], "\n")
			i = end + 2
			continue
		}

		quote := c
		start := i + 1
		startLine := line
		j := start
		for ; j < len(src); j++ {
			if src[j] == '\\' {
				j++ // skip the escaped character, whatever it is
				if j < len(src) && src[j] == '\n' {
					line++
				}
				continue
			}
			if src[j] == '\n' {
				line++
				// A single- or double-quoted literal does not span lines in
				// any language here EXCEPT via a backtick, so a newline inside
				// one means the opening quote was an apostrophe in prose.
				if quote != '`' {
					if end := syntax.quotedAcrossLines(src, start, quote); end > j {
						line += strings.Count(src[j+1:end], "\n")
						j = end
					}
					break
				}
				continue
			}
			if src[j] == quote {
				break
			}
		}
		if j < len(src) && src[j] == quote {
			out = append(out, literal{text: src[start:j], line: startLine, open: i, close: j + 1})
		}
		i = j
	}
	return out
}

func indexTriple(src string, from int, q byte) int {
	for i := from; i+2 < len(src); i++ {
		if src[i] == q && src[i+1] == q && src[i+2] == q {
			return i
		}
	}
	return -1
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// joinAdjacent glues together literals that are one string written in
// pieces: Python's implicit concatenation
//
//	q = ("SELECT id FROM tasks "
//	     "WHERE status = :s")
//
// and `+` between literals in Java, JavaScript and C#. Read apart, the piece
// that names the table may not look like SQL and the piece that does names no
// table, so the statement was lost. A run is joined only across white space,
// a line continuation, a `+`, or a string prefix (f, r, b, u); anything else
// between two literals ends it. The joined literal keeps the first piece's
// line.
func joinAdjacent(src string, lits []literal) []literal {
	if len(lits) < 2 {
		return lits
	}
	out := make([]literal, 0, len(lits))
	cur := lits[0]
	for _, next := range lits[1:] {
		if !cur.alone && !next.alone && next.open >= cur.close && onlyJoiners(src[cur.close:next.open]) {
			cur.text += " " + next.text
			cur.close = next.close
			continue
		}
		out = append(out, cur)
		cur = next
	}
	return append(out, cur)
}

func onlyJoiners(between string) bool {
	plus := 0
	for i := 0; i < len(between); i++ {
		switch c := between[i]; c {
		case ' ', '\t', '\n', '\r', '\\':
		case '+':
			plus++
		case 'f', 'F', 'r', 'R', 'b', 'B', 'u', 'U':
			// a prefix belongs to the next literal only when it sits right
			// before its quote
			last := i == len(between)-1
			twoLetter := i == len(between)-2 && strings.ContainsRune("rRfF", rune(between[i+1]))
			if !last && !twoLetter {
				return false
			}
		default:
			return false
		}
	}
	return plus <= 1
}

// mapperStatements reads a MyBatis XML mapper. Each statement element is SQL
// written out in full, so it goes through db.Parse exactly as a .sql file's
// statements do; one whose dynamic elements were dropped is not certain. Any
// other XML file holds no SQL this package reads.
func mapperStatements(path string, src []byte) []located {
	if !db.IsMyBatisMapperPath(path) {
		return nil
	}
	var out []located
	for _, m := range db.MyBatisMapperSQL(string(src)) {
		st, ok := db.Parse(m.Text)
		if !ok {
			continue
		}
		if m.Dynamic {
			st.Certain = false
		}
		out = append(out, located{Statement: st, Line: m.Line, Framework: "mybatis"})
	}
	return out
}

// jpqlMarkers open a call or annotation whose string argument is JPQL: the
// names after FROM and JOIN are entity classes, not tables.
var jpqlMarkers = []string{"@Query", "@NamedQuery", "createQuery"}

// jpqlEntityRefs turns the tables of a JPQL query into references to the
// entities it names. `@Query("select o from Owner o")` reads the entity
// Owner, whose table is whatever Owner's own file maps it to (`owners`);
// read as SQL it named a table `owner` that no database has, reported as a
// table another service owns. A query marked nativeQuery is SQL and is left
// as it is. A name no file declares as an entity (a path such as `o.pets`,
// which is a field) binds to nothing and is not reported.
func jpqlEntityRefs(src string, stmts []located) []located {
	if len(stmts) == 0 || !usesJPQL(src) {
		return stmts
	}
	type span struct{ from, to int }
	var spans []span
	for _, marker := range jpqlMarkers {
		for at := 0; ; {
			k := strings.Index(src[at:], marker)
			if k < 0 {
				break
			}
			start := at + k
			at = start + len(marker)
			if start > 0 && isIdentByte(src[start-1]) {
				continue
			}
			open := at
			for open < len(src) && (src[open] == ' ' || src[open] == '\t' || src[open] == '\n' || src[open] == '\r') {
				open++
			}
			if open >= len(src) || src[open] != '(' {
				continue
			}
			end := jpqlCloseParen(src, open)
			if end < 0 {
				continue
			}
			if args := src[open:end]; strings.Contains(strings.Join(strings.Fields(args), ""), "nativeQuery=true") {
				continue
			}
			spans = append(spans, span{
				from: 1 + strings.Count(src[:open], "\n"),
				to:   1 + strings.Count(src[:end], "\n"),
			})
		}
	}
	if len(spans) == 0 {
		return stmts
	}
	for i := range stmts {
		st := &stmts[i]
		if st.Access == db.AccessDDL {
			continue
		}
		for _, sp := range spans {
			if st.Line < sp.from || st.Line > sp.to {
				continue
			}
			tables := make([]string, len(st.Tables))
			for j, t := range st.Tables {
				tables[j] = db.EntityRef(db.GuessModule, t)
			}
			st.Tables = tables
			st.Verb = "jpa.@Query"
			st.Framework = "jpa"
			break
		}
	}
	return stmts
}

// usesJPQL reports a file whose @Query and createQuery strings are JPQL: one
// that imports Spring Data or the persistence API. Android Room spells its
// DAO queries with the same annotation name, and those are SQL.
func usesJPQL(src string) bool {
	if strings.Contains(src, "androidx.room") {
		return false
	}
	return strings.Contains(src, "org.springframework.data") ||
		strings.Contains(src, "jakarta.persistence") || strings.Contains(src, "javax.persistence") ||
		strings.Contains(src, "org.hibernate")
}

// jpqlCloseParen returns the offset of the parenthesis closing the one at
// open, skipping string literals and text blocks, or -1.
func jpqlCloseParen(src string, open int) int {
	depth := 0
	for i := open; i < len(src) && i < open+8192; i++ {
		switch src[i] {
		case '"':
			if strings.HasPrefix(src[i:], `"""`) {
				j := strings.Index(src[i+3:], `"""`)
				if j < 0 {
					return -1
				}
				i += 3 + j + 2
				continue
			}
			for i++; i < len(src) && src[i] != '"' && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
