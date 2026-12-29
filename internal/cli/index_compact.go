package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/registry"
)

// freeDiskBytes is the seam tests replace to simulate a full disk.
var freeDiskBytes = diskFreeBytes

// errNotEnoughDisk is returned, before anything is touched, when a write to
// the index (a VACUUM, a migration with its safety copy) could not finish for
// lack of room. op names the write, and may say what the space is for.
type errNotEnoughDisk struct {
	op         string
	need, have uint64
}

func (e errNotEnoughDisk) Error() string {
	return fmt.Sprintf("not enough free disk space to %s: it needs about %s and %s is free; the index was not touched",
		e.op, humanBytes(int64(e.need)), humanBytes(int64(e.have))) //nolint:gosec // G115: byte counts of a file and of a disk, far below 2^63
}

// compactSpaceNeeded is what VACUUM writes next to the original: a full copy
// of the database, plus the write-ahead log it folds in.
func compactSpaceNeeded(dbPath string) uint64 {
	var need uint64
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		if fi, err := os.Stat(p); err == nil && fi.Size() > 0 { //nolint:gosec // G703: the user's own index path; only its size is read
			need += uint64(fi.Size()) //nolint:gosec // G115: the size is checked positive above
		}
	}
	return need
}

// checkCompactSpace refuses a VACUUM that the disk cannot hold.
func checkCompactSpace(dbPath string) error {
	need := compactSpaceNeeded(dbPath)
	have, err := freeDiskBytes(filepath.Dir(dbPath))
	if err != nil {
		return nil //nolint:nilerr // free space unknown: let SQLite report a real failure
	}
	if have < need {
		return errNotEnoughDisk{op: "compact the index", need: need, have: have}
	}
	return nil
}

// compactIndex checks the disk, then optimizes the full-text index and runs
// VACUUM under the index lock. It is what `index compact` and the
// `doctor --vacuum` alias share. The returned check is the one doctor shows.
func compactIndex(ctx stdctx.Context, cmd *cobra.Command, g *Global, dbPath string) []check {
	var checks []check
	if err := checkCompactSpace(dbPath); err != nil {
		return append(checks, check{Name: "vacuum", Status: "fail", Detail: err.Error()})
	}
	unlock, err := lockIndex(ctx, dbPath)
	if err != nil {
		return append(checks, check{Name: "vacuum", Status: "fail", Detail: err.Error()})
	}
	rw, err := openWritableCurrent(ctx, dbPath)
	if err != nil {
		unlock()
		return append(checks, check{Name: "vacuum", Status: "fail", Detail: err.Error()})
	}
	var beforeSize int64
	if fi, err := os.Stat(dbPath); err == nil {
		beforeSize = fi.Size()
	}
	stop := busy(cmd.OutOrStdout(), g, "Compacting the index (VACUUM)")
	if err := registry.New(rw).OptimizeFTS(ctx); err != nil {
		checks = append(checks, check{Name: "fts optimize", Status: "warn", Detail: err.Error()})
	}
	_, vErr := rw.ExecContext(ctx, "VACUUM")
	stop()
	_ = rw.Close()
	unlock()
	if vErr != nil {
		return append(checks, check{Name: "vacuum", Status: "fail", Detail: vErr.Error()})
	}
	var afterSize int64
	if fi, err := os.Stat(dbPath); err == nil {
		afterSize = fi.Size()
	}
	detail := fmt.Sprintf("reclaimed %s (now %s)", humanBytes(beforeSize-afterSize), humanBytes(afterSize))
	if beforeSize-afterSize <= 0 {
		detail = fmt.Sprintf("already compact (%s)", humanBytes(afterSize))
	}
	return append(checks, check{Name: "vacuum", Status: "ok", Detail: detail})
}

func newIndexCompactCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "compact",
		Short: "Reclaim free pages and defragment the index database (VACUUM)",
		Long: `Optimizes the full-text index and runs VACUUM, which returns free pages to
the file system. VACUUM writes a full copy of the database next to the
original, so the command first checks that the disk has room for the index
and its write-ahead log, and refuses, touching nothing, when it does not.

'graphlume doctor --vacuum' is an alias for this command.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dbPath := g.DBPath()
			if _, err := os.Stat(dbPath); err != nil {
				return fmt.Errorf("no index at %s: run 'graphlume init --index'", dbPath)
			}
			checks := compactIndex(cmd.Context(), cmd, g, dbPath)
			for _, c := range checks {
				if c.Status == "fail" {
					return fmt.Errorf("%s", c.Detail)
				}
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), checks)
			}
			for _, c := range checks {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), donePrefix(cmd.OutOrStdout())+"%s: %s\n", c.Name, c.Detail)
			}
			return nil
		},
	}
}
