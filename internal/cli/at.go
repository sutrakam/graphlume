package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/revision"
)

// atAnnotation marks a command that answers at the revision --at names.
const atAnnotation = "graphlume/at"

// atCommands are the commands --at works with: each reads the committed index
// through openQuery and writes nothing, so pointing it at another commit's
// index answers the same question there. explore and context are left out: they print source read off the working
// tree, which is not the revision asked about.
var atCommands = []string{"search", "symbol", "references", "callers", "callees", "implementations", "path", "query"}

// atHelp is the --at flag's help.
const atHelp = "answer at another commit, branch or tag: the shared store's kept index of it, or a temporary index built from a detached checkout and removed afterwards (" +
	"search, symbol, references, callers, callees, implementations, path and query)"

// wireAt makes the commands in atCommands answer at --at's revision and marks
// them, so checkAtFlag can refuse --at everywhere else.
func wireAt(root *cobra.Command, g *Global) {
	for _, c := range root.Commands() {
		if !slices.Contains(atCommands, c.Name()) || c.RunE == nil {
			continue
		}
		if c.Annotations == nil {
			c.Annotations = map[string]string{}
		}
		c.Annotations[atAnnotation] = "1"
		inner := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if g.At == "" {
				return inner(cmd, args)
			}
			return g.runAt(cmd, func() error { return inner(cmd, args) })
		}
	}
}

// checkAtFlag refuses --at on a command that does not answer at a revision:
// one that writes an index would otherwise write the revision's.
func checkAtFlag(cmd *cobra.Command, g *Global) error {
	if g.At == "" || cmd.Annotations[atAnnotation] == "1" {
		return nil
	}
	return fmt.Errorf("--at works only with %s; '%s' answers at the working tree", strings.Join(atCommands, ", "), cmd.CommandPath())
}

// runAt runs fn with the index of the repository at g.At in place of the
// working tree's, labels the answer with the commit on stderr, and removes a
// temporary index afterwards.
func (g *Global) runAt(cmd *cobra.Command, fn func() error) error {
	root := g.Config().RepoRoot
	if root == "" {
		return fmt.Errorf("--at: this is not a git repository, so it has no other revisions")
	}
	ix, err := revision.Open(cmd.Context(), root, g.At, revision.Options{Build: g.buildAtRevision})
	if err != nil {
		return fmt.Errorf("--at %s: %w", g.At, err)
	}
	defer func() { _ = ix.Close() }()
	saved := g.dbOverride
	g.dbOverride = ix.Path
	defer func() { g.dbOverride = saved }()

	w := termSafeWriter(cmd.ErrOrStderr())
	_, _ = fmt.Fprintln(w, ix.Label())
	for _, n := range ix.Notes() {
		_, _ = fmt.Fprintln(w, "Note: "+n)
	}
	return fn()
}

// buildAtRevision indexes a temporary checkout of a revision: init with an
// index and resolution pass, under a Global that records the checkout
// nowhere else (no project registry entry, no shared-store commit), since
// the checkout is removed as soon as this returns.
func (g *Global) buildAtRevision(ctx context.Context, tree string) (string, error) {
	child := &Global{ephemeral: true}
	root := newRoot(child)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader(""))
	root.SetArgs([]string{"--project", tree, "--quiet", "init", "--index"})
	if err := root.ExecuteContext(ctx); err != nil {
		return "", err
	}
	return child.DBPath(), nil
}

// openRevisionFor is the MCP server's way to open a revision's index for a
// call that passes at: the shared store's kept index, or, unless the server is
// read-only, a temporary one built like --at builds it. A server builds one
// revision at a time, so concurrent calls cannot multiply full index builds.
func (g *Global) openRevisionFor(cfg config.Config) func(context.Context, string) (*revision.Index, error) {
	if cfg.RepoRoot == "" {
		return nil
	}
	opt := revision.Options{}
	if !cfg.ReadOnly {
		opt.Build = oneBuildAtATime(g.buildAtRevision)
	}
	return func(ctx context.Context, rev string) (*revision.Index, error) {
		return revision.Open(ctx, cfg.RepoRoot, rev, opt)
	}
}

// oneBuildAtATime lets one call of build run at a time; a call waiting its
// turn gives up when its context ends.
func oneBuildAtATime(build revision.Builder) revision.Builder {
	sem := make(chan struct{}, 1)
	return func(ctx context.Context, tree string) (string, error) {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		defer func() { <-sem }()
		return build(ctx, tree)
	}
}
