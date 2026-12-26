package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/sharedstore"
)

func newLockCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lock",
		Short: "Tell the agents in the repository's other worktrees what you are changing",
		Long: `Takes an advisory lock on files, directories or symbols, for the agents and
people working in the repository's other worktrees. A lock stops nothing: an
agent that edits, or asks what a change touches, is told that the code is
locked, by which worktree and until when. A relative path is one from the
folder you are in.

A lock has an id, which extends or releases it, and expires by itself, so one
left behind by an agent that died does not stay. Locks are kept on this
machine, in one file per repository under ~/.graphlume/stores/locks.`,
	}
	cmd.AddCommand(newLockAcquireCmd(g), newLockReleaseCmd(g), newLockListCmd(g))
	return cmd
}

// lockTarget is the target a file, directory/ or file::symbol argument names,
// as the locks of the repository name it. A relative argument is one from cwd,
// as for any command, when cwd is in the project; one that names nothing there
// but something below the project's root is taken from the root.
func lockTarget(root, cwd string, scope sharedstore.LockScope, arg string) (sharedstore.LockTarget, error) {
	p, symbol, _ := strings.Cut(arg, "::")
	dir := strings.HasSuffix(p, "/") || strings.HasSuffix(p, string(filepath.Separator))
	rel := filepath.FromSlash(p)
	if filepath.IsAbs(rel) {
		var err error
		if rel, err = relBelow(root, rel); err != nil {
			return sharedstore.LockTarget{}, exitUsage(fmt.Errorf("%s is outside %s", p, root))
		}
	} else if below, err := relBelow(root, cwd); err == nil && below != "." {
		if here := filepath.Join(below, rel); pathExists(filepath.Join(root, here)) || !pathExists(filepath.Join(root, rel)) {
			rel = here
		}
	}
	p = filepath.ToSlash(filepath.Clean(rel))
	if p == ".." || strings.HasPrefix(p, "../") {
		return sharedstore.LockTarget{}, exitUsage(fmt.Errorf("%s is outside %s", arg, root))
	}
	if dir && p != "." {
		p += "/"
	}
	return sharedstore.LockTarget{Path: scope.Prefix + p, Symbol: symbol}, nil
}

// relBelow is p relative to root, an error when p is not in it. Either may be
// reached through a symlink.
func relBelow(root, p string) (string, error) {
	rel, err := filepath.Rel(root, p)
	if err == nil && !sharedstore.OutsidePath(rel) {
		return rel, nil
	}
	rel, err = filepath.Rel(realPath(root), realPath(p))
	if err == nil && sharedstore.OutsidePath(rel) {
		err = fmt.Errorf("%s is outside %s", p, root)
	}
	return rel, err
}

// realPath is p with the symlinks of its longest existing part resolved.
func realPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	dir := filepath.Dir(p)
	if dir == p {
		return p
	}
	return filepath.Join(realPath(dir), filepath.Base(p))
}

func pathExists(p string) bool {
	_, err := os.Lstat(p) //nolint:gosec // G703: asks whether the path the user named is there; nothing is read
	return err == nil
}

func newLockAcquireCmd(g *Global) *cobra.Command {
	var id, note string
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "acquire <file|directory/|file::symbol>...",
		Short: "Lock files, directories or symbols, all or none; with --id, extend a lock or add to it",
		Example: `  graphlume lock acquire internal/pay/settle.go::Settle --note "changing the retry"
  graphlume lock acquire internal/pay/ --ttl 2h
  graphlume lock acquire --id lock-4be1f0a29c33d871`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && id == "" {
				return exitUsage(errors.New("name what to lock, or pass --id to extend a lock"))
			}
			root := g.Config().RepoRoot
			if abs, err := filepath.Abs(root); err == nil {
				root = abs
			}
			cwd, err := os.Getwd()
			if err != nil {
				cwd = root
			}
			scope := sharedstore.LockScopeOf(root)
			r := sharedstore.LockRequest{ID: id, Worktree: scope.Worktree, Note: note, TTL: ttl}
			for _, a := range args {
				t, err := lockTarget(root, cwd, scope, a)
				if err != nil {
					return err
				}
				r.Targets = append(r.Targets, t)
			}
			return withLocks(cmd.Context(), scope, func(l *sharedstore.Locks) error {
				held, conflicts, err := l.Acquire(cmd.Context(), r, time.Now())
				if err != nil {
					return lockUsage(err)
				}
				held, conflicts = scope.Project(held), scope.Project(conflicts)
				if g.JSON {
					if err := emitJSON(cmd.OutOrStdout(), map[string]any{
						"held": append([]sharedstore.Lock{}, held...), "conflicts": append([]sharedstore.Lock{}, conflicts...)}); err != nil {
						return err
					}
				} else {
					printLocks(cmd.OutOrStdout(), scope.Worktree, append(held, conflicts...))
				}
				if len(conflicts) > 0 {
					return exitVerdict(errors.New("nothing was locked: another lock covers this code"))
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "a lock already held: extend it, and add what is named to it")
	cmd.Flags().StringVar(&note, "note", "", "why, in at most 200 characters")
	cmd.Flags().DurationVar(&ttl, "ttl", sharedstore.LockTTL, "how long the lock lasts, from 1m to 24h")
	return cmd
}

func newLockReleaseCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "release <lock id>",
		Short: "Give up a lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLocks(cmd.Context(), sharedstore.LockScopeOf(g.Config().RepoRoot), func(l *sharedstore.Locks) error {
				n, err := l.Release(cmd.Context(), args[0], time.Now())
				if err != nil {
					return lockUsage(err)
				}
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"released": n})
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "released %d target(s)\n", n)
				return nil
			})
		},
	}
}

func newLockListCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show what is locked in the repository's worktrees now",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			scope := sharedstore.LockScopeOf(g.Config().RepoRoot)
			live, err := sharedstore.LiveLocks(cmd.Context(), scope.Common, time.Now())
			if err != nil {
				return err
			}
			live = scope.Project(live)
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"locks": append([]sharedstore.Lock{}, live...)})
			}
			if len(live) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "nothing is locked")
				return nil
			}
			printLocks(cmd.OutOrStdout(), scope.Worktree, live)
			return nil
		},
	}
}

// withLocks runs fn over the repository's lock file, opened to write.
func withLocks(ctx context.Context, scope sharedstore.LockScope, fn func(*sharedstore.Locks) error) error {
	l, err := sharedstore.OpenLocks(ctx, scope.Common)
	if err != nil {
		return err
	}
	return errors.Join(fn(l), l.Close())
}

// lockUsage marks an error the caller's arguments made.
func lockUsage(err error) error {
	if errors.Is(err, sharedstore.ErrLockNotHeld) || errors.Is(err, sharedstore.ErrLockTarget) {
		return exitUsage(err)
	}
	return err
}

func printLocks(w io.Writer, worktree string, locks []sharedstore.Lock) {
	for _, k := range locks {
		where := "this worktree"
		if k.Worktree != worktree {
			where = k.Worktree
		}
		_, _ = fmt.Fprintf(w, "%s  %s  until %s  %s", k.ID, k.LockTarget, k.Expires.Local().Format("15:04"), where)
		if k.Note != "" {
			_, _ = fmt.Fprintf(w, "  (%s)", k.Note)
		}
		_, _ = fmt.Fprintln(w)
	}
}
