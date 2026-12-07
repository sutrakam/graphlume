package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// readOnlyAction reports whether SQLite's authorizer action is one a
// read-only statement may make: reading a column, running a SELECT, calling a
// function other than load_extension, or a recursive CTE. Everything else
// (insert, update, delete, any create, drop or alter, pragma, attach, detach,
// transaction, savepoint, analyze, reindex) writes or changes the connection.
func readOnlyAction(action sqlite.AuthorizerActionCode, arg2 string) bool {
	switch action {
	case sqlite.AuthRead, sqlite.AuthSelect, sqlite.AuthRecursive:
		return true
	case sqlite.AuthFunction:
		return !strings.EqualFold(arg2, "load_extension")
	}
	return false
}

// productionSchema is the CREATE statements of a migrated index, so the
// oracle prepares a query against the tables QueryGraph reads.
func productionSchema(tb testing.TB) []string {
	tb.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, "SELECT sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY rowid")
	if err != nil {
		tb.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			tb.Fatal(err)
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		tb.Fatal(err)
	}
	return out
}

// sqlOracle answers, from SQLite itself, what a query text would make SQLite
// do. It holds two in-memory databases with the production schema: one
// opened through the SQLite C API (as transpiled by modernc), which splits a
// text into the statements SQLite's own tokenizer reads from it, and one
// through the driver, whose authorizer reports what preparing each statement
// asks to do and denies whatever is not read-only, so nothing changes.
type sqlOracle struct {
	tls *libc.TLS
	db  uintptr

	conn   *sql.Conn
	mu     sync.Mutex
	writes []string
}

func newSQLOracle(tb testing.TB) *sqlOracle {
	tb.Helper()
	schema := productionSchema(tb)
	o := &sqlOracle{tls: libc.NewTLS()}
	tb.Cleanup(o.tls.Close)

	name, err := libc.CString(":memory:")
	if err != nil {
		tb.Fatal(err)
	}
	defer libc.Xfree(o.tls, name)
	pdb, free := cWords(tb, o.tls)
	defer free()
	if rc := sqlite3.Xsqlite3_open_v2(o.tls, name, pdb, sqlite3.SQLITE_OPEN_READWRITE|sqlite3.SQLITE_OPEN_CREATE, 0); rc != sqlite3.SQLITE_OK {
		tb.Fatalf("sqlite3_open_v2: %d", rc)
	}
	o.db = word(pdb, 0)
	tb.Cleanup(func() { sqlite3.Xsqlite3_close_v2(o.tls, o.db) })
	for _, q := range schema {
		z, err := libc.CString(q)
		if err != nil {
			tb.Fatal(err)
		}
		// FTS5 shadow tables are listed after the virtual table that
		// already made them; their CREATE fails and is not needed.
		sqlite3.Xsqlite3_exec(o.tls, o.db, z, 0, 0, 0)
		libc.Xfree(o.tls, z)
	}

	ctx := context.Background()
	sdb, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = sdb.Close() })
	sdb.SetMaxOpenConns(1)
	if o.conn, err = sdb.Conn(ctx); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = o.conn.Close() })
	for _, q := range schema {
		_, _ = o.conn.ExecContext(ctx, q)
	}
	err = o.conn.Raw(func(dc any) error {
		reg, ok := dc.(sqlite.AuthorizerRegisterer)
		if !ok {
			return fmt.Errorf("driver connection %T has no authorizer", dc)
		}
		return reg.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, arg2, dbName, _ string) sqlite.AuthorizerReturnCode {
			if readOnlyAction(action, arg2) {
				return sqlite.AuthorizerOK
			}
			o.mu.Lock()
			o.writes = append(o.writes, fmt.Sprintf("action %d (%s %s on %s)", action, arg1, arg2, dbName))
			o.mu.Unlock()
			return sqlite.AuthorizerDeny
		})
	})
	if err != nil {
		tb.Fatal(err)
	}
	return o
}

// cWords is two words of the C library's own memory that the C API can
// write a pointer into. Go memory, even pinned, fails the race detector's
// pointer checks when the C code does arithmetic on it.
func cWords(tb testing.TB, tls *libc.TLS) (uintptr, func()) {
	p := libc.Xcalloc(tls, 2, types.Size_t(unsafe.Sizeof(uintptr(0))))
	if p == 0 {
		tb.Fatal("calloc failed")
	}
	return p, func() { libc.Xfree(tls, p) }
}

// cAddr is the C address p as a pointer. The C library's memory is not Go
// memory, so the collector never moves it.
func cAddr(p uintptr, i int) unsafe.Pointer {
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	return unsafe.Add(base, uintptr(i)*unsafe.Sizeof(uintptr(0)))
}

// word reads the i-th word at p.
func word(p uintptr, i int) uintptr { return *(*uintptr)(cAddr(p, i)) }

// setWord writes the i-th word at p.
func setWord(p uintptr, i int, v uintptr) { *(*uintptr)(cAddr(p, i)) = v }

// statements is the text of each statement SQLite reads from q, in order, up
// to the first that does not prepare: SQLite, and so the driver, runs
// nothing past it. Text after a NUL is not read, as the driver passes q as a
// C string.
func (o *sqlOracle) statements(tb testing.TB, q string) []string {
	if i := strings.IndexByte(q, 0); i >= 0 {
		q = q[:i]
	}
	z, err := libc.CString(q)
	if err != nil {
		tb.Fatal(err)
	}
	defer libc.Xfree(o.tls, z)
	out, free := cWords(tb, o.tls) // the statement, then the tail
	defer free()
	var stmts []string
	for off := 0; off < len(q); {
		setWord(out, 0, 0)
		setWord(out, 1, 0)
		rc := sqlite3.Xsqlite3_prepare_v2(o.tls, o.db, z+uintptr(off), -1,
			out, out+unsafe.Sizeof(uintptr(0)))
		stmt, tail := word(out, 0), word(out, 1)
		if stmt != 0 {
			sqlite3.Xsqlite3_finalize(o.tls, stmt)
		}
		end := int(tail - z)
		if rc != sqlite3.SQLITE_OK || end <= off || end > len(q) {
			break
		}
		if stmt != 0 {
			stmts = append(stmts, q[off:end])
		}
		off = end
	}
	return stmts
}

// writesOf prepares stmt through the driver and returns the actions SQLite
// asked to take that a read-only statement does not. Nothing is executed.
func (o *sqlOracle) writesOf(stmt string) []string {
	o.mu.Lock()
	o.writes = nil
	o.mu.Unlock()
	if st, err := o.conn.PrepareContext(context.Background(), stmt); err == nil {
		_ = st.Close()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.writes...)
}

// verdict is what SQLite would do with q that a read-only query may not:
// read it as more than one statement, or ask to write in any of them.
func (o *sqlOracle) verdict(tb testing.TB, q string) string {
	stmts := o.statements(tb, q)
	if len(stmts) > 1 {
		return fmt.Sprintf("%d statements %q", len(stmts), stmts)
	}
	if len(stmts) == 0 {
		stmts = []string{q}
	}
	if w := o.writesOf(stmts[0]); len(w) != 0 {
		return fmt.Sprintf("writes %v", w)
	}
	return ""
}

// TestSQLOracleSeesWrites: the oracle FuzzCheckReadOnlySQL relies on
// reports each kind of write, and a second statement SQLite reads where the
// checker reads a literal, so a pass of the fuzzer means something.
func TestSQLOracleSeesWrites(t *testing.T) {
	o := newSQLOracle(t)
	for _, q := range []string{
		"INSERT INTO files (path) VALUES ('b')",
		"SELECT 1; DELETE FROM files",
		"SELECT 1; ; DELETE FROM files",
		"WITH x AS (SELECT 1) UPDATE symbols SET name = 'x'",
		"PRAGMA user_version = 3",
		"BEGIN",
		"SAVEPOINT s",
		"ATTACH ':memory:' AS y",
		"CREATE TEMP TABLE t (x)",
		"SELECT load_extension('x')",
		"SELECT $a(') ; DELETE FROM symbols; --'",
	} {
		if o.verdict(t, q) == "" {
			t.Errorf("the oracle saw nothing wrong in %q", q)
		}
	}
	for _, q := range []string{
		"SELECT * FROM symbols",
		"SELECT 1;;  -- x\n",
		"WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 3) SELECT x FROM c",
		"SELECT 1\x00; DELETE FROM symbols",
	} {
		if v := o.verdict(t, q); v != "" {
			t.Errorf("the oracle saw %s in %q", v, q)
		}
	}
}

// FuzzCheckReadOnlySQL is a differential test of checkReadOnlySQL against
// SQLite itself: every query the checker accepts is split into statements by
// SQLite's own tokenizer, and each is prepared on a connection whose
// authorizer reports what it asks to do. An accepted query SQLite reads as
// two statements, or one that asks to write, to change a setting, to attach a
// database or to open a transaction, is a hole in the checker, whatever
// query_only or the driver would have done with it.
func FuzzCheckReadOnlySQL(f *testing.F) {
	for _, q := range []string{
		"SELECT count(*) AS c FROM symbols",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SELECT replace(name, 'a', 'b') FROM symbols",
		"SELECT ';' AS s",
		"SELECT 'DROP TABLE symbols; PRAGMA x' AS s",
		"SELECT \"delete\" FROM (SELECT 1 AS \"delete\")",
		"SELECT [insert] FROM (SELECT 1 AS [insert])",
		"SELECT `update` FROM (SELECT 1 AS `update`)",
		"SELECT 1 -- ; DELETE FROM symbols\n",
		"SELECT 1 /* ; DELETE FROM symbols */",
		"SELECT x'00ff', X'AB' FROM files",
		"SELECT 1;;; ",
		"SELECT 1e5, 0x1F, .5, 1.",
		"WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 5) SELECT x FROM c",
		"SELECT * FROM symbols WHERE name = $n OR name = :n OR name = @n OR name = ?1",
		"SELECT 'it''s' , \"a\"\"b\" , `c``d`",
		"SELECT * FROM names",
		"SELECT 1 /* unterminated",
		"SELECT 1 --",
		"WITH x AS (SELECT 1) DELETE FROM symbols",
		"SELECT 1; DROP TABLE symbols",
		"SELECT * FROM pragma_table_info('symbols')",
	} {
		f.Add(q)
	}
	o := newSQLOracle(f)
	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > 4096 {
			t.Skip()
		}
		q := strings.TrimSpace(query)
		if q == "" || checkReadOnlySQL(q) != nil {
			return
		}
		if v := o.verdict(t, q); v != "" {
			t.Fatalf("checkReadOnlySQL accepted %q, in which SQLite reads %s", q, v)
		}
	})
}
