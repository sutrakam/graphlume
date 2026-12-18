package db

import (
	"sort"
	"strings"
	"testing"
)

// A table the analyser reports must be one the statement reads or writes. Each
// case is a way a name that is not a table was reported as one.
func TestParseReportsNoTableThatIsNotOne(t *testing.T) {
	cases := []struct {
		name, sql string
		want      []string
	}{
		{"cte name", `WITH recent AS (SELECT id FROM orders WHERE ts > 1) SELECT * FROM recent JOIN users ON users.id = recent.id`, []string{"orders", "users"}},
		{"two ctes, one reading the other", `WITH a AS (SELECT * FROM t1), b AS (SELECT * FROM a JOIN t2 ON true) SELECT * FROM b`, []string{"t1", "t2"}},
		{"recursive cte", `WITH RECURSIVE tree (id, parent) AS (SELECT id, parent FROM nodes UNION ALL SELECT n.id, n.parent FROM nodes n JOIN tree ON n.parent = tree.id) SELECT * FROM tree`, []string{"nodes"}},
		{"cte with a quoted name", `WITH "Recent" AS (SELECT 1 FROM orders) SELECT * FROM "Recent"`, []string{"orders"}},
		{"cte feeding an insert", `WITH src AS (SELECT * FROM staging) INSERT INTO final SELECT * FROM src`, []string{"final", "staging"}},
		{"cte feeding a delete", `WITH old AS (SELECT id FROM events WHERE ts < 1) DELETE FROM events USING old WHERE events.id = old.id`, []string{"events"}},
		{"table function", `SELECT * FROM generate_series(1, 10) AS g JOIN users u ON u.id = g`, []string{"users"}},
		{"unnest", `SELECT x FROM unnest(ARRAY[1,2]) AS x`, nil},
		{"lateral function", `SELECT * FROM orders o JOIN LATERAL jsonb_each(o.data) kv ON true`, []string{"orders"}},
		{"qualified table function", `SELECT * FROM pg_catalog.generate_series(1, 2)`, nil},
		{"extract from", `SELECT EXTRACT(YEAR FROM created_at) FROM orders`, []string{"orders"}},
		{"extract from qualified", `SELECT extract(epoch FROM o.created_at) FROM orders o`, []string{"orders"}},
		{"substring from", `SELECT SUBSTRING(name FROM 2 FOR 3) FROM users`, []string{"users"}},
		{"substring from column", `SELECT substring(name from pos) FROM users`, []string{"users"}},
		{"trim from", `SELECT TRIM(BOTH ' ' FROM name) FROM users`, []string{"users"}},
		{"overlay from", `SELECT OVERLAY(name PLACING 'x' FROM start_at) FROM users`, []string{"users"}},
		{"is distinct from", `SELECT * FROM users WHERE name IS DISTINCT FROM nickname`, []string{"users"}},
		{"is not distinct from", `UPDATE users SET a = 1 WHERE b IS NOT DISTINCT FROM c`, []string{"users"}},
		{"subquery alias", `SELECT * FROM (SELECT id FROM orders) sub JOIN users ON users.id = sub.id`, []string{"orders", "users"}},
		{"alias used as a qualifier", `SELECT o.id FROM orders o JOIN items i ON i.order_id = o.id`, []string{"items", "orders"}},
		{"string holding sql", `SELECT 'select * from ghosts' AS q FROM users`, []string{"users"}},
		{"string with an escaped quote", `SELECT 'it''s from nowhere' FROM users`, []string{"users"}},
		{"dollar-quoted string", `SELECT $$ from ghosts $$ FROM users`, []string{"users"}},
		{"tagged dollar-quoted string", `SELECT $q$ join ghosts $q$ FROM users`, []string{"users"}},
		{"postgres escape string", `SELECT E'a\' from ghosts' FROM users`, []string{"users"}},
		{"line comment", "SELECT * FROM users -- from ghosts\nWHERE id = 1", []string{"users"}},
		{"block comment", `SELECT * FROM users /* join ghosts */ WHERE id = 1`, []string{"users"}},
		{"mysql hash comment", "SELECT * FROM users # from ghosts\nWHERE id = 1", []string{"users"}},
		{"oracle dual", `SELECT 1 FROM DUAL`, nil},
		{"values list", `SELECT * FROM (VALUES (1), (2)) AS v(x)`, nil},
		{"mysql straight join keyword", `SELECT * FROM a STRAIGHT_JOIN b ON a.id = b.id`, []string{"a", "b"}},
		{"from a parameter", `SELECT * FROM ? WHERE id = 1`, nil},
		{"from a named parameter", `SELECT * FROM :tbl`, nil},
		{"tablesample", `SELECT * FROM users TABLESAMPLE SYSTEM (10)`, []string{"users"}},
		{"on conflict do update", `INSERT INTO users (id) VALUES (1) ON CONFLICT (id) DO UPDATE SET n = excluded.n`, []string{"users"}},
		{"select for update", `SELECT * FROM users WHERE id = 1 FOR UPDATE`, []string{"users"}},
		{"for update of", `SELECT * FROM users u JOIN orders o ON true FOR UPDATE OF u`, []string{"orders", "users"}},
		{"create index using method", `CREATE INDEX idx ON users USING btree (name)`, []string{"users"}},
		{"delete using", `DELETE FROM a USING b WHERE a.id = b.id`, []string{"a", "b"}},
		{"json table function", `SELECT * FROM users, json_each(users.data)`, []string{"users"}},
		{"group by with from in a window", `SELECT rank() OVER (ORDER BY x ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) FROM stats`, []string{"stats"}},
		{"copy from stdin", `COPY users FROM STDIN`, nil},
		{"sql server table hint", `SELECT * FROM orders (NOLOCK) JOIN users (READPAST) ON 1 = 1`, []string{"orders", "users"}},
		{"cte shadowing the table it reads", `WITH users AS (SELECT * FROM users WHERE active) SELECT * FROM users`, []string{"users"}},
		{"qualified name spelled like a cte", `WITH recent AS (SELECT 1 FROM orders) SELECT * FROM shop.recent`, []string{"orders", "recent"}},
		{"materialized cte", `WITH m AS NOT MATERIALIZED (SELECT 1 FROM orders) SELECT * FROM m`, []string{"orders"}},
		{"positional parameter is not a dollar quote", `SELECT * FROM users WHERE a = $1 AND b = $2`, []string{"users"}},
		{"a real table named like a function is kept without a call", `SELECT * FROM unnest`, []string{"unnest"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _ := Parse(tc.sql)
			got := dedupeLower(st.Tables)
			want := append([]string(nil), tc.want...)
			sort.Strings(got)
			sort.Strings(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("tables of %q\n got  %v\n want %v", tc.sql, got, want)
			}
		})
	}
}
