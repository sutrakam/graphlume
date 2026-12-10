// Package writer plants writes on a store's reader pool for the writer rule.
// The cases are the ones the line-based guard internal/registry once kept
// listed.
package writer

import (
	"context"
	"database/sql"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

type registry struct{ db *store.DB }

type wrapper struct{ reg *registry }

func planted(ctx context.Context, r *registry, w *wrapper, q string) {
	_, _ = r.db.BeginTx(ctx, nil)                                                  // want
	_, _ = r.db.BeginTx(ctx, &sql.TxOptions{})                                     // want
	_, _ = r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})     // want
	_, _ = r.db.Begin()                                                            // want
	_, _ = r.db.DB.BeginTx(ctx, nil)                                               // want
	_, _ = w.reg.db.BeginTx(ctx, nil)                                              // want
	_, _ = r.db.ExecContext(ctx, `UPDATE edges SET confidence = ?`, "high")        // want
	_, _ = r.db.Exec("DELETE FROM symbols")                                        // want
	_, _ = r.db.DB.ExecContext(ctx, q)                                             // want
	_, _ = r.db.ExecContext(ctx, "/* note */\n  CREATE INDEX i ON edges (src_id)") // want
	db := r.db
	_, _ = db.ExecContext(ctx, `INSERT INTO files (path) VALUES (?)`, "a.go")        // want
	_, _ = r.db.Writer().ExecContext(ctx, `UPDATE edges SET confidence = ?`, "high") // want
	_, _ = r.db.Writer().BeginTx(ctx, nil)                                           // want
	_ = r.db.Writer().QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)        // want
}

func clean(ctx context.Context, r *registry) {
	_, _ = r.db.BeginWrite(ctx)
	_, _ = r.db.ExecWrite(ctx, `UPDATE edges SET confidence = ?`, "high")
	_, _ = r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	_, _ = r.db.QueryContext(ctx, `SELECT 1`)
	_, _ = r.db.ExecContext(ctx, `PRAGMA busy_timeout = 100`)
	var writer *sql.DB = r.db.Writer()
	_, _ = writer.ExecContext(ctx, `DELETE FROM symbols`)
}
