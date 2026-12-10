package store

import (
	"context"
	"errors"
	"fmt"
	"os"
)

// StagingSuffix names the file a new generation of an index is built in,
// beside the index it will replace: <db>.staging.
const StagingSuffix = ".staging"

// StagingPath returns where a new generation of the index at dbPath is built.
func StagingPath(dbPath string) string { return dbPath + StagingSuffix }

// PrepareStaging clears what an earlier, unfinished staging build left beside
// dbPath (the file and its -wal, -shm and -journal) and returns the staging
// path for the caller to build the new generation in. The live index is not
// touched, so readers keep answering from it for the whole build.
func PrepareStaging(dbPath string) (string, error) {
	staging := StagingPath(dbPath)
	for _, p := range []string{staging, staging + "-wal", staging + "-shm", staging + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("clear the staging index: %w", err)
		}
	}
	return staging, nil
}

// CopyToStaging writes a consistent copy of db into its staging path (after
// PrepareStaging clears what an earlier build left there) and returns that
// path. An incremental update then runs on the copy and [SwapStaging] puts
// it in place, so readers of db never see a half-applied update. The copy is
// taken with VACUUM INTO, which reads one snapshot of db.
func CopyToStaging(ctx context.Context, db *DB) (string, error) {
	staging, err := PrepareStaging(db.Path())
	if err != nil {
		return "", err
	}
	if _, err := db.Writer().ExecContext(ctx, `VACUUM INTO ?`, staging); err != nil {
		_ = os.Remove(staging)
		return "", fmt.Errorf("copy the index to staging: %w", err)
	}
	return staging, nil
}

// SwapStaging renames the finished staging build into place as the index at
// dbPath. The builder must have closed the staging database first, so all of
// it is in the one file; a staging -wal that still holds pages is refused.
//
// The rename is atomic: a reader opening dbPath gets either the old file or
// the new one, never a mix. Handles already open on the old file keep reading
// it until they close (see [Generation] for how a holder notices the swap).
// The old file's -wal and -shm are unlinked first so the new file is never
// paired with the old log; open handles keep their own descriptors to them,
// and SQLite does not checkpoint into, or delete the log of, a database that
// has been moved from under it.
func SwapStaging(dbPath string) error {
	staging := StagingPath(dbPath)
	if _, err := os.Stat(staging); err != nil { //nolint:gosec // the index's own staging path
		return fmt.Errorf("no staging index to swap in: %w", err)
	}
	if fi, err := os.Stat(staging + "-wal"); err == nil && fi.Size() > 0 { //nolint:gosec // the staging index's own log
		return fmt.Errorf("the staging index is still open or was not checkpointed (%s holds pages)", staging+"-wal")
	}
	_ = os.Remove(staging + "-wal")
	_ = os.Remove(staging + "-shm")
	for _, p := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("set the old index's log aside: %w", err)
		}
	}
	if err := os.Rename(staging, dbPath); err != nil {
		return fmt.Errorf("swap in the staging index: %w", err)
	}
	return nil
}

// Generation identifies one file at an index path, so a holder of an open
// index can tell when [SwapStaging] (or any rebuild) put a new file there.
type Generation struct {
	path string
	file os.FileInfo
}

// CurrentGeneration returns the generation of the file now at dbPath. When
// nothing is there it is a generation that never reports a replacement.
func CurrentGeneration(dbPath string) Generation {
	fi, err := os.Stat(dbPath) //nolint:gosec // the index's own path
	if err != nil {
		return Generation{path: dbPath}
	}
	return Generation{path: dbPath, file: fi}
}

// Replaced reports whether the path now names a different file than this
// generation's, or none.
func (g Generation) Replaced() bool {
	if g.file == nil {
		return false
	}
	now, err := os.Stat(g.path)
	return err != nil || !os.SameFile(g.file, now)
}
