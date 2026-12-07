package registry

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestQueryGraphSafeguards(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)

	// Valid SELECT
	res, err := reg.QueryGraph(ctx, "SELECT count(*) as c FROM symbols", 10)
	if err != nil {
		t.Fatalf("valid select failed: %v", err)
	}
	if len(res.Columns) != 1 || res.Columns[0] != "c" {
		t.Errorf("unexpected columns: %v", res.Columns)
	}

	// Reject INSERT
	_, err = reg.QueryGraph(ctx, "INSERT INTO symbols (name) VALUES ('evil')", 10)
	if err == nil || !strings.Contains(err.Error(), "only read-only") {
		t.Errorf("expected rejection of INSERT, got: %v", err)
	}

	// Reject DROP
	_, err = reg.QueryGraph(ctx, "DROP TABLE symbols", 10)
	if err == nil {
		t.Errorf("expected rejection of DROP")
	}

	// Reject chained statements with semicolon
	_, err = reg.QueryGraph(ctx, "SELECT 1; DROP TABLE symbols", 10)
	if err == nil || !strings.Contains(err.Error(), "multi-statement") {
		t.Errorf("expected rejection of semicolon chaining, got: %v", err)
	}

	// Reject PRAGMA
	_, err = reg.QueryGraph(ctx, "SELECT * FROM (PRAGMA table_info(symbols))", 10)
	if err == nil || !strings.Contains(err.Error(), "forbidden keyword") {
		t.Errorf("expected rejection of PRAGMA, got: %v", err)
	}
}

// TestQueryGraphRejectsWhitespaceAndFunctionBypasses covers forms the old
// keyword list ("PRAGMA ", "DELETE " with a trailing space) did not match: a
// tab or newline after the keyword, and the pragma_* table-valued functions.
func TestQueryGraphRejectsWhitespaceAndFunctionBypasses(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	for _, q := range []string{
		"SELECT * FROM pragma_table_info('symbols')",
		"SELECT * FROM \"pragma_table_info\"('symbols')",
		"SELECT name FROM PRAGMA_database_list",
		"WITH x AS (SELECT 1) DELETE\tFROM symbols",
		"WITH x AS (SELECT 1)\nINSERT\nINTO files(path) VALUES ('x')",
		"WITH x AS (SELECT 1) UPDATE/**/symbols SET name = 'x'",
		"WITH x AS (SELECT 1) REPLACE INTO files(path) VALUES ('x')",
		"SELECT 1 --\n; ATTACH DATABASE 'x' AS y",
		"SELECT load_extension('x')",
	} {
		if _, err := reg.QueryGraph(ctx, q, 10); err == nil {
			t.Errorf("QueryGraph(%q) was accepted; want it rejected", q)
		}
	}
}

// TestQueryGraphAcceptsKeywordsInsideLiterals: a ';' or a keyword inside a
// string literal, a quoted identifier or a comment is data, not a statement.
func TestQueryGraphAcceptsKeywordsInsideLiterals(t *testing.T) {
	ctx := context.Background()
	reg, _ := newTestRegistry(t)
	for _, q := range []string{
		"SELECT ';' AS s",
		"SELECT 'DROP TABLE symbols; PRAGMA x' AS s",
		"SELECT 'it''s; fine' AS s",
		"SELECT 1 AS \"delete \" -- DROP TABLE symbols;",
		"SELECT replace('a', 'a', 'b') AS r",
		"/* lead */ SELECT 1 AS one;",
		"select count(*) from symbols;;",
	} {
		if _, err := reg.QueryGraph(ctx, q, 10); err != nil {
			t.Errorf("QueryGraph(%q) = %v; want it accepted", q, err)
		}
	}
}

// TestQueryGraphRunsOnQueryOnlyConnection: the statement runs on a connection
// with query_only on, so a write that got past the parser still fails, and the
// setting does not leak onto the pool's other users.
func TestQueryGraphRunsOnQueryOnlyConnection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TABLE t(x INTEGER)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	reg := New(db)

	if _, err := reg.runReadOnlyQuery(ctx, `DELETE FROM t RETURNING x`, 10); err == nil {
		t.Fatal("a DELETE ran on the query connection; want query_only to refuse it")
	}
	if _, err := reg.QueryGraph(ctx, "SELECT count(*) FROM t", 10); err != nil {
		t.Fatalf("select: %v", err)
	}
	// The reader pool is still writable for the code that writes through it.
	for range 10 {
		if _, err := db.ExecContext(ctx, `INSERT INTO t(x) VALUES (1)`); err != nil {
			t.Fatalf("query_only leaked onto the pool: %v", err)
		}
	}
}

// TestCheckReadOnlySQLRejectsBindParameters pins a hole FuzzCheckReadOnlySQL's
// oracle exposed. SQLite reads `$name`, `@name`, `:name` and `#name` with a
// Tcl-style suffix, `(...)` up to the first space or `)`, as ONE token: in
// `SELECT $a(') ; DELETE FROM symbols; --'` the quote belongs to the
// parameter, and SQLite reads a second statement, the DELETE. The checker
// read a string literal there and accepted the text as one SELECT; only the
// driver's refusal to run a statement with an unbound parameter kept the
// DELETE from being prepared. QueryGraph binds no arguments, so a parameter
// of any form can never run and is refused before SQLite sees it.
func TestCheckReadOnlySQLRejectsBindParameters(t *testing.T) {
	for _, q := range []string{
		"SELECT $a(') ; DELETE FROM symbols; --'",
		"SELECT @a(');DELETE FROM symbols--'",
		"SELECT :a::b(');DELETE FROM symbols--'",
		"SELECT #a(');DELETE FROM symbols--'",
		"SELECT * FROM symbols WHERE name = $n",
		"SELECT * FROM symbols WHERE name = :n",
		"SELECT * FROM symbols WHERE name = @n",
		"SELECT * FROM symbols WHERE id = ?",
		"SELECT * FROM symbols WHERE id = ?1",
	} {
		err := checkReadOnlySQL(q)
		if err == nil || !strings.Contains(err.Error(), "parameter") {
			t.Errorf("checkReadOnlySQL(%q) = %v, want a bind-parameter refusal", q, err)
		}
	}
	for _, q := range []string{
		"SELECT '$a(' AS s",
		"SELECT \"@x\" FROM (SELECT 1 AS \"@x\")",
		"SELECT a$b FROM (SELECT 1 AS a$b)",
		"SELECT 1 -- :x ?\n",
		"SELECT 1 /* $a( */",
	} {
		if err := checkReadOnlySQL(q); err != nil {
			t.Errorf("checkReadOnlySQL(%q) = %v, want it accepted", q, err)
		}
	}
}
