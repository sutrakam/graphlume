package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/lease"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// writerLeaseFile is the lease file internal/lease keeps in an index's
// metadata directory. gc checks for it before asking who holds it, so a
// probe of an index nobody serves creates nothing.
const writerLeaseFile = "writer.lease"

// gcEntry is one item gc removed, would remove, or left.
type gcEntry struct {
	Category string `json:"category"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Reason   string `json:"reason,omitempty"`
}

type gcReport struct {
	Applied bool      `json:"applied"`
	Remove  []gcEntry `json:"remove"`
	Skipped []gcEntry `json:"skipped"`
	Bytes   int64     `json:"bytes"`
	Errors  []string  `json:"errors,omitempty"`
}

// leaseHeld reports whether the writer lease of the index in dir is held,
// and why, in words. Held is decided by the lock alone; the recorded pid
// only words the reason, since a holder may not have written it yet.
func leaseHeld(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dir, writerLeaseFile)); err != nil { //nolint:gosec // an index directory plus a fixed filename, only stat-ed
		return "", false
	}
	if !lease.Held(dir) {
		return "", false
	}
	if pid, ok := lease.Holder(dir); ok {
		return fmt.Sprintf("its index's writer lease is held by pid %d", pid), true
	}
	return "its index's writer lease is held by another process", true
}

// collectGarbage decides, and with apply removes, what gc reclaims. stores adds
// the shared stores no registered project on disk uses.
func collectGarbage(ctx context.Context, home string, now time.Time, olderThan time.Duration, stores, apply bool) gcReport {
	rep := gcReport{Applied: apply, Remove: []gcEntry{}, Skipped: []gcEntry{}}
	items := storageInventory(home, now)
	if stores {
		items = append(items, unusedStores(home)...)
	}
	for _, it := range items {
		if !it.Reclaim {
			continue
		}
		e := gcEntry{Category: it.Category, Path: it.Path, Bytes: it.Bytes}
		if olderThan > 0 && !it.ModTime.IsZero() && now.Sub(it.ModTime) < olderThan {
			continue
		}
		if reason, held := leaseHeld(it.LeaseDir); held {
			e.Reason = reason
			rep.Skipped = append(rep.Skipped, e)
			continue
		}
		if apply {
			if err := removeStorageItem(ctx, home, it); err != nil {
				rep.Errors = append(rep.Errors, err.Error())
				continue
			}
		}
		rep.Remove = append(rep.Remove, e)
		rep.Bytes += it.Bytes
	}
	return rep
}

func removeStorageItem(ctx context.Context, home string, it storageItem) error {
	switch it.Category {
	case catDeadRegistry:
		if err := multirepo.UnregisterProject(ctx, home, it.RegistryID); err != nil {
			return fmt.Errorf("unregister %s: %w", it.Path, err)
		}
	case catSetAside:
		for _, p := range []string{it.Path, it.Path + "-wal", it.Path + "-shm"} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("remove %s: %w", p, err)
			}
		}
	case catSharedStore:
		if err := sharedstore.RemoveDir(it.Path); err != nil {
			return fmt.Errorf("remove %s: %w", it.Path, err)
		}
	default:
		if err := os.RemoveAll(it.Path); err != nil {
			return fmt.Errorf("remove %s: %w", it.Path, err)
		}
	}
	return nil
}

func describeGCEntry(e gcEntry) string {
	if e.Category == catDeadRegistry {
		return "registry entry for " + e.Path + " (the directory is gone)"
	}
	if e.Category == catSharedStore {
		return e.Path + ", used by no registered project on disk"
	}
	return e.Path
}

func newGCCmd(g *Global) *cobra.Command {
	var (
		apply     bool
		stores    bool
		olderThan time.Duration
	)
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Remove GraphLume data no project uses (a dry run unless --apply)",
		Long: `Lists what GraphLume keeps on this machine that no registered project uses:
temporary directories whose process is gone, set-aside index copies, compiler
caches of repositories that are no longer registered, and registry entries
whose project directory is gone. Nothing is removed without --apply.

An item that belongs to an index whose writer lease is held (a serve or
watch process is running on it) is left and listed as skipped. Parse caches,
the Go export cache and toolchains are only counted (see du), never removed
here.

--stores also takes the shared stores that no registered project on disk uses,
each with its parse cache and any index kept in it, notes included. A project
on a disk that is not mounted now counts as gone, so look at the list first:
an index can be built again, notes cannot.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := os.UserHomeDir()
			rep := collectGarbage(cmd.Context(), home, time.Now(), olderThan, stores, apply)
			w := cmd.OutOrStdout()
			if g.JSON {
				if err := emitJSON(w, rep); err != nil {
					return err
				}
			} else {
				verb := "Would remove"
				if apply {
					verb = "Removed"
				}
				for _, e := range rep.Remove {
					_, _ = fmt.Fprintf(w, "%s [%s] %s (%s)\n", verb, e.Category, describeGCEntry(e), humanBytes(e.Bytes))
				}
				for _, e := range rep.Skipped {
					_, _ = fmt.Fprintf(w, "Skipped [%s] %s: %s\n", e.Category, describeGCEntry(e), e.Reason)
				}
				for _, msg := range rep.Errors {
					_, _ = fmt.Fprintf(w, "Error: %s\n", msg)
				}
				again := "gc --apply"
				if stores {
					again = "gc --stores --apply"
				}
				switch {
				case len(rep.Remove) == 0:
					_, _ = fmt.Fprintln(w, "Nothing to remove.")
				case apply:
					_, _ = fmt.Fprintf(w, "Freed %s.\n", humanBytes(rep.Bytes))
				default:
					_, _ = fmt.Fprintf(w, "%s would be freed. This was a dry run: run %s to remove these.\n", humanBytes(rep.Bytes), again)
				}
			}
			if len(rep.Errors) > 0 {
				return fmt.Errorf("gc could not remove %d item(s)", len(rep.Errors))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "remove the items; without it gc only lists them")
	cmd.Flags().BoolVar(&stores, "stores", false, "also the shared stores no registered project on disk uses")
	cmd.Flags().DurationVar(&olderThan, "older-than", 0, "only items unchanged for at least this long (e.g. 72h)")
	return cmd
}
