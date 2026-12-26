package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
)

// withWritableNotes runs fn with a registry over a writable handle on the
// index at path, held only for the call.
func withWritableNotes(ctx context.Context, path string, fn func(*registry.Registry) error) error {
	db, err := openWritableCurrent(ctx, path)
	if err != nil {
		return err
	}
	return errors.Join(fn(registry.New(db)), db.Close())
}

func newNoteCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "note",
		Short: "Keep and find what was learned about a symbol or a file",
		Long: `Keeps short notes about the code, for the next agent or person: a gotcha,
a decision and why, how a bug was fixed. A note belongs to a symbol or a file
and is marked stale once that code changes, until it is confirmed again; if
the change is undone, the note is current again.

Agents read the notes with the memory_search action, and every answer about
code that has notes says so. Notes stay on this machine, in the index, and
are carried over when it is rebuilt.`,
	}
	cmd.AddCommand(newNoteAddCmd(g), newNoteSearchCmd(g), newNoteShowCmd(g), newNoteConfirmCmd(g))
	return cmd
}

// noteTarget is the symbol a file::symbol target names, or the file alone.
func noteTarget(ctx context.Context, g *Global, reg *registry.Registry, runID int64, target string) (registry.NewNote, error) {
	path, name, isSymbol := strings.Cut(target, "::")
	path = filepath.ToSlash(filepath.Clean(path))
	if filepath.IsAbs(filepath.FromSlash(path)) {
		if rel, err := filepath.Rel(g.Config().RepoRoot, filepath.FromSlash(path)); err == nil {
			path = filepath.ToSlash(rel)
		}
	}
	if !isSymbol {
		return registry.NewNote{Path: path}, nil
	}
	hits, _, err := reg.SymbolCandidatesIn(ctx, runID, name, path, 20)
	if err != nil {
		return registry.NewNote{}, err
	}
	var ids []int64
	for _, h := range hits {
		if h.FilePath == path {
			ids = append(ids, h.ID)
		}
	}
	switch len(ids) {
	case 0:
		return registry.NewNote{}, exitUsage(fmt.Errorf("the index holds no %s in %s", name, path))
	case 1:
		return registry.NewNote{SymbolID: ids[0], Path: path}, nil
	}
	return registry.NewNote{}, exitUsage(fmt.Errorf("%s defines %d symbols named %s; write the note about the file, or about a symbol whose name is unique there", path, len(ids), name))
}

func newNoteAddCmd(g *Global) *cobra.Command {
	var kind string
	var tags []string
	cmd := &cobra.Command{
		Use:   "add <file[::symbol]> <text>",
		Short: "Write a note about a symbol or a file",
		Example: `  graphlume note add internal/pay/settle.go::Settle --type gotcha "retries twice, so callers must be idempotent"
  graphlume note add internal/pay/settle.go --type decision "kept in one file: the ledger lock spans it"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil {
				return err
			}
			in, err := noteTarget(ctx, g, reg, run.ID, args[0])
			if err != nil {
				return err
			}
			in.Text, in.Kind, in.Tags = args[1], kind, tags
			in.Commit, _ = acquiregit.ResolveHeadSHA(ctx, g.Config().RepoRoot)
			n, err := reg.AddAgentNote(ctx, run.ID, in)
			switch {
			case errors.Is(err, registry.ErrNoteRefused):
				return exitUsage(err)
			case errors.Is(err, registry.ErrNotFound):
				return exitUsage(fmt.Errorf("the index holds no file %s", in.Path))
			case err != nil:
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), n)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "note %d (%s) about %s\n", n.ID, n.Kind, args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "type", registry.NoteKinds[0], "what it records: "+strings.Join(registry.NoteKinds, ", "))
	cmd.Flags().StringSliceVar(&tags, "tag", nil, "a word to find it by (repeatable)")
	return cmd
}

func newNoteSearchCmd(g *Global) *cobra.Command {
	var kind, within string
	var limit int
	cmd := &cobra.Command{
		Use:   "search [words]",
		Args:  cobra.ArbitraryArgs,
		Short: "Find notes by their words, tags and the code they are about; without words, the newest",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withNotes(cmd.Context(), g, func(reg *registry.Registry, runID int64) error {
				notes, more, err := reg.SearchAgentNotes(cmd.Context(), runID, registry.NoteSearch{
					Match: devmcp.MemoryMatch(strings.Join(args, " ")), Within: within, Kind: kind, Limit: limit})
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"notes": append([]registry.AgentNote{}, notes...), "more": more})
				}
				for _, n := range notes {
					printNote(cmd.OutOrStdout(), n)
				}
				if len(notes) == 0 {
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no note matches")
				}
				if more {
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), "more match; raise --limit")
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&kind, "type", "", "only notes of this type")
	cmd.Flags().StringVar(&within, "within", "", "only notes about this file, or files under this directory")
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "most notes to show")
	return cmd
}

func newNoteShowCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "show <number>",
		Short: "Show one note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
			if err != nil {
				return exitUsage(fmt.Errorf("%q is not a note's number", args[0]))
			}
			return withNotes(cmd.Context(), g, func(reg *registry.Registry, runID int64) error {
				n, err := reg.AgentNoteByID(cmd.Context(), runID, id)
				if errors.Is(err, registry.ErrNotFound) {
					return exitUsage(fmt.Errorf("there is no note %d", id))
				}
				if err != nil {
					return err
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), n)
				}
				printNote(cmd.OutOrStdout(), n)
				return nil
			})
		},
	}
}

func newNoteConfirmCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "confirm <file::symbol>",
		Short: "Say that every note about a symbol still holds for its code as it is now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil {
				return err
			}
			in, err := noteTarget(ctx, g, reg, run.ID, args[0])
			if err != nil {
				return err
			}
			if in.SymbolID == 0 {
				return exitUsage(errors.New("name the symbol as file::symbol"))
			}
			n, err := reg.ConfirmNotes(ctx, run.ID, in.SymbolID)
			if err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"confirmed": n})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "confirmed %d note(s)\n", n)
			return nil
		},
	}
}

// withNotes runs fn over the index opened to read.
func withNotes(ctx context.Context, g *Global, fn func(reg *registry.Registry, runID int64) error) error {
	db, err := openReadOnly(ctx, g.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return err
	}
	return fn(reg, run.ID)
}

func printNote(w io.Writer, n registry.AgentNote) {
	head := fmt.Sprintf("#%d %s, %s: %s", n.ID, n.Kind, n.State, devmcp.NoteSubject(n))
	if len(n.Tags) > 0 {
		head += " [" + strings.Join(n.Tags, " ") + "]"
	}
	_, _ = fmt.Fprintf(w, "%s (%s)\n  %s\n", head, time.Unix(n.CreatedAt, 0).UTC().Format(time.DateOnly), strings.ReplaceAll(n.Text, "\n", "\n  "))
}
