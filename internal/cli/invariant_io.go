package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/spf13/cobra"
)

// preForceSuffix names the copy init --force keeps of an index that held
// invariants: index.db.pre-force, removed by the next successful index.
const preForceSuffix = ".pre-force"

// heldRows is what init --force holds across the remove of an index: the
// human rows, in an in-memory store. db is nil when the old index could not
// be read; its file is then kept aside without anything carried.
type heldRows struct {
	db *store.DB
	n  int
}

func (h *heldRows) close() {
	if h != nil && h.db != nil {
		_ = h.db.Close()
	}
}

// holdHumanRows copies the human tables of the index at path into memory. It
// returns nil when there is nothing to keep: no invariants, or an index that
// was not built on this machine (its rows are not this user's to carry).
func holdHumanRows(ctx stdctx.Context, path string) (*heldRows, error) {
	old, err := openForTrustCheck(ctx, path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return &heldRows{}, nil //nolint:nilerr // unreadable: kept aside, nothing carried
	}
	defer func() { _ = old.Close() }()
	if v, _, err := assessIndex(ctx, old, path); err != nil {
		return &heldRows{}, nil //nolint:nilerr // unreadable: kept aside, nothing carried
	} else if v == trustForeign {
		return nil, nil
	}
	mem, err := store.OpenMemory(ctx)
	if err != nil {
		return nil, fmt.Errorf("hold the invariants: %w", err)
	}
	n, err := store.CarryHumanTables(ctx, old.DB, mem)
	if err != nil {
		_ = mem.Close()
		return &heldRows{}, nil //nolint:nilerr // unreadable: kept aside, nothing carried
	}
	if n == 0 {
		_ = mem.Close()
		return nil, nil
	}
	return &heldRows{db: mem, n: n}, nil
}

// clearCandidateHumanRows deletes the invariants and notes a candidate index
// arrived with (store.HumanTables): they are whoever exported it, not this
// machine's.
func clearCandidateHumanRows(ctx stdctx.Context, candidate string) error {
	dst, err := openCandidateSingle(ctx, candidate)
	if err != nil {
		return fmt.Errorf("open the new index: %w", err)
	}
	if err := store.ClearHumanTables(ctx, dst); err != nil {
		_ = dst.Close()
		return fmt.Errorf("drop the pulled index's invariants and notes: %w", err)
	}
	_, _ = dst.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return dst.Close()
}

// carryIntoCandidate copies the human tables (invariants and notes) of the
// installed index at dbPath into candidate, before candidate replaces it. An
// old index that does not open, or was not built on this machine, gives
// nothing.
func carryIntoCandidate(ctx stdctx.Context, dbPath, candidate string) (int, error) {
	old, err := openForTrustCheck(ctx, dbPath)
	if err != nil {
		return 0, nil //nolint:nilerr // a damaged index is being replaced; index.db.bak keeps it
	}
	defer func() { _ = old.Close() }()
	if v, _, err := assessIndex(ctx, old, dbPath); err != nil || v == trustForeign {
		return 0, nil //nolint:nilerr // see above
	}
	dst, err := openCandidateSingle(ctx, candidate)
	if err != nil {
		return 0, fmt.Errorf("open the new index: %w", err)
	}
	n, err := store.CarryHumanTables(ctx, old.DB, dst)
	if err != nil {
		_ = dst.Close()
		return 0, fmt.Errorf("carry the invariants and notes into the new index: %w", err)
	}
	// Fold the log into the file: installIndex renames the file alone.
	_, _ = dst.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if err := dst.Close(); err != nil {
		return 0, err
	}
	return n, nil
}

// dropRecoveryCopies removes index.db.bak and index.db.pre-force once an
// index run has succeeded: the copies were kept until then in case the new
// index turned out wrong.
func dropRecoveryCopies(dbPath string) {
	for _, p := range []string{dbPath + ".bak", dbPath + preForceSuffix} {
		_ = os.Remove(p)          //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		_ = os.Remove(p + "-wal") //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		_ = os.Remove(p + "-shm") //nolint:gosec // G703: built from the project's own .graphlume directory or index path
	}
}

// invariantFile is the format of graphlume invariant export and import.
type invariantFile struct {
	Version    int                  `json:"version"`
	Invariants []registry.Invariant `json:"invariants"`
}

const invariantFileVersion = 1

// maxInvariantFileBytes caps what invariant import reads. An export of
// thousands of invariants is well under it.
const maxInvariantFileBytes = 16 << 20

func newInvariantExportCmd(g *Global) *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write every invariant to a JSON file, to keep or move to another index",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			db, err := openReadOnly(ctx, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			items, err := registry.New(db).ListInvariants(ctx, "all", "")
			if err != nil {
				return err
			}
			if items == nil {
				items = []registry.Invariant{}
			}
			raw, err := json.MarshalIndent(invariantFile{Version: invariantFileVersion, Invariants: items}, "", "  ")
			if err != nil {
				return err
			}
			raw = append(raw, '\n')
			if err := safefile.WriteAtomic(filepath.Clean(out), raw, 0o600); err != nil {
				return fmt.Errorf("write %s: %w", out, err)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"exported": len(items), "file": out})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "exported %d invariant(s) to %s\n", len(items), out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "file to write")
	_ = cmd.MarkFlagRequired("out")
	return cmd
}

func newInvariantImportCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "import <file>",
		Short: "Add the invariants in a file written by invariant export; ones already present are skipped",
		Long: `Adds the invariants in a file written by graphlume invariant export, keeping
their IDs, statuses and approvals. An invariant whose ID is already in the index
is skipped. Import only a file you wrote or trust: approved invariants are
shown to agents.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			doc, err := readInvariantFile(args[0])
			if err != nil {
				return err
			}
			if doc.Version != invariantFileVersion {
				return fmt.Errorf("read %s: export version %d, this build reads %d", args[0], doc.Version, invariantFileVersion)
			}
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			imported, skipped := 0, 0
			for _, inv := range doc.Invariants {
				if inv.ID != "" {
					if _, err := reg.GetInvariant(ctx, inv.ID); err == nil {
						skipped++
						continue
					} else if !errors.Is(err, registry.ErrNotFound) {
						return err
					}
				}
				if _, err := reg.AddInvariant(ctx, inv); err != nil {
					return fmt.Errorf("import %s: %w", inv.ID, err)
				}
				imported++
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"imported": imported, "skipped": skipped})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "imported %d invariant(s), skipped %d already present\n", imported, skipped)
			return nil
		},
	}
}

func newInvariantRemoveCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <id>",
		Short: "Delete an invariant",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			if err := registry.New(db).RemoveInvariant(ctx, args[0]); err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"removed": args[0]})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "removed %s\n", args[0])
			return nil
		},
	}
}

// readInvariantFile decodes an invariant export, reading at most
// maxInvariantFileBytes. A larger file is refused rather than loaded whole.
func readInvariantFile(path string) (invariantFile, error) {
	var doc invariantFile
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return doc, fmt.Errorf("read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxInvariantFileBytes+1))
	if err != nil {
		return doc, fmt.Errorf("read %s: %w", path, err)
	}
	if len(raw) > maxInvariantFileBytes {
		return doc, fmt.Errorf("read %s: larger than %d MiB; not an invariant export this build reads", path, maxInvariantFileBytes>>20)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return doc, fmt.Errorf("read %s: not an invariant export: %w", path, err)
	}
	return doc, nil
}
