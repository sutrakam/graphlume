package registry

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestQueryGraphRefusesAllocatorsAndRawPages: randomblob and zeroblob build a
// value of any size from one number (randomblob(900000000) took 900 MB and
// ran 14.7 s past the 3 s timeout, which SQLite checks only between
// operations), and sqlite_dbpage and dbstat read the database's raw pages,
// free pages included, where deleted or redacted text can remain.
func TestQueryGraphRefusesAllocatorsAndRawPages(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	for _, q := range []string{
		"SELECT length(randomblob(900000000))",
		"SELECT length(\"randomblob\"(900000000))",
		"SELECT length(ZEROBLOB(900000000))",
		"SELECT * FROM sqlite_dbpage",
		"SELECT data FROM main.sqlite_dbpage WHERE pgno = 1",
		"SELECT * FROM sqlite_dbpage('main')",
		"SELECT * FROM dbstat",
		"SELECT name, payload FROM \"dbstat\"('main')",
	} {
		began := time.Now()
		_, err := reg.QueryGraph(ctx, q, 10)
		if err == nil {
			t.Errorf("QueryGraph(%q) was accepted; want it refused", q)
			continue
		}
		if !strings.Contains(err.Error(), "forbidden") {
			t.Errorf("QueryGraph(%q) = %v; want a refusal naming the forbidden function", q, err)
		}
		if d := time.Since(began); d > time.Second {
			t.Errorf("QueryGraph(%q) took %s to refuse", q, d)
		}
	}
}

// TestQueryGraphCapsValueLength: a value can also be grown without
// randomblob, by doubling a string in a recursive query or by replace(). The
// query connection carries a length limit, so SQLite refuses such a value
// before allocating it, well inside the timeout.
func TestQueryGraphCapsValueLength(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	for _, q := range []string{
		"WITH RECURSIVE r(s, n) AS (SELECT 'xxxxxxxx', 0 UNION ALL SELECT s || s, n + 1 FROM r WHERE n < 40) SELECT max(length(s)) FROM r",
		"SELECT length(replace(replace(replace(replace(replace('xxxxxxxxxxxx', 'x', 'xxxxxxxxxxxx'), 'x', 'xxxxxxxxxxxx'), 'x', 'xxxxxxxxxxxx'), 'x', 'xxxxxxxxxxxx'), 'x', 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'))",
		"SELECT length(printf('%.*c', 900000000, 'x'))",
	} {
		began := time.Now()
		_, err := reg.QueryGraph(ctx, q, 10)
		if err == nil {
			t.Errorf("QueryGraph(%q) succeeded; want the value refused as too large", q)
			continue
		}
		if !strings.Contains(err.Error(), "larger than") {
			t.Errorf("QueryGraph(%q) = %v; want the length limit named", q, err)
		}
		if d := time.Since(began); d > 2*time.Second {
			t.Errorf("QueryGraph(%q) took %s", q, d)
		}
	}
}

// TestQueryGraphRestoresTheConnection: the limits are the query's only. The
// store under test has one connection, so a write after the query runs on
// the connection the query used, and a value over the query's limit still
// goes in.
func TestQueryGraphRestoresTheConnection(t *testing.T) {
	ctx := context.Background()
	reg, db := newTestRegistry(t)
	if _, err := reg.QueryGraph(ctx, "SELECT length(replace(hex(zeroblob(4)), '0', 'x')) AS n", 10); err == nil {
		t.Fatal("a query naming zeroblob was accepted")
	}
	if _, err := reg.QueryGraph(ctx, "SELECT 1 AS n", 10); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT length(randomblob(?))", 32<<20).Scan(&n); err != nil {
		t.Fatalf("after QueryGraph the connection still refuses a large value: %v", err)
	}
	if n != 32<<20 {
		t.Fatalf("length = %d", n)
	}
	var qo int
	if err := db.QueryRowContext(ctx, "PRAGMA query_only").Scan(&qo); err != nil || qo != 0 {
		t.Fatalf("query_only = %d, %v after QueryGraph", qo, err)
	}
}

// TestQueryGraphCapsTheResult: 200 rows of 1 MiB values are refused rather
// than held in memory and serialised.
func TestQueryGraphCapsTheResult(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	q := "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 200) " +
		"SELECT n, printf('%.*c', 1000000, 'x') AS s FROM r"
	_, err := reg.QueryGraph(ctx, q, 200)
	if err == nil || !strings.Contains(err.Error(), "result") {
		t.Fatalf("QueryGraph = %v; want the result size refused", err)
	}
}
