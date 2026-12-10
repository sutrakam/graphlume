package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// PendingChange is a file an incremental pass found changed and has not applied to the run yet.
type PendingChange struct {
	Path string
	Kind string // added, modified or deleted
}

// SetPendingChanges replaces the run's pending set with changes.
func (r *Registry) SetPendingChanges(ctx context.Context, runID int64, changes []PendingChange) error {
	if len(changes) == 0 {
		n, err := r.PendingChangeCount(ctx, runID)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: set pending changes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	st := newTxStmts(tx)
	if _, err := st.exec(ctx, `DELETE FROM pending_changes WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: set pending changes: %w", err)
	}
	for _, c := range changes {
		if _, err := st.exec(ctx, `
			INSERT INTO pending_changes (index_run_id, path, kind) VALUES (?, ?, ?)
			ON CONFLICT (index_run_id, path) DO UPDATE SET kind = excluded.kind`,
			runID, c.Path, c.Kind); err != nil {
			return fmt.Errorf("registry: set pending changes: %w", err)
		}
	}
	return tx.Commit()
}

// DropPendingChanges removes paths from the run's pending set.
func (r *Registry) DropPendingChanges(ctx context.Context, runID int64, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: drop pending changes: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	st := newTxStmts(tx)
	for _, p := range paths {
		if _, err := st.exec(ctx, `DELETE FROM pending_changes WHERE index_run_id = ? AND path = ?`, runID, p); err != nil {
			return fmt.Errorf("registry: drop pending changes: %w", err)
		}
	}
	return tx.Commit()
}

// PendingChanges returns the run's pending set sorted by path.
func (r *Registry) PendingChanges(ctx context.Context, runID int64) ([]PendingChange, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT path, kind FROM pending_changes WHERE index_run_id = ? ORDER BY path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: pending changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PendingChange
	for rows.Next() {
		var c PendingChange
		if err := rows.Scan(&c.Path, &c.Kind); err != nil {
			return nil, fmt.Errorf("registry: pending changes: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: pending changes: %w", err)
	}
	return out, nil
}

// PendingChangeCount returns how many files the run has not applied yet.
func (r *Registry) PendingChangeCount(ctx context.Context, runID int64) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pending_changes WHERE index_run_id = ?`, runID).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: pending change count: %w", err)
	}
	return n, nil
}

// PendingAmong returns which of paths are pending in the run, sorted.
func (r *Registry) PendingAmong(ctx context.Context, runID int64, paths []string) ([]string, error) {
	var out []string
	for start := 0; start < len(paths); start += 500 {
		chunk := paths[start:min(start+500, len(paths))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, p := range chunk {
			args = append(args, p)
		}
		got, err := r.strings(ctx,
			"SELECT path FROM pending_changes WHERE index_run_id = ? AND path IN (?"+strings.Repeat(",?", len(chunk)-1)+")", args...)
		if err != nil {
			return nil, fmt.Errorf("registry: pending among: %w", err)
		}
		out = append(out, got...)
	}
	sort.Strings(out)
	return out, nil
}

// FileStamp is a file's language and content hash as the run holds them.
type FileStamp struct {
	Language    string
	ContentHash string
}

// FileStampsAmong reads the language and content hash of the run's files named
// in paths; a path the run does not have is absent from the result.
func (r *Registry) FileStampsAmong(ctx context.Context, runID int64, paths []string) (map[string]FileStamp, error) {
	out := make(map[string]FileStamp, len(paths))
	for start := 0; start < len(paths); start += 500 {
		chunk := paths[start:min(start+500, len(paths))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, p := range chunk {
			args = append(args, p)
		}
		rows, err := r.db.QueryContext(ctx,
			"SELECT path, language, content_hash FROM files WHERE index_run_id = ? AND path IN (?"+strings.Repeat(",?", len(chunk)-1)+")", args...)
		if err != nil {
			return nil, fmt.Errorf("registry: file stamps: %w", err)
		}
		for rows.Next() {
			var p string
			var st FileStamp
			if err := rows.Scan(&p, &st.Language, &st.ContentHash); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: file stamps: %w", err)
			}
			out[p] = st
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("registry: file stamps: %w", err)
		}
	}
	return out, nil
}
