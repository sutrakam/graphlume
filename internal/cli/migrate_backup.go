package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/store"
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
		return nil //nolint:nilerr // an unknown free size lets the migration go ahead
	}
	return errNotEnoughDisk{op: "migrate the index (a safety copy plus the migration)", need: need, have: have}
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

// migrateOpened brings the index db, open at dbPath, to this build's schema,
// for every command that upgrades it on the way to something else
// (openWritable, init, setup). It does what `graphlume migrate` does: when
// migrations are pending on an index that already has a schema it takes the
// index lock (unless this process holds it), checks the disk has room, and
// copies the index to index.db.pre-v<N> first. The copies of earlier
// upgrades are removed once this one has succeeded.
//
// A command run after an upgrade of the binary used to migrate the index
// with no lock and no copy: a migration that rewrites a table ran beside an
// indexer or a watcher writing the same index, and one that failed part-way
// or lost data left nothing to go back to.
//
// A new, empty database has nothing to copy and no other writer, and is
// migrated as it is.
func migrateOpened(ctx stdctx.Context, db *store.DB, dbPath string) ([]int, error) {
	pending := func() (int, bool) {
		if dbPath == "" {
			return 0, false
		}
		before, err := store.SchemaVersion(ctx, db.DB)
		if err != nil || before <= 0 {
			return 0, false
		}
		latest, err := store.LatestVersion()
		return before, err == nil && before < latest
	}
	if _, ok := pending(); !ok {
		return store.Migrate(ctx, db.Writer(), time.Now().Unix)
	}
	if !lockfile.Held(filepath.Join(filepath.Dir(dbPath), "reindex.lock")) {
		unlock, err := lockIndex(ctx, dbPath)
		if err != nil {
			return nil, fmt.Errorf("upgrade the index schema: %w", err)
		}
		defer unlock()
	}
	// Read again under the lock: another run may have upgraded it while
	// this one waited.
	before, ok := pending()
	if !ok {
		return store.Migrate(ctx, db.Writer(), time.Now().Unix)
	}
	if err := checkMigrateSpace(dbPath); err != nil {
		return nil, err
	}
	keep, err := backupBeforeMigrate(ctx, db, dbPath, before)
	if err != nil {
		return nil, err
	}
	applied, err := store.Migrate(ctx, db.Writer(), time.Now().Unix)
	if err != nil {
		return nil, fmt.Errorf("%w (the index as it was is kept at %s)", err, keep)
	}
	pruneOldPreCopies(dbPath, keep)
	return applied, nil
}
