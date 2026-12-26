package db

import (
	"path"
	"regexp"
	"strings"
)

// Column facts: what a schema source says about one column of one table.
//
// # Where a column is stated, and how far that goes
//
// A schema snapshot (schema.sql, Rails' structure.sql, a pg_dump) and an ORM
// declaration (a Prisma model, a GORM struct, a JPA entity, a SQLAlchemy
// class) state the schema as it is now. A migration states one step towards
// it. GraphLume reads every migration but does not replay them in order, so a
// column a migration adds may be dropped or renamed by a later one, and a
// column it alters may not exist at HEAD. The analyzer keeps the difference:
// SchemaOrigin says which kind of source a file is, ColumnDef.Op what the
// statement does to the column, and the caller decides how much that is worth.

// SchemaOrigin is the kind of source a column fact came from.
type SchemaOrigin string

const (
	// OriginSnapshot is a dump of the whole schema: schema.sql or
	// structure.sql, by file name.
	OriginSnapshot SchemaOrigin = "snapshot"
	// OriginMigration is one incremental step: a .sql file under a migrations
	// directory, or named the way a migration tool names its files.
	OriginMigration SchemaOrigin = "migration"
	// OriginPrisma is a Prisma schema's model block.
	OriginPrisma SchemaOrigin = "prisma"
	// OriginORM is an entity declared in code: a GORM struct, a JPA entity, a
	// SQLAlchemy class.
	OriginORM SchemaOrigin = "orm"
	// OriginSQL is any other SQL: a .sql file that is neither a snapshot nor
	// a migration, or SQL embedded in source.
	OriginSQL SchemaOrigin = "sql"
)

// ColumnOp is what a statement does to a column.
type ColumnOp string

const (
	// OpDeclare is a column in a CREATE TABLE or an ORM declaration.
	OpDeclare ColumnOp = "declare"
	// OpAdd is ALTER TABLE ... ADD [COLUMN].
	OpAdd ColumnOp = "add"
	// OpAlter is ALTER [COLUMN], MODIFY [COLUMN]: the column must already
	// exist, and its definition changes.
	OpAlter ColumnOp = "alter"
	// OpDrop is DROP [COLUMN].
	OpDrop ColumnOp = "drop"
	// OpRenameFrom and OpRenameTo are the two names of RENAME COLUMN a TO b
	// (and MySQL's CHANGE old new type): the name that goes and the one that
	// comes.
	OpRenameFrom ColumnOp = "rename_from"
	OpRenameTo   ColumnOp = "rename_to"
)

// States reports whether the op says the column exists once the statement
// has run. A drop, an alter and the old half of a rename name a column the
// statement found, not one it leaves.
func (o ColumnOp) States() bool {
	return o == OpDeclare || o == OpAdd || o == OpRenameTo
}

// ColumnDef is one column a statement names, with what it does to it.
type ColumnDef struct {
	// Name is lowercased and unquoted.
	Name string
	// Type is the declared type as written, lowercased, with its arguments
	// ("varchar(255)", "timestamp with time zone"); "" when the statement
	// does not state one.
	Type string
	Op   ColumnOp
}

// ColumnDefs returns the statement's column facts. A statement that states
// definitions carries them in Defs; an ORM extractor that knows only names
// fills Columns, and those are declarations without a type. A statement
// that names columns without defining them (an INSERT list) has none.
func (st Statement) ColumnDefs() []ColumnDef {
	if len(st.Defs) > 0 {
		return st.Defs
	}
	if st.Access != AccessDDL || st.Existing {
		return nil
	}
	out := make([]ColumnDef, 0, len(st.Columns))
	for _, c := range st.Columns {
		out = append(out, ColumnDef{Name: c, Op: OpDeclare})
	}
	return out
}

// migrationDirs are the directory names migration tools write into: Flyway
// (db/migration), golang-migrate, goose, Prisma, Knex, Django and Rails
// (migrations, migrate), Alembic (versions, under alembic).
var migrationDirs = map[string]bool{
	"migration": true, "migrations": true, "migrate": true,
}

// migrationName matches the file names migration tools give their files
// wherever they sit: Flyway's V1__name.sql (and U, R), and golang-migrate's
// 0001_name.up.sql / .down.sql.
var migrationName = regexp.MustCompile(`^(?:[vur]\d[\w.]*__.+|.+\.(?:up|down))\.sql$`)

// SchemaOriginOf says what kind of schema source the file at p is, from its
// path alone. A snapshot is named for what it is, wherever it sits; anything
// else under a migrations directory, or named like a migration, is one step
// of a sequence.
func SchemaOriginOf(p string) SchemaOrigin {
	clean := strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(clean)
	switch {
	case strings.HasSuffix(base, ".prisma"):
		return OriginPrisma
	case !strings.HasSuffix(base, ".sql"):
		return OriginSQL
	case base == "schema.sql" || base == "structure.sql":
		return OriginSnapshot
	case migrationName.MatchString(base):
		return OriginMigration
	}
	dirs := strings.Split(path.Dir(clean), "/")
	for i, d := range dirs {
		if migrationDirs[d] || d == "versions" && i > 0 && dirs[i-1] == "alembic" {
			return OriginMigration
		}
	}
	return OriginSQL
}

// columnStop are the words that end a column's type in a definition: what
// follows is a constraint, a default or an option, not part of the type.
var columnStop = map[string]bool{
	"NOT": true, "NULL": true, "DEFAULT": true, "PRIMARY": true, "REFERENCES": true,
	"UNIQUE": true, "CHECK": true, "CONSTRAINT": true, "COLLATE": true,
	"GENERATED": true, "AUTO_INCREMENT": true, "AUTOINCREMENT": true, "IDENTITY": true,
	"COMMENT": true, "ON": true, "FIRST": true, "AFTER": true, "USING": true,
	"KEY": true, "CHARSET": true, "STORED": true, "VIRTUAL": true,
}

// notAColumn are the words that open a table-level item rather than a
// column: `ADD CONSTRAINT`, `DROP INDEX`, `ADD PRIMARY KEY (id)`.
var notAColumn = map[string]bool{
	"CONSTRAINT": true, "PRIMARY": true, "FOREIGN": true, "UNIQUE": true,
	"CHECK": true, "INDEX": true, "KEY": true, "FULLTEXT": true, "SPATIAL": true,
	"EXCLUDE": true, "DEFAULT": true, "PARTITION": true, "PERIOD": true,
}

// columnTypeText renders a definition's type tokens as one string: the
// words up to the first constraint word, joined by spaces, with arguments
// kept tight ("varchar(255)", "numeric(10,2)").
func columnTypeText(toks []string) string {
	var b strings.Builder
	depth := 0
	for i, t := range toks {
		if depth == 0 && columnStop[upperASCII(t)] {
			break
		}
		// CHARACTER opens PostgreSQL's `character varying` and MySQL's
		// `CHARACTER SET utf8mb4`; only the second ends the type.
		if depth == 0 && upperASCII(t) == "CHARACTER" && i+1 < len(toks) && upperASCII(toks[i+1]) == "SET" {
			break
		}
		switch t {
		case "(":
			depth++
			b.WriteString("(")
			continue
		case ")":
			if depth == 0 {
				return strings.ToLower(b.String())
			}
			depth--
			b.WriteString(")")
			continue
		case ",":
			if depth == 0 {
				return strings.ToLower(b.String())
			}
			b.WriteString(",")
			continue
		}
		if s := b.String(); s != "" && !strings.HasSuffix(s, "(") && !strings.HasSuffix(s, ",") {
			b.WriteByte(' ')
		}
		b.WriteString(t)
	}
	return strings.ToLower(b.String())
}

// splitTopLevel splits tokens on the commas outside parentheses.
func splitTopLevel(toks []string) [][]string {
	var out [][]string
	depth, start := 0, 0
	for i, t := range toks {
		switch t {
		case "(":
			depth++
		case ")":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, toks[start:i])
				start = i + 1
			}
		}
	}
	return append(out, toks[start:])
}

// columnName returns the column a token names, or "" when it is not one.
func columnName(t string) string {
	if !isIdentifier(t) {
		return ""
	}
	return unqualifiedIdent(t)
}

// createTableDefs reads a CREATE TABLE's column definitions with their types.
// The names are the ones createTableColumns reads; the type is what follows
// each name up to its first constraint word.
func createTableDefs(toks []string) []ColumnDef {
	open := -1
	for i, t := range toks {
		if upperASCII(t) == "AS" {
			// CREATE TABLE t AS SELECT max(a) ...: the parenthesis that follows is
			// the query's.
			return nil
		}
		if t == "(" {
			open = i
			break
		}
	}
	if open < 0 {
		return nil
	}
	body := toks[open+1:]
	depth := 0
	for i, t := range body {
		if t == "(" {
			depth++
		} else if t == ")" {
			if depth == 0 {
				body = body[:i]
				break
			}
			depth--
		}
	}
	var out []ColumnDef
	for _, item := range splitTopLevel(body) {
		if len(item) == 0 || constraintKeywords[upperASCII(item[0])] || notAColumn[upperASCII(item[0])] {
			continue
		}
		name := columnName(item[0])
		if name == "" {
			continue
		}
		out = append(out, ColumnDef{Name: name, Type: columnTypeText(item[1:]), Op: OpDeclare})
	}
	return out
}

// alterTableDefs reads what an ALTER TABLE does to columns, in the spellings
// PostgreSQL, MySQL and SQLite share or each add:
//
//	ADD [COLUMN] [IF NOT EXISTS] c type ...   ADD (c1 type, c2 type)
//	DROP [COLUMN] [IF EXISTS] c
//	ALTER [COLUMN] c TYPE t | SET ... | DROP ...   MODIFY [COLUMN] c type
//	RENAME [COLUMN] a TO b                   CHANGE [COLUMN] a b type
//
// Table-level actions (ADD CONSTRAINT, DROP INDEX, RENAME TO, OWNER TO) name
// no column and give nothing.
func alterTableDefs(toks []string) []ColumnDef {
	// ALTER TABLE [IF EXISTS] [ONLY] name action, action ...
	i := 2
	for i < len(toks) && skipBeforeTable[upperASCII(toks[i])] {
		i++
	}
	if i >= len(toks) {
		return nil
	}
	var out []ColumnDef
	for _, act := range splitTopLevel(toks[i+1:]) {
		out = append(out, alterAction(act)...)
	}
	return out
}

func alterAction(act []string) []ColumnDef {
	if len(act) == 0 {
		return nil
	}
	verb := upperASCII(act[0])
	rest := act[1:]
	if len(rest) > 0 && upperASCII(rest[0]) == "COLUMN" {
		rest = rest[1:]
	} else if len(rest) > 0 && notAColumn[upperASCII(rest[0])] {
		return nil
	}
	skip := func(words ...string) {
		for _, w := range words {
			if len(rest) > 0 && upperASCII(rest[0]) == w {
				rest = rest[1:]
			}
		}
	}
	name := func(k int) string {
		if k < len(rest) {
			return columnName(rest[k])
		}
		return ""
	}
	switch verb {
	case "ADD":
		if len(rest) > 0 && rest[0] == "(" {
			// MySQL: ADD (c1 type, c2 type).
			var out []ColumnDef
			for _, d := range createTableDefs(append([]string{"ADD"}, rest...)) {
				d.Op = OpAdd
				out = append(out, d)
			}
			return out
		}
		skip("IF", "NOT", "EXISTS")
		if n := name(0); n != "" {
			return []ColumnDef{{Name: n, Type: columnTypeText(rest[1:]), Op: OpAdd}}
		}
	case "DROP":
		skip("IF", "EXISTS")
		if n := name(0); n != "" {
			return []ColumnDef{{Name: n, Op: OpDrop}}
		}
	case "ALTER", "MODIFY":
		n := name(0)
		if n == "" {
			return nil
		}
		typ := ""
		switch {
		case verb == "MODIFY":
			typ = columnTypeText(rest[1:])
		case len(rest) > 2 && upperASCII(rest[1]) == "TYPE":
			typ = columnTypeText(rest[2:])
		case len(rest) > 4 && upperASCII(rest[1]) == "SET" && upperASCII(rest[2]) == "DATA" && upperASCII(rest[3]) == "TYPE":
			typ = columnTypeText(rest[4:])
		}
		return []ColumnDef{{Name: n, Type: typ, Op: OpAlter}}
	case "RENAME":
		// RENAME TO t renames the table; RENAME [COLUMN] a TO b a column.
		if len(rest) >= 3 && upperASCII(rest[1]) == "TO" {
			from, to := name(0), name(2)
			if from != "" && to != "" {
				return []ColumnDef{{Name: from, Op: OpRenameFrom}, {Name: to, Op: OpRenameTo}}
			}
		}
	case "CHANGE":
		from, to := name(0), name(1)
		if from != "" && to != "" {
			return []ColumnDef{{Name: from, Op: OpRenameFrom}, {Name: to, Type: columnTypeText(rest[2:]), Op: OpRenameTo}}
		}
	}
	return nil
}
