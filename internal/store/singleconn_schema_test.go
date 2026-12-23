package store

import (
	"context"
	"path/filepath"
	"testing"
)

// deps.db and workspace.db are opened on one connection, as hooks.db is:
// their users read and write one statement at a time, so the separate writer,
// the reader pool and the WAL guard bought nothing. The one connection still
// writes in IMMEDIATE transactions and holds the per-connection pragmas.
func TestDepsAndWorkspaceDBsOpenOnOneConnection(t *testing.T) {
	ctx := context.Background()
	for name, open := range map[string]func(context.Context, string) (*DB, error){
		"deps":      InitDepsDB,
		"workspace": InitWorkspaceDB,
	} {
		t.Run(name, func(t *testing.T) {
			db, err := open(ctx, filepath.Join(t.TempDir(), name+".db"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if db.SeparateWriter() {
				t.Error("opened with a separate writer pool")
			}
			if n := db.Stats().MaxOpenConnections; n != 1 {
				t.Errorf("MaxOpenConnections = %d, want 1", n)
			}
			if db.guard != nil {
				t.Error("a WAL guard was started")
			}
			var fk int
			if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
				t.Errorf("foreign_keys = %d, %v; want 1", fk, err)
			}
			tx, err := db.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `CREATE TABLE t_probe (x INTEGER)`); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		})
	}
	ro, err := func() (*DB, error) {
		path := filepath.Join(t.TempDir(), "deps.db")
		db, err := InitDepsDB(ctx, path)
		if err != nil {
			return nil, err
		}
		_ = db.Close()
		return OpenDepsDBReadOnly(ctx, path)
	}()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	if n := ro.Stats().MaxOpenConnections; n != 1 {
		t.Errorf("read-only deps.db: MaxOpenConnections = %d, want 1", n)
	}
}
