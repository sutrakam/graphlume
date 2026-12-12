package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/declared"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

func newEdgeCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edge",
		Short: "Declare or dispute relationships the index gets wrong",
		Long: `Relationships a person knows and no parser can see are declared in
.graphlume/links.yml (links: from, to, kind, reason). They are stored as
source=declared at high confidence and labelled "declared" in answers, and go
stale, reported and not written, when an endpoint disappears.

'edge dispute' records an edge as wrong: every edge between the two symbols is
hidden from answers, and the answer says it was disputed.`,
	}
	cmd.AddCommand(newEdgeDisputeCmd(g))
	return cmd
}

func newEdgeDisputeCmd(g *Global) *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:         "dispute <from> <to> --reason <text>",
		Short:       "Hide the edge from one symbol to another from answers",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Args:        cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(reason) == "" {
				return errors.New("--reason is required: say why the edge is wrong")
			}
			ctx := cmd.Context()
			cfg := g.Config()
			path := filepath.Join(cfg.RepoRoot, declared.Path)

			f, err := declared.Load(cfg.RepoRoot)
			if err != nil {
				return err
			}
			f = f.AddDispute(declared.Dispute{From: args[0], To: args[1], Reason: reason})
			data, err := f.Marshal()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return err
			}
			if err := writeFileAtomicMode(path, data, 0o644); err != nil {
				return err
			}

			// Apply to the current revision now, so the answer changes before
			// the next resolve.
			dbPath := g.DBPath()
			if _, err := os.Stat(dbPath); err != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Recorded in %s; no index yet, it applies at the next resolve.\n", declared.Path)
				return nil
			}
			unlock, err := lockIndexFair(ctx, dbPath, cfg.Freshness.Fair())
			if err != nil {
				return err
			}
			defer unlock()
			db, err := openWritable(ctx, g, dbPath)
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil {
				return fmt.Errorf("read current index revision: %w", err)
			}
			st, err := pipeline.BindDeclared(ctx, reg, run.ID, cfg.RepoRoot)
			if err != nil {
				return err
			}
			hidden := 0
			for _, d := range st.Disputed {
				if d.From == args[0] && d.To == args[1] {
					hidden = d.Hidden
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Disputed %s -> %s: %d edge(s) hidden. Recorded in %s.\n", args[0], args[1], hidden, declared.Path)
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the edge is wrong (required)")
	return cmd
}
