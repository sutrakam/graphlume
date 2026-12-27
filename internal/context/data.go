package context

import (
	"regexp"
	"sort"
	"strings"
)

// tableRef is one table a unit reads or writes, with the evidence for it.
type tableRef struct {
	Name string

	// Write distinguishes "this code changes the table" from "this code reads
	// it". For a task about idempotency that distinction IS the answer: the
	// duplicate-suppression has to happen where rows are written.
	Write bool

	// Line is where the statement appears in the referring file.
	Line int
}

// sqlStatement finds the table name in a DML or DDL statement.
//
// Anchored on the keyword rather than on the whole statement grammar: parsing
// SQL properly is a language backend's job (spec tiers it as Tier 3 framework
// awareness), and this only needs the operand of FROM / JOIN / INTO / UPDATE /
// CREATE TABLE to know which tables a call path touches.
var sqlStatement = regexp.MustCompile(
	`(?is)\b(from|join|into|update|delete\s+from|create\s+table(?:\s+if\s+not\s+exists)?)\s+` +
		`` + "`" + `?"?([a-zA-Z_][a-zA-Z0-9_]*)` + "`" + `?"?`)

// stringLiteral matches a double-quoted literal with no embedded newline.
//
// SQL in application code lives in string literals, and restricting the scan to
// them is what keeps the extractor from firing on host-language syntax. Go's
// `for ... range` and Python's `from x import y` both contain a keyword this
// regexp looks for; neither is inside a string.
var stringLiteral = regexp.MustCompile(`"([^"\n\\]|\\.){4,}"`)

// sqlNoise are words that follow a matched keyword without being table names.
var sqlNoise = map[string]bool{
	"select": true, "where": true, "set": true, "values": true, "table": true,
	"index": true, "on": true, "as": true, "and": true, "or": true, "not": true,
	"null": true, "by": true, "order": true, "group": true, "limit": true,
	"exists": true, "if": true, "join": true, "inner": true, "outer": true,
	"left": true, "right": true, "full": true, "cross": true, "dual": true,
	// Articles and pronouns: "read from the index" in a comment or a message.
	"a": true, "an": true, "the": true, "this": true, "that": true,
	"these": true, "those": true, "its": true, "each": true, "every": true,
}

// statementOpening matches a string literal that begins an SQL statement.
//
// An English sentence has FROM, INTO and UPDATE in it too, so a keyword alone
// does not make a literal SQL. The words that open an ordinary sentence need
// the clause that follows them in SQL: UPDATE needs its SET, DELETE FROM its
// WHERE, and a bare FROM or JOIN (HQL, a query builder's fragment) the clause
// after its table. A statement split over literals may end at the table name.
var statementOpening = regexp.MustCompile(`(?is)^[\s(]*(?:explain\s+(?:analyze\s+)?)?(?:` +
	`select\b|with\s+(?:recursive\s+)?\w+\s*(?:\([^)]*\)\s*)?as\b|` +
	`(?:insert(?:\s+(?:or\s+\w+|ignore))?|replace|merge)\s+into\s|create\s+(?:\w+\s+)?table\s|` +
	`update\s+` + sqlOperand + `(?:\s+(?:as\s+)?\w+)?\s+set\b|update\s+` + sqlOperand + `\s*$|` +
	`delete\s+from\s+` + sqlOperand + `(?:\s+(?:as\s+)?\w+)?\s*(?:$|;|(?:where|using|returning)\b)|` +
	`from\s+` + sqlOperand + `(?:\s+(?:as\s+)?\w+)?\s+(?:where|(?:(?:inner|left|right|full|cross)\s+(?:outer\s+)?)?join|order\s+by|group\s+by)\b|` +
	`(?:(?:inner|left|right|full|cross)\s+(?:outer\s+)?)?join\s+` + sqlOperand + `(?:\s+(?:as\s+)?\w+)?\s+(?:on|using)\b)`)

// sqlOperand is a table name as a statement writes it, quoted or qualified.
const sqlOperand = "[\\w.`\"\\[\\]\\\\]+"

// literalJoin matches the source between two literals of one statement: a
// concatenation, with at most one expression in the middle, or the next append
// to the same builder.
var literalJoin = regexp.MustCompile(`^(?:[\s+&.\\]*|\s*[+&.]\s*[\w.$()\[\]]+\s*[+&.]\s*|` +
	`\s*\)\s*;?\s*(?:[\w.]*\.)?(?i:append|writestring)\(\s*)$`)

// sqlLiterals keeps the string literals that are SQL: those that open a
// statement, and those that continue the one just before them.
func sqlLiterals(content string) [][]int {
	var out [][]int
	open, end := false, 0
	for _, r := range stringLiteral.FindAllStringIndex(content, -1) {
		continues := open && literalJoin.MatchString(content[end:r[0]])
		open = continues || statementOpening.MatchString(content[r[0]+1:r[1]-1])
		end = r[1]
		if open {
			out = append(out, r)
		}
	}
	return out
}

// extractTables finds the tables referenced by one file's content.
//
// language decides where to look: a .sql file is SQL throughout, anything else
// is scanned only inside the string literals that are SQL.
func extractTables(language, content string) []tableRef {
	regions := [][]int{{0, len(content)}}
	if !strings.EqualFold(language, "sql") {
		regions = sqlLiterals(content)
	}
	if len(regions) == 0 {
		return nil
	}

	// Regions are index pairs rather than substrings so each match's line
	// number is the real one, even when the same literal appears twice.
	seen := map[string]*tableRef{}
	for _, r := range regions {
		region := content[r[0]:r[1]]
		for _, m := range sqlStatement.FindAllStringSubmatchIndex(region, -1) {
			keyword := strings.ToLower(strings.Join(strings.Fields(region[m[2]:m[3]]), " "))
			name := region[m[4]:m[5]]
			if sqlNoise[strings.ToLower(name)] {
				continue
			}
			line := 1 + strings.Count(content[:r[0]+m[0]], "\n")
			write := keyword == "into" || keyword == "update" ||
				strings.HasPrefix(keyword, "delete") || strings.HasPrefix(keyword, "create table")

			key := strings.ToLower(name)
			if ex, ok := seen[key]; ok {
				// A table both read and written is reported as written: the
				// stronger relationship is the one that matters for a change.
				ex.Write = ex.Write || write
				continue
			}
			seen[key] = &tableRef{Name: name, Write: write, Line: line}
		}
	}

	out := make([]tableRef, 0, len(seen))
	for _, k := range sortedKeys(seen) {
		out = append(out, *seen[k])
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
