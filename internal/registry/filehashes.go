package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// FileHashes is one file's hash per fact family (migration file_hashes).
// "" means not computed, which every comparison treats as changed.
type FileHashes struct {
	Summary, Events, Routes, ClientCalls, Tables, Config, Infra string
}

// WithFileHashes writes the file's hashes in the same transaction as its rows.
func WithFileHashes(h FileHashes) ReplaceOption {
	return func(o *replaceOpts) { o.hashes, o.hasHashes = h, true }
}

const upsertFileHashesSQL = `
	INSERT INTO file_hashes (file_id, index_run_id, summary, events, routes, client_calls, tables, config, infra)
	VALUES (?,?,?,?,?,?,?,?,?)
	ON CONFLICT (file_id) DO UPDATE SET
	    summary = excluded.summary, events = excluded.events, routes = excluded.routes,
	    client_calls = excluded.client_calls, tables = excluded.tables, config = excluded.config,
	    infra = excluded.infra`

func writeFileHashes(ctx context.Context, x execer, runID, fileID int64, h FileHashes) error {
	if _, err := x.ExecContext(ctx, upsertFileHashesSQL, fileID, runID,
		h.Summary, h.Events, h.Routes, h.ClientCalls, h.Tables, h.Config, h.Infra); err != nil {
		return fmt.Errorf("write file hashes: %w", err)
	}
	return nil
}

// SetFileHashes records a file's hashes on the full-index write path.
func (w *Writer) SetFileHashes(ctx context.Context, fileID int64, h FileHashes) error {
	if w.failed != nil {
		return w.failed
	}
	if err := w.ensureTx(ctx); err != nil {
		return err
	}
	if err := writeFileHashes(ctx, w.tx, w.runID, fileID, h); err != nil {
		return w.fail(err)
	}
	return nil
}

// StoredFileHashes reads one file's hashes; ok is false when the file or its
// row is missing.
func (r *Registry) StoredFileHashes(ctx context.Context, runID int64, path string) (FileHashes, bool, error) {
	var h FileHashes
	err := r.db.QueryRowContext(ctx, `
		SELECT h.summary, h.events, h.routes, h.client_calls, h.tables, h.config, h.infra
		  FROM file_hashes h JOIN files f ON f.id = h.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path).
		Scan(&h.Summary, &h.Events, &h.Routes, &h.ClientCalls, &h.Tables, &h.Config, &h.Infra)
	if errors.Is(err, sql.ErrNoRows) {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("registry: file hashes of %s: %w", path, err)
	}
	return h, true, nil
}

// StoredFamilies reports whether the run's rows for path hold a table or a use
// of one, and a configuration key or a read of one.
func (r *Registry) StoredFamilies(ctx context.Context, runID int64, path string) (tables, config bool, err error) {
	err = r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM table_accesses WHERE file_id = f.id)
		       OR EXISTS (SELECT 1 FROM symbols WHERE file_id = f.id AND kind = ?),
		       EXISTS (SELECT 1 FROM config_usages WHERE file_id = f.id)
		       OR EXISTS (SELECT 1 FROM symbols WHERE file_id = f.id AND kind = ?)
		  FROM files f WHERE f.index_run_id = ? AND f.path = ?`,
		string(model.KindTable), string(model.KindConfiguration), runID, path).Scan(&tables, &config)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("registry: tables and configuration of %s: %w", path, err)
	}
	return tables, config, nil
}
