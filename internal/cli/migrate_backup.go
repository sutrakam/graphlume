package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// preMigrateSuffix names the copy migrate keeps of the index as it was at
// schema version N: index.db.pre-vN.
const preMigrateSuffix = ".pre-v"

func preMigratePath(dbPath string, version int) string {
	return dbPath + preMigrateSuffix + strconv.Itoa(version)
}

// migrateSpaceNeeded is what a migration with a safety copy asks of the
// disk: the copy plus room for the migration's own writes, each about the
// size of the index and its write-ahead log, so twice that.
func migrateSpaceNeeded(dbPath string) uint64 {
	return 2 * compactSpaceNeeded(dbPath)
}

// checkMigrateSpace refuses, before anything is touched, a migration the
// disk cannot hold. An unknown free size lets the migration go ahead.
func checkMigrateSpace(dbPath string) error {
	need := migrateSpaceNeeded(dbPath)
	have, err := freeDiskBytes(filepath.Dir(dbPath))
	if err != nil || have >= need {
		return nil
	}
	return fmt.Errorf("not enough free disk space to migrate the index: it needs about %s (a safety copy plus the migration) and %s is free; the index was not touched",
		humanBytes(int64(need)), humanBytes(int64(have))) //nolint:gosec // sizes fit in int64
}

// backupBeforeMigrate copies the index, as it is at version, to
// index.db.pre-v<version>. The copy is made by SQLite (VACUUM INTO), never by
// opening the file with the os package: closing such a descriptor would drop
// this process's locks on the index. VACUUM INTO reads one consistent
// snapshot, write-ahead log included, so the copy stands alone. It returns
// the copy's path.
func backupBeforeMigrate(ctx stdctx.Context, db *store.DB, dbPath string, version int) (string, error) {
	dst := preMigratePath(dbPath, version)
	// A temporary file renamed into place: a copy that exists is whole.
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".index.db.pre-migrate-*")
	if err != nil {
		return "", fmt.Errorf("copy the index before migrating: %w", err)
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	// VACUUM INTO refuses a target that already exists and is not empty;
	// the name is reserved, the file itself is written by SQLite.
	_ = os.Remove(tmpName)
	defer func() {
		_ = os.Remove(tmpName)
		_ = os.Remove(tmpName + "-wal")
		_ = os.Remove(tmpName + "-shm")
	}()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, tmpName); err != nil {
		return "", fmt.Errorf("copy the index before migrating: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return "", fmt.Errorf("keep the index copy: %w", err)
	}
	return dst, nil
}

// pruneOldPreCopies removes the pre-migration copies of earlier runs, except
// keep (empty keeps none): a copy lives until the next successful run.
func pruneOldPreCopies(dbPath, keep string) {
	matches, _ := filepath.Glob(dbPath + preMigrateSuffix + "*")
	for _, m := range matches {
		if m == keep {
			continue
		}
		_ = os.Remove(m)
	}
}
