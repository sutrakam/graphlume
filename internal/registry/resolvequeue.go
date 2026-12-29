package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ResolveOwed is what a pass deferred until its queue is empty: the run-wide
// passes that would otherwise run once per step.
type ResolveOwed struct {
	GoTypes  bool // the Go type check
	Binders  bool // route mounts, handlers, client calls, deployment units, event merge
	GoMounts bool // the Go router mounts, when a Go file or go.mod changed
	// RouteMounts is the languages whose router mounts run, when a route of
	// theirs changed.
	RouteMounts RouteLangs
}

// RouteLangs is a set of the languages whose routes are mounted from files of
// that language alone. The database stores it as a number, so a value keeps
// its meaning.
type RouteLangs uint16

// RouteLangsAll is every language: 1, which is what a build that recorded
// only whether mounts were owed wrote.
const RouteLangsAll RouteLangs = 1

// The languages. Java and Kotlin are one: each reads the other's constants.
const (
	RoutePython RouteLangs = 2 << iota
	RouteJS
	RouteCSharp
	RoutePHP
	RouteRust
	RouteJVM
	RouteSwift
)

// Has reports whether l takes in lang.
func (l RouteLangs) Has(lang RouteLangs) bool { return l&(lang|RouteLangsAll) != 0 }

// Any reports whether anything is owed.
func (o ResolveOwed) Any() bool { return o.GoTypes || o.Binders || o.GoMounts || o.RouteMounts != 0 }

// Or is what either owes.
func (o ResolveOwed) Or(p ResolveOwed) ResolveOwed {
	return ResolveOwed{
		GoTypes: o.GoTypes || p.GoTypes, Binders: o.Binders || p.Binders,
		GoMounts: o.GoMounts || p.GoMounts, RouteMounts: o.RouteMounts | p.RouteMounts,
	}
}

// QueuedChange is a file replaced in place whose re-resolution has not run.
type QueuedChange struct {
	Path        string
	NamesBefore []string // what the file defined before it was replaced
}

// ResolveQueue is the files a step selected and did not reach, oldest first,
// and what the run owes.
func (r *Registry) ResolveQueue(ctx context.Context, runID int64) ([]string, ResolveOwed, error) {
	paths, err := r.strings(ctx, `
		SELECT path FROM resolve_queue
		 WHERE index_run_id = ? AND reason = 'selected'
		 ORDER BY enqueued_unix, path`, runID)
	if err != nil {
		return nil, ResolveOwed{}, fmt.Errorf("registry: resolve queue: %w", err)
	}
	owed, err := readOwed(ctx, r.db, runID)
	return paths, owed, err
}

// QueuedChanges is the files replaced in place whose re-resolution has not
// run yet, by path.
func (r *Registry) QueuedChanges(ctx context.Context, runID int64) ([]QueuedChange, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT path, names FROM resolve_queue
		 WHERE index_run_id = ? AND reason = 'changed' ORDER BY path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: queued changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []QueuedChange
	for rows.Next() {
		var c QueuedChange
		var names string
		if err := rows.Scan(&c.Path, &names); err != nil {
			return nil, fmt.Errorf("registry: queued changes: %w", err)
		}
		for _, n := range strings.Split(names, "\n") {
			if n = strings.TrimSpace(n); n != "" {
				c.NamesBefore = append(c.NamesBefore, n)
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveQueueStats counts the queue for status.
func (r *Registry) ResolveQueueStats(ctx context.Context, runID int64) (selected, changed int, owed ResolveOwed, err error) {
	if err = r.db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM resolve_queue WHERE index_run_id = ? AND reason = 'selected'),
		       (SELECT count(*) FROM resolve_queue WHERE index_run_id = ? AND reason = 'changed')`,
		runID, runID).Scan(&selected, &changed); err != nil {
		return 0, 0, owed, fmt.Errorf("registry: resolve queue stats: %w", err)
	}
	owed, err = readOwed(ctx, r.db, runID)
	return selected, changed, owed, err
}

// ReplaceResolveQueue makes paths the run's selected queue and owed what it
// owes. A path already queued keeps its enqueue time, so it stays ahead of
// newer ones.
func (r *Registry) ReplaceResolveQueue(ctx context.Context, runID int64, paths []string, owed ResolveOwed) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: replace resolve queue: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := writeQueueTx(ctx, tx, runID, paths, owed, nil, r.now()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: replace resolve queue: commit: %w", err)
	}
	return nil
}

// ResetAndQueue resets the references of the files in reset (as
// ResetFileResolutions does), makes queue the run's selected queue, records
// owed, and removes the changed rows of the paths in consumed, all in one
// transaction. The debt a step leaves and the resets that start the step are
// committed together, so stopping anywhere loses nothing.
func (r *Registry) ResetAndQueue(
	ctx context.Context, runID int64, reset []int64, queue []string, owed ResolveOwed, consumed []string,
) (refs, edges int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// The first statement writes, so the transaction holds the write lock
	// before it reads; see ReplaceFile.
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: %w", err)
	}
	refs, edges, err = resetFilesTx(ctx, tx, runID, reset)
	if err != nil {
		return 0, 0, err
	}
	if err := writeQueueTx(ctx, tx, runID, queue, owed, consumed, r.now()); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: commit: %w", err)
	}
	return refs, edges, nil
}

// writeQueueTx replaces the selected queue, removes the consumed changed rows
// and writes owed.
func writeQueueTx(ctx context.Context, tx *sql.Tx, runID int64, paths []string, owed ResolveOwed, consumed []string, now int64) error {
	want := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		want[p] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT path FROM resolve_queue WHERE index_run_id = ? AND reason = 'selected'`, runID)
	if err != nil {
		return fmt.Errorf("registry: read resolve queue: %w", err)
	}
	have := map[string]struct{}{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: read resolve queue: %w", err)
		}
		have[p] = struct{}{}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	del, err := tx.PrepareContext(ctx, `DELETE FROM resolve_queue WHERE index_run_id = ? AND reason = ? AND path = ?`)
	if err != nil {
		return fmt.Errorf("registry: resolve queue: %w", err)
	}
	defer func() { _ = del.Close() }()
	for p := range have {
		if _, keep := want[p]; !keep {
			if _, err := del.ExecContext(ctx, runID, "selected", p); err != nil {
				return fmt.Errorf("registry: resolve queue: delete: %w", err)
			}
		}
	}
	for _, p := range consumed {
		if _, err := del.ExecContext(ctx, runID, "changed", p); err != nil {
			return fmt.Errorf("registry: resolve queue: consume: %w", err)
		}
	}
	ins, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix)
		VALUES (?, ?, 'selected', '', ?)`)
	if err != nil {
		return fmt.Errorf("registry: resolve queue: %w", err)
	}
	defer func() { _ = ins.Close() }()
	sorted := make([]string, 0, len(want))
	for p := range want {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		if _, err := ins.ExecContext(ctx, runID, p, now); err != nil {
			return fmt.Errorf("registry: resolve queue: insert: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM resolve_owed WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: resolve owed: %w", err)
	}
	if owed.Any() {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts)
			VALUES (?, ?, ?, ?, ?)`, runID, boolToInt(owed.GoTypes), boolToInt(owed.Binders),
			boolToInt(owed.GoMounts), int(owed.RouteMounts)); err != nil {
			return fmt.Errorf("registry: resolve owed: %w", err)
		}
	}
	return nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readOwed(ctx context.Context, q queryRower, runID int64) (ResolveOwed, error) {
	var g, b, gm int
	var rm RouteLangs
	err := q.QueryRowContext(ctx, `
		SELECT go_types, binders, go_mounts, route_mounts FROM resolve_owed WHERE index_run_id = ?`, runID).
		Scan(&g, &b, &gm, &rm)
	if errors.Is(err, sql.ErrNoRows) {
		return ResolveOwed{}, nil
	}
	if err != nil {
		return ResolveOwed{}, fmt.Errorf("registry: resolve owed: %w", err)
	}
	return ResolveOwed{GoTypes: g == 1, Binders: b == 1, GoMounts: gm == 1, RouteMounts: rm}, nil
}

// RestampAndQueueAll records that version now produces the run and queues
// every file for re-resolution under it, in one transaction: the stamp says
// which resolver the run answers to, and the queue says it has not finished
// binding under that resolver yet. Run-wide passes are owed too.
func (r *Registry) RestampAndQueueAll(ctx context.Context, runID int64, version string) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: restamp: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`UPDATE index_runs SET producer_version = ?, mutation_seq = mutation_seq + 1 WHERE id = ?`, version, runID); err != nil {
		return fmt.Errorf("registry: restamp: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix)
		SELECT ?, path, 'selected', '', ? FROM files WHERE index_run_id = ?`, runID, r.now(), runID); err != nil {
		return fmt.Errorf("registry: restamp: queue: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts) VALUES (?, 1, 1, 1, 1)
		ON CONFLICT(index_run_id) DO UPDATE SET go_types = 1, binders = 1, go_mounts = 1, route_mounts = 1`, runID); err != nil {
		return fmt.Errorf("registry: restamp: owed: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: restamp: commit: %w", err)
	}
	return nil
}
