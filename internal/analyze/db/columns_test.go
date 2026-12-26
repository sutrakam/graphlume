package db

import (
	"strings"
	"testing"
)

func TestSchemaOriginOfPaths(t *testing.T) {
	for p, want := range map[string]SchemaOrigin{
		"db/schema.sql":                             OriginSnapshot,
		"db/structure.sql":                          OriginSnapshot,
		"db/migrations/schema.sql":                  OriginSnapshot,
		`DB\Structure.SQL`:                          OriginSnapshot,
		"db/migrations/0001_init.sql":               OriginMigration,
		"src/main/resources/db/migration/x.sql":     OriginMigration,
		"V3__add_index.sql":                         OriginMigration,
		"sql/0002_users.down.sql":                   OriginMigration,
		"prisma/migrations/2024_init/migration.sql": OriginMigration,
		"alembic/versions/abc_add.sql":              OriginMigration,
		"versions/abc.sql":                          OriginSQL,
		"queries/users.sql":                         OriginSQL,
		"internal/store/users.go":                   OriginSQL,
		"prisma/schema.prisma":                      OriginPrisma,
		"migrations/README.md":                      OriginSQL,
	} {
		if got := SchemaOriginOf(p); got != want {
			t.Errorf("SchemaOriginOf(%q) = %s, want %s", p, got, want)
		}
	}
}

// TestInlineIndexKeepsTheTable: an INDEX inside a CREATE TABLE body, or
// after an ALTER TABLE's ADD, is an index of the table. Reading it as an
// index statement looked for the table after ON, found none, and lost the
// table and every column with it.
func TestInlineIndexKeepsTheTable(t *testing.T) {
	st, ok := Parse("CREATE TABLE t (id int, name varchar(20), INDEX idx_name (name), FULLTEXT KEY ft (name))")
	if !ok || len(st.Tables) != 1 || st.Tables[0] != "t" || st.Existing {
		t.Fatalf("Parse = %+v, %v; want a declaration of t", st, ok)
	}
	if got := strings.Join(st.Columns, ","); got != "id,name" {
		t.Errorf("columns = %s, want id,name", got)
	}
	st, ok = Parse("ALTER TABLE t ADD COLUMN email text, ADD INDEX idx_email (email)")
	if !ok || len(st.Tables) != 1 || st.Tables[0] != "t" || !st.Existing {
		t.Fatalf("Parse = %+v, %v; want an existing-table DDL on t", st, ok)
	}
	if len(st.Defs) != 1 || st.Defs[0] != (ColumnDef{Name: "email", Type: "text", Op: OpAdd}) {
		t.Errorf("defs = %+v, want one add of email text", st.Defs)
	}
	// A real index statement still names its table after ON and no column.
	st, ok = Parse("CREATE UNIQUE INDEX idx_t ON t (name)")
	if !ok || st.Tables[0] != "t" || len(st.Defs) != 0 || !st.Existing {
		t.Errorf("CREATE UNIQUE INDEX = %+v, %v", st, ok)
	}
}

// TestAlterTableTableActionsNameNoColumn: what an ALTER TABLE does to the
// table as a whole is not a column change.
func TestAlterTableTableActionsNameNoColumn(t *testing.T) {
	for _, q := range []string{
		"ALTER TABLE t ADD CONSTRAINT t_pk PRIMARY KEY (id)",
		"ALTER TABLE t ADD PRIMARY KEY (id)",
		"ALTER TABLE t DROP CONSTRAINT t_fk",
		"ALTER TABLE t RENAME TO t2",
		"ALTER TABLE t RENAME CONSTRAINT a TO b",
		"ALTER TABLE t OWNER TO admin",
		"ALTER TABLE t ADD FOREIGN KEY (a) REFERENCES u (id)",
		"ALTER TABLE t ALTER CONSTRAINT c DEFERRABLE",
	} {
		st, _ := Parse(q)
		if len(st.Defs) != 0 {
			t.Errorf("%s: defs = %+v, want none", q, st.Defs)
		}
	}
}

// FuzzColumnDefs holds the column reader to the same properties FuzzParse
// holds tables to: no panic, no empty name, no keyword as a column unless
// the source quoted it, and an op on every fact.
func FuzzColumnDefs(f *testing.F) {
	for _, s := range []string{
		"CREATE TABLE t (id int, name varchar(10) NOT NULL, PRIMARY KEY (id))",
		"ALTER TABLE t ADD COLUMN a int, DROP COLUMN b, ALTER COLUMN c TYPE text",
		"ALTER TABLE t RENAME COLUMN a TO b",
		"ALTER TABLE t CHANGE a b varchar(5)",
		"ALTER TABLE t ADD (a int, b text)",
		"ALTER TABLE t MODIFY COLUMN a bigint",
		"ALTER TABLE",
		"ALTER TABLE t ADD",
		"ALTER TABLE t RENAME COLUMN a TO",
		"CREATE TABLE t (",
		"ALTER TABLE t ADD ((((",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		st, _ := Parse(s)
		for _, d := range st.ColumnDefs() {
			if d.Name == "" {
				t.Fatalf("empty column name from %q", s)
			}
			switch d.Op {
			case OpDeclare, OpAdd, OpAlter, OpDrop, OpRenameFrom, OpRenameTo:
			default:
				t.Fatalf("column %q from %q has op %q", d.Name, s, d.Op)
			}
			if sqlKeywords[strings.ToUpper(d.Name)] && !strings.ContainsAny(s, "\"`[") {
				t.Fatalf("keyword %q reported as a column from %q", d.Name, s)
			}
		}
	})
}

func TestTheQueryOfACreateTableAsHoldsNoColumnList(t *testing.T) {
	for sql, want := range map[string]int{
		"CREATE TEMP TABLE t ON COMMIT DROP AS SELECT upper(btrim(a)) AS k FROM s": 0,
		"CREATE TABLE t AS (SELECT a FROM s)":                                      0,
		"CREATE TABLE t (a int, b text) AS SELECT 1, 'x'":                          2,
	} {
		st, ok := Parse(sql)
		if !ok {
			t.Fatalf("not read: %s", sql)
		}
		if got := len(st.ColumnDefs()); got != want {
			t.Errorf("%s: %d columns (%v), want %d", sql, got, st.ColumnDefs(), want)
		}
		if got := len(st.Columns); want == 0 && got != 0 {
			t.Errorf("%s: columns %v, want none", sql, st.Columns)
		}
	}
}
