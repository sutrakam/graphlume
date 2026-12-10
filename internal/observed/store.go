package observed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// DBPath is where observed calls live, beside the index.
func DBPath(indexPath string) string {
	return filepath.Join(filepath.Dir(indexPath), "observed.db")
}

// Save replaces the rows of src with calls. A second import of the same kind
// of profile supersedes the first: two runs of one program are not summed,
// because a hot path from last month's run is not evidence about today's.
func Save(ctx context.Context, path string, src Source, calls []Call) error {
	db, err := store.InitObservedDB(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM observed_calls WHERE source = ?`, string(src)); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, c := range calls {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO observed_calls (source, caller_name, caller_file, callee_name, callee_file, calls, weight, imported_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			string(src), c.CallerName, c.CallerFile, c.CalleeName, c.CalleeFile, c.Calls, c.Weight, now); err != nil {
			return fmt.Errorf("save observed call: %w", err)
		}
	}
	return tx.Commit()
}

// Load reads every saved call, hottest first. A missing observed.db is no
// calls, not an error: most repositories never import a profile.
func Load(ctx context.Context, path string) ([]Call, error) {
	db, err := store.OpenObservedDBReadOnly(ctx, path)
	if err != nil {
		if isMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx,
		`SELECT caller_name, caller_file, callee_name, callee_file, calls, weight
		 FROM observed_calls ORDER BY weight DESC, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Call
	for rows.Next() {
		var c Call
		if err := rows.Scan(&c.CallerName, &c.CallerFile, &c.CalleeName, &c.CalleeFile, &c.Calls, &c.Weight); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func isMissing(err error) bool { return errors.Is(err, os.ErrNotExist) }
