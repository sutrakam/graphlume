package analyze

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/db"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// columnsOf indexes a result's column facts and column symbols by
// "table.column|op" and by FQN.
func columnsOf(res Result) (map[string]ColumnFact, map[string]model.Symbol) {
	facts := map[string]ColumnFact{}
	for _, f := range res.Columns {
		facts[f.Table+"."+f.Column+"|"+string(f.Op)] = f
	}
	syms := map[string]model.Symbol{}
	for _, s := range res.Symbols {
		if s.Kind == model.KindColumn {
			syms[s.FQN] = s
		}
	}
	return facts, syms
}

// TestSchemaHighFromPrismaAndSQLSnapshot: a Prisma model, a GORM entity, a
// schema.sql and a Rails structure.sql each state the schema as it is, so
// every column they declare is high, typed where they say, with no caveat;
// and never exact, which only a compiler may claim.
func TestSchemaHighFromPrismaAndSQLSnapshot(t *testing.T) {
	cases := []struct {
		name, path, src string
		origin          db.SchemaOrigin
		want            map[string]string // "table.column" -> type
		absent          []string
	}{
		{
			name: "prisma", path: "prisma/schema.prisma", origin: db.OriginPrisma,
			src: `model User {
  id       Int     @id @default(autoincrement())
  email    String  @unique @map("email_address")
  nickname String?
  role     Role
  posts    Post[]
  @@map("users")
}

model Post {
  id       Int  @id
  author   User @relation(fields: [authorId], references: [id])
  authorId Int
}

enum Role {
  ADMIN
  MEMBER
}
`,
			want: map[string]string{
				"users.id": "int", "users.email_address": "string", "users.nickname": "string?",
				"users.role": "role", "post.id": "int", "post.authorid": "int",
			},
			absent: []string{"users.posts", "users.email", "post.author"},
		},
		{
			name: "schema.sql", path: "db/schema.sql", origin: db.OriginSnapshot,
			src: `CREATE TABLE accounts (
  id bigint PRIMARY KEY,
  email character varying(255) NOT NULL,
  balance numeric(12,2) DEFAULT 0,
  CONSTRAINT accounts_email_key UNIQUE (email)
);`,
			want: map[string]string{
				"accounts.id": "bigint", "accounts.email": "character varying(255)",
				"accounts.balance": "numeric(12,2)",
			},
			absent: []string{"accounts.constraint"},
		},
		{
			name: "structure.sql", path: "db/structure.sql", origin: db.OriginSnapshot,
			src: `CREATE TABLE public.orders (
    id bigint NOT NULL,
    placed_at timestamp(6) without time zone
);
ALTER TABLE ONLY public.orders ALTER COLUMN id SET DEFAULT nextval('orders_id_seq'::regclass);`,
			want: map[string]string{
				"orders.id": "bigint", "orders.placed_at": "timestamp(6) without time zone",
			},
		},
		{
			name: "gorm", path: "internal/store/order.go", origin: db.OriginORM,
			src: `package store

import "gorm.io/gorm"

type Order struct {
	gorm.Model
	CustomerID uint
	Total      int64  ` + "`gorm:\"column:total_cents\"`" + `
	Note       string ` + "`gorm:\"-\"`" + `
	Items      []Item ` + "`gorm:\"foreignKey:OrderID\"`" + `
	internal   bool
}

type Item struct {
	OrderID uint
}

func (Order) TableName() string { return "orders" }
`,
			want: map[string]string{
				"orders.id": "uint", "orders.created_at": "time.time", "orders.deleted_at": "gorm.deletedat",
				"orders.customer_id": "uint", "orders.total_cents": "int64",
			},
			absent: []string{"orders.note", "orders.items", "orders.internal", "orders.total"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := File(c.path, []byte(c.src), nil)
			facts, syms := columnsOf(res)
			for col, typ := range c.want {
				f, ok := facts[col+"|declare"]
				if !ok {
					t.Errorf("%s: no declaration of %s; got %v", c.path, col, facts)
					continue
				}
				if f.Confidence != model.ConfidenceHigh || f.Caveat != "" || f.Origin != c.origin {
					t.Errorf("%s: %s is %s/%q from %s, want high, no caveat, from %s",
						c.path, col, f.Confidence, f.Caveat, f.Origin, c.origin)
				}
				if f.Type != typ {
					t.Errorf("%s: %s has type %q, want %q", c.path, col, f.Type, typ)
				}
				table, column, _ := strings.Cut(col, ".")
				s, ok := syms[ColumnFQN(table, column)]
				if !ok {
					t.Errorf("%s: %s has no column symbol", c.path, col)
					continue
				}
				if s.Confidence != model.ConfidenceHigh || s.Signature != typ {
					t.Errorf("%s: symbol %s is %s with signature %q, want high with %q",
						c.path, s.FQN, s.Confidence, s.Signature, typ)
				}
			}
			for _, col := range c.absent {
				if _, ok := facts[col+"|declare"]; ok {
					t.Errorf("%s: %s is not a column, but was declared", c.path, col)
				}
			}
			for _, f := range res.Columns {
				if f.Confidence == model.ConfidenceExact {
					t.Errorf("%s: %s.%s claims exact", c.path, f.Table, f.Column)
				}
			}
		})
	}
}

// TestIncrementalMigrationsTaggedMediumOrLow: a migration states one step.
// What it creates or adds is medium, what it alters, drops or renames away
// is low, and every fact carries incremental_migrations_not_replayed,
// because no migration is replayed against the others. A column it only
// alters or drops is no declaration and gets no node.
func TestIncrementalMigrationsTaggedMediumOrLow(t *testing.T) {
	type want struct {
		conf model.Confidence
		node bool
	}
	cases := []struct {
		path, src string
		want      map[string]want // "table.column|op"
	}{
		{
			path: "db/migrations/0001_init.up.sql",
			src:  `CREATE TABLE users (id bigint PRIMARY KEY, email text NOT NULL);`,
			want: map[string]want{
				"users.id|declare":    {model.ConfidenceMedium, true},
				"users.email|declare": {model.ConfidenceMedium, true},
			},
		},
		{
			path: "src/main/resources/db/migration/V2__users_profile.sql",
			src: `ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name varchar(80) NOT NULL DEFAULT '',
  ALTER COLUMN email TYPE citext,
  DROP COLUMN legacy_flag,
  ADD CONSTRAINT users_email_key UNIQUE (email);
ALTER TABLE users RENAME COLUMN login TO handle;`,
			want: map[string]want{
				"users.display_name|add":    {model.ConfidenceMedium, true},
				"users.email|alter":         {model.ConfidenceLow, false},
				"users.legacy_flag|drop":    {model.ConfidenceLow, false},
				"users.login|rename_from":   {model.ConfidenceLow, false},
				"users.handle|rename_to":    {model.ConfidenceMedium, true},
				"users.users_email_key|add": {},
				"users.constraint|add":      {},
			},
		},
		{
			path: "db/migrate/20240101_mysql.sql",
			src: "ALTER TABLE `orders` ADD (`shipped_at` datetime NULL, `carrier` varchar(32)), " +
				"MODIFY COLUMN `total` decimal(10,2) NOT NULL, CHANGE `ref` `reference` varchar(64), ADD INDEX idx_carrier (carrier);",
			want: map[string]want{
				"orders.shipped_at|add":      {model.ConfidenceMedium, true},
				"orders.carrier|add":         {model.ConfidenceMedium, true},
				"orders.total|alter":         {model.ConfidenceLow, false},
				"orders.ref|rename_from":     {model.ConfidenceLow, false},
				"orders.reference|rename_to": {model.ConfidenceMedium, true},
				"orders.idx_carrier|add":     {},
				"orders.index|add":           {},
			},
		},
	}
	for _, c := range cases {
		res := File(c.path, []byte(c.src), nil)
		facts, syms := columnsOf(res)
		for key, w := range c.want {
			f, ok := facts[key]
			if w.conf == "" {
				if ok {
					t.Errorf("%s: %s is not a column change, but was recorded", c.path, key)
				}
				continue
			}
			if !ok {
				t.Errorf("%s: no fact %s; got %v", c.path, key, facts)
				continue
			}
			if f.Confidence != w.conf || f.Caveat != CaveatMigrationsNotReplayed || f.Origin != db.OriginMigration {
				t.Errorf("%s: %s is %s/%q from %s, want %s/%q from a migration",
					c.path, key, f.Confidence, f.Caveat, f.Origin, w.conf, CaveatMigrationsNotReplayed)
			}
			s, node := syms[ColumnFQN(f.Table, f.Column)]
			if node != w.node {
				t.Errorf("%s: %s has a node = %v, want %v", c.path, key, node, w.node)
			}
			if node && s.Confidence != w.conf {
				t.Errorf("%s: node %s is %s, want %s", c.path, s.FQN, s.Confidence, w.conf)
			}
		}
	}

	// The same CREATE TABLE outside any migrations directory keeps the high
	// it always had: it declares the table, and nothing says it is a step.
	res := File("sql/tables.sql", []byte(`CREATE TABLE users (id bigint);`), nil)
	if facts, _ := columnsOf(res); facts["users.id|declare"].Confidence != model.ConfidenceHigh {
		t.Errorf("a CREATE TABLE in a plain .sql file is %s, want high", facts["users.id|declare"].Confidence)
	}
}
