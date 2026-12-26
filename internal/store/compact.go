package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Automatic compaction.
//
// An index is rewritten in place: a full index publishes a new revision and
// deletes the previous one, an incremental update replaces the rows of the
// files that changed, and resolve rewrites references and edges. SQLite keeps
// the pages those deletes free inside the file, for later writes to reuse, so
// without help the file only ever grows. A database this build creates uses
// auto_vacuum=INCREMENTAL (newDatabasePragma), which lets the free pages be
// moved to the end of the file and cut off a chunk at a time, while readers
// keep reading.
//
// Compact is called after each index run and resolve, and does nothing
// unless the free space is worth a write of its own: at least
// CompactMinFreeBytes AND at least CompactMinFreeFraction of the file. Below
// that the pages are cheaper to leave for the next write to reuse. A reclaim
// that ran out of time is marked in the file (reclaimUnfinished) and carried on
// by the next Compact, though what is left may by then be below those limits:
// a delete of a third of an index otherwise left most of a fifth of it empty
// for good.

const (
	// CompactMinFreeBytes is the least free space Compact reclaims.
	CompactMinFreeBytes int64 = 64 << 20

	// CompactMinFreeFraction is the least share of the file that must be
	// free before Compact reclaims it.
	CompactMinFreeFraction = 0.20

	// compactChunkPages is how many pages one incremental_vacuum statement
	// frees. Each statement is its own short write transaction, so a reader
	// or a waiting writer is never held behind the whole reclaim.
	compactChunkPages = 2048

	// compactBudget bounds the time one Compact spends freeing pages. What
	// is left over stays free and is reclaimed by later runs, so a watch
	// session is never held up for long by a large reclaim.
	compactBudget = 3 * time.Second

	// reclaimUnfinished is the database's user_version, which nothing else
	// here uses, while a reclaim that ran out of time has pages left to free.
	reclaimUnfinished = 1

	// compactResumeBytes is the least free space such a reclaim is carried on
	// for; less is what any index in use has.
	compactResumeBytes = compactChunkPages * 4096
)

// Auto-vacuum modes as `PRAGMA auto_vacuum` reports them.
const (
	AutoVacuumNone        = "none"
	AutoVacuumFull        = "full"
	AutoVacuumIncremental = "incremental"
)

// FreeSpace describes the pages of an index database that hold nothing.
type FreeSpace struct {
	// AutoVacuum is the database's mode: none, full or incremental.
	AutoVacuum string `json:"auto_vacuum"`
	PageSize   int64  `json:"page_size"`
	PageCount  int64  `json:"page_count"`
	FreePages  int64  `json:"free_pages"`
}

// FreeBytes is the space the free pages occupy.
func (f FreeSpace) FreeBytes() int64 { return f.FreePages * f.PageSize }

// FileBytes is the size of the database itself, without its -wal file.
func (f FreeSpace) FileBytes() int64 { return f.PageCount * f.PageSize }

// Reclaimable reports whether Compact can return free pages to the file
// system: the database was created with auto_vacuum=INCREMENTAL.
func (f FreeSpace) Reclaimable() bool { return f.AutoVacuum == AutoVacuumIncremental }

// WorthReclaiming reports whether the free space passes both thresholds.
func (f FreeSpace) WorthReclaiming() bool {
	return f.worth(CompactMinFreeBytes, CompactMinFreeFraction)
}

func (f FreeSpace) worth(minBytes int64, minFraction float64) bool {
	if f.FreeBytes() < minBytes || f.PageCount == 0 {
		return false
	}
	return float64(f.FreePages) >= minFraction*float64(f.PageCount)
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ReadFreeSpace reads the auto-vacuum mode and the page counts. It only
// reads, so it works on a read-only open.
func ReadFreeSpace(ctx context.Context, q rowQueryer) (FreeSpace, error) {
	var f FreeSpace
	var mode int
	for _, p := range []struct {
		pragma string
		dst    any
	}{
		{"PRAGMA auto_vacuum", &mode},
		{"PRAGMA page_size", &f.PageSize},
		{"PRAGMA page_count", &f.PageCount},
		{"PRAGMA freelist_count", &f.FreePages},
	} {
		if err := q.QueryRowContext(ctx, p.pragma).Scan(p.dst); err != nil {
			return FreeSpace{}, fmt.Errorf("%s: %w", p.pragma, err)
		}
	}
	switch mode {
	case 1:
		f.AutoVacuum = AutoVacuumFull
	case 2:
		f.AutoVacuum = AutoVacuumIncremental
	default:
		f.AutoVacuum = AutoVacuumNone
	}
	return f, nil
}

// CompactResult says what one Compact did.
type CompactResult struct {
	// ReclaimedBytes is the space returned to the file system; zero when
	// Compact found nothing worth reclaiming.
	ReclaimedBytes int64
	// Checkpoint is the write-ahead log checkpoint that followed: "truncate",
	// "passive", or "" when none ran.
	Checkpoint string
}

// Compact returns the index's free pages to the file system when they are
// worth it (see WorthReclaiming), then checkpoints the write-ahead log so the
// -wal file does not keep the size the main file gave up.
//
// It does nothing, and returns no error, for a database without
// auto_vacuum=INCREMENTAL (one created by hand, or by another tool) and for
// an in-memory database.
//
// The caller must hold the index's write lock, as every writer does: Compact
// writes. Readers are never blocked: each chunk is a short write on the writer
// connection under WAL, and the checkpoint waits at most
// checkpointTruncateWait for a reader (see checkpointWAL).
func Compact(ctx context.Context, db *DB) (CompactResult, error) {
	return compact(ctx, db, CompactMinFreeBytes, CompactMinFreeFraction, compactBudget)
}

// budget bounds the time spent freeing pages (compactBudget outside tests).
func compact(ctx context.Context, db *DB, minBytes int64, minFraction float64, budget time.Duration) (CompactResult, error) {
	var res CompactResult
	if db == nil || db.path == "" {
		return res, nil
	}
	before, err := ReadFreeSpace(ctx, db)
	if err != nil {
		return res, err
	}
	if !before.Reclaimable() {
		return res, nil
	}
	var state int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&state); err != nil {
		return res, fmt.Errorf("reclaim free pages: %w", err)
	}
	w := db.Writer()
	mark := func(to int) error {
		if to == state {
			return nil
		}
		if _, err := w.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA user_version = %d", to)); err != nil {
			return fmt.Errorf("reclaim free pages: %w", err)
		}
		return nil
	}
	if !before.worth(minBytes, minFraction) && (state != reclaimUnfinished || before.FreeBytes() < min(minBytes, compactResumeBytes)) {
		return res, mark(0)
	}

	deadline := time.Now().Add(budget)
	remaining := before.FreePages
	left := reclaimUnfinished
	for {
		if remaining == 0 {
			left = 0
			break
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
		if _, err := w.ExecContext(ctx, fmt.Sprintf("PRAGMA incremental_vacuum(%d)", compactChunkPages)); err != nil {
			return res, fmt.Errorf("reclaim free pages: %w", err)
		}
		var n int64
		if err := w.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&n); err != nil {
			return res, fmt.Errorf("reclaim free pages: %w", err)
		}
		if n >= remaining {
			left = 0
			break // nothing moved; never spin
		}
		remaining = n
	}
	if err := mark(left); err != nil {
		return res, err
	}
	res.ReclaimedBytes = (before.FreePages - remaining) * before.PageSize
	if res.ReclaimedBytes > 0 {
		res.Checkpoint, err = checkpointWAL(context.WithoutCancel(ctx), db)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// checkpointWAL copies the write-ahead log into the main file and empties it.
//
// TRUNCATE also cuts the -wal file to zero bytes, but it needs every reader to
// be past the log's end. It runs on the writer connection, so it waits for an
// open write transaction to finish rather than running beside it. With the
// busy timeout in force a reader (the MCP server, the portal) would hold the
// writer for up to that timeout, so it lowers the writer connection's timeout
// to checkpointTruncateWait for itself alone: a reader that finishes within
// it (most reads are a few milliseconds) lets the log be cut, and one still in
// the way after it gets the PASSIVE checkpoint, which copies what it can.
// With no wait at all, any read in flight at that instant (and an MCP server
// or the portal is reading most of the time) turned the TRUNCATE away.
// The log is then reused from the start by later writes rather than growing.
func checkpointWAL(ctx context.Context, db *DB) (string, error) {
	defer db.guard.exclusive()()
	var mode string
	err := db.outsidePass(ctx, func() error {
		conn, err := db.Writer().Conn(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", checkpointTruncateWait.Milliseconds())); err != nil {
			return err
		}
		// The writer connection is never recycled, so the timeout goes back even
		// when ctx is cancelled mid-checkpoint.
		defer func() {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA busy_timeout = %d", db.busyMillis))
		}()
		if checkpointStarted != nil {
			checkpointStarted()
		}

		var busy, logPages, done int
		err = conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &done)
		if err == nil && busy == 0 {
			mode = "truncate"
			return nil
		}
		if err != nil && !IsBusy(err) {
			return fmt.Errorf("checkpoint: %w", err)
		}
		if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &logPages, &done); err != nil {
			return fmt.Errorf("checkpoint: %w", err)
		}
		mode = "passive"
		return nil
	})
	return mode, err
}

// checkpointTruncateWait is how long a TRUNCATE checkpoint waits for readers
// to leave the log before it gives way to a PASSIVE one. Short: it holds the
// writer connection while it waits, and a writer in another process that
// meets the lock waits as long.
const checkpointTruncateWait = 200 * time.Millisecond

// checkpointStarted, when set by a test, runs once the writer connection's busy
// timeout is lowered, so a test can cancel the context mid-checkpoint.
var checkpointStarted func()

// CheckpointWAL checkpoints the WAL into the database and truncates it when
// no reader is in the way, falling back to a passive checkpoint. It returns
// the mode that ran.
func CheckpointWAL(ctx context.Context, db *DB) (string, error) {
	return checkpointWAL(ctx, db)
}

// IsBusy reports whether err is SQLite refusing because another connection
// holds the lock it needs.
func IsBusy(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		// SQLITE_BUSY and SQLITE_LOCKED, with or without an extended code.
		c := coded.Code() & 0xff
		return c == 5 || c == 6
	}
	return false
}
