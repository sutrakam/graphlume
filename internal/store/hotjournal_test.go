package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// deadTransaction returns a database file as a process killed inside a
// transaction leaves it: one committed row, part of an uncommitted change
// already in the file, and the rollback journal that undoes it.
func deadTransaction(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "index.db")
	db, err := sql.Open("sqlite", "file:"+src+"?_pragma=journal_mode(DELETE)&_pragma=cache_size(2)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE t (n INTEGER, pad BLOB)`,
		`INSERT INTO t VALUES (1, zeroblob(200000))`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE t SET n = 2, pad = randomblob(200000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (3, randomblob(400000))`); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "index.db")
	for _, suffix := range []string{"", "-journal"} {
		b, err := os.ReadFile(src + suffix) //nolint:gosec // this test's own files
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst+suffix, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

// An index whose writer was killed outside WAL mode opens for reading, and
// holds what was committed and nothing else.
func TestReadOnlyOpenAfterAKilledRollbackTransaction(t *testing.T) {
	ctx := context.Background()
	path := deadTransaction(t)
	ro, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = ro.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n)
	_ = ro.Close()
	if !needsRollback(err) {
		t.Fatalf("the file does not need a rollback, so this test shows nothing: %v", err)
	}

	db, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		t.Fatalf("read-only open after the kill: %v", err)
	}
	defer func() { _ = db.Close() }()
	var rows, sum int
	if err := db.QueryRowContext(ctx, `SELECT count(*), sum(n) FROM t`).Scan(&rows, &sum); err != nil || rows != 1 || sum != 1 {
		t.Errorf("rows %d, sum %d, %v; want the one committed row", rows, sum, err)
	}
	var verdict string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&verdict); err != nil || verdict != "ok" {
		t.Errorf("quick_check: %q, %v", verdict, err)
	}
}

// nameSuperJournal makes the journal of the database at path name victim as
// its super-journal, in SQLite's format.
func nameSuperJournal(t *testing.T, path, victim string) {
	t.Helper()
	var sum uint32
	for _, c := range []byte(victim) {
		sum += uint32(c)
	}
	b := binary.BigEndian.AppendUint32(nil, 0x40000000/4096+1)
	b = append(b, victim...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(victim))) //nolint:gosec // a short path
	b = binary.BigEndian.AppendUint32(b, sum)
	b = append(b, journalMagic...)
	f, err := os.OpenFile(path+"-journal", os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // this test's own file
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// A repository can commit an index with a journal that names another file, and
// playing it back deletes that file. No open of ours plays it back.
func TestOpenRefusesAJournalThatNamesAnotherFile(t *testing.T) {
	ctx := context.Background()
	victimOf := func(path string) string {
		// SQLite deletes a file only with this form of name and when it lists
		// the journal, by the path SQLite resolves it to.
		victim := filepath.Join(t.TempDir(), "notes-mj0123459AB")
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(victim, []byte(real+"-journal"), 0o600); err != nil {
			t.Fatal(err)
		}
		nameSuperJournal(t, path, victim)
		return victim
	}

	// SQLite alone does delete it, or the cases below would show nothing.
	path := deadTransaction(t)
	victim := victimOf(path)
	raw, err := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = raw.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n)
	_ = raw.Close()
	if _, serr := os.Stat(victim); !errors.Is(serr, os.ErrNotExist) && runtime.GOOS != "windows" {
		t.Fatalf("SQLite left the named file (query: %v), so this test shows nothing", err)
	}

	for name, opts := range map[string]Options{
		"read-only":         {ReadOnly: true},
		"fast read-only":    {FastReadOnly: true},
		"writable":          {},
		"single connection": {SingleConn: true},
	} {
		t.Run(name, func(t *testing.T) {
			opts.Path = deadTransaction(t)
			victim := victimOf(opts.Path)
			db, err := Open(ctx, opts)
			if err == nil {
				_ = db.Close()
				t.Error("the index opened")
			}
			if _, serr := os.Stat(victim); serr != nil {
				t.Errorf("the file the journal names: %v", serr)
			}
		})
	}
}

// A journal that is a link is refused like the index's other files.
func TestOpenRefusesALinkedJournal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	path := deadTransaction(t)
	real := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(path+"-journal", real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path+"-journal"); err != nil {
		t.Fatal(err)
	}
	var linked *ErrLinkedIndexPath
	db, err := Open(context.Background(), Options{Path: path, ReadOnly: true})
	if err == nil {
		_ = db.Close()
	}
	if !errors.As(err, &linked) {
		t.Errorf("a linked journal: %v", err)
	}
}
