package db

import (
	"strings"
	"testing"
)

// TestAccessPerTable: a statement that writes one table and reads others does
// not write the ones it reads.
func TestAccessPerTable(t *testing.T) {
	for _, tc := range []struct{ sql, want string }{
		{"SELECT * FROM a JOIN b ON a.id = b.id", "a READ, b READ"},
		{"INSERT INTO archive (id) SELECT id FROM orders o JOIN lines l ON l.o = o.id", "archive WRITE, orders READ, lines READ"},
		{"INSERT INTO t (id) SELECT max(id) + 1 FROM t", "t READ_WRITE"},
		{"INSERT INTO t (id) VALUES (1)", "t WRITE"},
		{"UPDATE invoices SET s = 1 WHERE id IN (SELECT invoice_id FROM voids)", "invoices WRITE, voids READ"},
		{"UPDATE t SET s = x.s FROM staging x WHERE x.id = t.id", "t WRITE, staging READ"},
		{"DELETE FROM a WHERE id IN (SELECT id FROM b)", "a WRITE, b READ"},
		{"DELETE FROM a USING b WHERE a.id = b.id", "a WRITE, b READ"},
		{"DELETE FROM a WHERE id NOT IN (SELECT max(id) FROM a)", "a READ_WRITE"},
		{"MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN UPDATE SET v = s.v", "t WRITE, s READ"},
		{"MERGE INTO t USING (SELECT id FROM s) x ON t.id = x.id WHEN MATCHED THEN DELETE", "t WRITE, s READ"},
		{"WITH old AS (SELECT id FROM orders) DELETE FROM lines WHERE o IN (SELECT id FROM old)", "lines WRITE, orders READ"},
		{"WITH gone AS (DELETE FROM a RETURNING *) INSERT INTO b SELECT * FROM gone", "a WRITE, b WRITE"},
		// The target written as an alias a later clause declares.
		{"UPDATE o SET o.s = 1 FROM orders o JOIN customers c ON c.id = o.c", "orders WRITE, customers READ"},
		{"DELETE o FROM customers c JOIN orders AS o ON o.c = c.id", "orders WRITE, customers READ"},
		{"DELETE orders FROM orders JOIN customers c ON c.id = orders.c", "orders WRITE, customers READ"},
		// MySQL's multi-table UPDATE writes the tables it assigns to.
		{"UPDATE orders o JOIN customers c ON c.id = o.c SET o.s = 1 WHERE c.x = 2", "orders WRITE, customers READ"},
		{"UPDATE orders o JOIN customers c ON c.id = o.c SET c.n = 1", "orders READ, customers WRITE"},
		{"UPDATE orders o JOIN customers c ON c.id = o.c SET o.s = 1, c.n = c.n + 1", "orders WRITE, customers WRITE"},
		{"DROP TABLE a", "a DDL"},
	} {
		st, ok := Parse(tc.sql)
		if !ok {
			t.Errorf("%s: not recognised", tc.sql)
			continue
		}
		got := map[string]bool{}
		for i, table := range st.Tables {
			got[table+" "+string(st.AccessOf(i))] = true
		}
		want := strings.Split(tc.want, ", ")
		same := len(got) == len(want) && len(st.Tables) == len(want)
		for _, w := range want {
			same = same && got[w]
		}
		if !same {
			t.Errorf("%s\n got %v\nwant %s", tc.sql, got, tc.want)
		}
	}
}
