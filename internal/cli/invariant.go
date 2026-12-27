package cli

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strings"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/spf13/cobra"
)

func newInvariantCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invariant",
		Short: "Manage graph-anchored architectural invariants",
		Long: `Manages human-approved architectural invariants anchored to stable graph
keys (repo, module, file, or file::symbol). Approved invariants are injected
just-in-time into MCP responses for matching targets.`,
	}
	cmd.AddCommand(
		newInvariantAddCmd(g),
		newInvariantApproveCmd(g),
		newInvariantRejectCmd(g),
		newInvariantReviewCmd(g),
		newInvariantListCmd(g),
		newInvariantExportCmd(g),
		newInvariantImportCmd(g),
		newInvariantRemoveCmd(g),
	)
	return cmd
}

func currentHumanActor() string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		return "human:" + u.Username
	}
	return "human:cli"
}

func inferTargetKind(target string) string {
	if target == "*" || target == "repo" {
		return registry.TargetRepo
	}
	if strings.Contains(target, "::") {
		return registry.TargetSymbol
	}
	if strings.HasSuffix(target, "/*") || strings.HasSuffix(target, "/") {
		return registry.TargetModule
	}
	return registry.TargetFile
}

func newInvariantAddCmd(g *Global) *cobra.Command {
	var target, kind, title, body, severity string
	var pending bool

	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a graph-anchored invariant (approved immediately by human CLI)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)

			if kind == "" {
				kind = inferTargetKind(target)
			}
			actor := currentHumanActor()
			status := registry.StatusApproved
			approvedBy := actor
			if pending {
				status = registry.StatusPending
				approvedBy = ""
			}
			var astHash string
			if kind == registry.TargetSymbol {
				astHash, _ = reg.ComputeSymbolASTHash(ctx, cfg.RepoRoot, target)
			}
			sha, _ := acquiregit.ResolveHeadSHA(ctx, cfg.RepoRoot)

			inv, err := reg.AddInvariant(ctx, registry.Invariant{
				TargetKind:      kind,
				TargetKey:       target,
				Title:           title,
				Body:            body,
				Severity:        severity,
				Status:          status,
				ProposedBy:      actor,
				ApprovedBy:      approvedBy,
				SourceCommit:    sha,
				AnchoredASTHash: astHash,
			})
			if err != nil {
				return err
			}
			if kind == registry.TargetSymbol && status == registry.StatusApproved {
				_ = reg.AnchorInvariant(ctx, cfg.RepoRoot, inv.ID)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), inv)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s [%s] %s (%s: %s) — %s\n",
				inv.ID, inv.Status, inv.Severity, inv.TargetKind, inv.TargetKey, inv.Title)
			return nil
		},
	}
	cmd.Flags().StringVar(&target, "target", "", "target key (e.g. internal/pay/pack.go::PackMessage, internal/pay/*, or *)")
	cmd.Flags().StringVar(&kind, "kind", "", "target kind: repo, module, file, or symbol (inferred if omitted)")
	cmd.Flags().StringVar(&title, "title", "", "short 1-line summary (<= 120 chars)")
	cmd.Flags().StringVar(&body, "body", "", "concise constraint or gotcha (<= 500 chars)")
	cmd.Flags().StringVar(&severity, "severity", registry.SeverityWarn, "severity: info, warn, or block")
	cmd.Flags().BoolVar(&pending, "pending", false, "create as pending instead of immediately approved")
	_ = cmd.MarkFlagRequired("target")
	_ = cmd.MarkFlagRequired("title")
	_ = cmd.MarkFlagRequired("body")
	return cmd
}

func newInvariantApproveCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "approve <id>",
		Short: "Approve a pending or stale invariant for MCP delivery",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)

			inv, err := reg.GetInvariant(ctx, args[0])
			if err != nil {
				return err
			}
			var astHash string
			if inv.TargetKind == registry.TargetSymbol {
				astHash, _ = reg.ComputeSymbolASTHash(ctx, cfg.RepoRoot, inv.TargetKey)
			}
			if err := reg.ApproveInvariant(ctx, args[0], currentHumanActor(), astHash); err != nil {
				return err
			}
			_ = reg.AnchorInvariant(ctx, cfg.RepoRoot, args[0])
			inv, _ = reg.GetInvariant(ctx, args[0])
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), inv)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "approved %s (%s: %s)\n", inv.ID, inv.TargetKind, inv.TargetKey)
			return nil
		},
	}
}

func newInvariantRejectCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "reject <id>",
		Short: "Reject a pending or stale invariant",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			db, err := openWritable(ctx, g, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			if err := reg.RejectInvariant(ctx, args[0]); err != nil {
				return err
			}
			if g.JSON {
				inv, _ := reg.GetInvariant(ctx, args[0])
				return emitJSON(cmd.OutOrStdout(), inv)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "rejected %s\n", args[0])
			return nil
		},
	}
}

func newInvariantReviewCmd(g *Global) *cobra.Command {
	var status string
	var approveID string
	var rejectID string

	cmd := &cobra.Command{
		Use:   "review",
		Short: "Review pending and stale invariants awaiting human approval",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			var db *store.DB
			var err error
			if approveID != "" || rejectID != "" {
				db, err = openWritable(ctx, g, g.DBPath())
			} else if _, serr := os.Stat(g.DBPath()); errors.Is(serr, os.ErrNotExist) {
				err = errNoIndex(g.DBPath())
			} else {
				db, err = openReadOnly(ctx, g.DBPath()) // a list changes nothing
			}
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)

			if approveID != "" {
				inv, err := reg.GetInvariant(ctx, approveID)
				if err != nil {
					return err
				}
				var astHash string
				if inv.TargetKind == registry.TargetSymbol {
					astHash, _ = reg.ComputeSymbolASTHash(ctx, cfg.RepoRoot, inv.TargetKey)
				}
				if err := reg.ApproveInvariant(ctx, approveID, currentHumanActor(), astHash); err != nil {
					return err
				}
				_ = reg.AnchorInvariant(ctx, cfg.RepoRoot, approveID)
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "approved %s\n", approveID)
				return nil
			}
			if rejectID != "" {
				if err := reg.RejectInvariant(ctx, rejectID); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "rejected %s\n", rejectID)
				return nil
			}

			var items []registry.Invariant
			if status == "" || status == "review" {
				p, err := reg.ListInvariants(ctx, registry.StatusPending, "")
				if err != nil {
					return err
				}
				s, err := reg.ListInvariants(ctx, registry.StatusStale, "")
				if err != nil {
					return err
				}
				items = append(p, s...)
			} else {
				var err error
				items, err = reg.ListInvariants(ctx, status, "")
				if err != nil {
					return err
				}
			}
			if g.JSON {
				if items == nil {
					items = []registry.Invariant{}
				}
				return emitJSON(cmd.OutOrStdout(), items)
			}
			u := NewUI(cmd.OutOrStdout())
			if len(items) == 0 {
				u.Info("No pending or stale invariants to review.")
				return nil
			}
			u.Header(fmt.Sprintf("Invariant Review Queue (%d item(s))", len(items)))
			for _, inv := range items {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  %s %s [%s/%s] %s (%s)\n    %s\n",
					u.StateDot(inv.Status), inv.ID, u.SeverityBadge(inv.Severity), inv.Status, inv.TargetKey, inv.ProposedBy, inv.Title)
				u.Hint("%s", inv.Body)
				u.Hint("approve: graphlume invariant approve %s", inv.ID)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&status, "status", "review", "filter queue: review (pending+stale), pending, stale, or all")
	cmd.Flags().StringVar(&approveID, "approve", "", "approve the given invariant ID")
	cmd.Flags().StringVar(&rejectID, "reject", "", "reject the given invariant ID")
	return cmd
}

func newInvariantListCmd(g *Global) *cobra.Command {
	var status, target string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List invariants",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			db, err := openReadOnly(ctx, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()
			reg := registry.New(db)
			items, err := reg.ListInvariants(ctx, status, target)
			if err != nil {
				return err
			}
			if g.JSON {
				if items == nil {
					items = []registry.Invariant{}
				}
				return emitJSON(cmd.OutOrStdout(), items)
			}
			if len(items) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No invariants found.")
				return nil
			}
			for _, inv := range items {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s [%s/%s] %s — %s\n",
					inv.ID, inv.Status, inv.Severity, inv.TargetKey, inv.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&status, "status", "approved", "filter status: approved, pending, stale, rejected, or all")
	cmd.Flags().StringVar(&target, "target", "", "filter by exact target_key")
	return cmd
}
