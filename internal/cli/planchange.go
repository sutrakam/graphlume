package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/planchange"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
	"github.com/spf13/cobra"
)

func newPlanChangeCmd(g *Global) *cobra.Command {
	var (
		minConfStr string
		symbols    []string
		files      []string
	)

	cmd := &cobra.Command{
		Use:   "plan-change <symbol>",
		Short: "Plan refactoring steps, affected callers, and test verification gates",
		Long: `Generates a deterministic change blueprint for refactoring a symbol:
  - Resolves target definition and direct callers
  - Assesses risk score and blast radius
  - Discovers covering tests that must pass before and after changes
  - Produces an ordered, step-by-step execution plan with pre/post-conditions

Examples:
  graphlume plan-change updateStatus
  graphlume plan-change service.TransactionService --min-confidence high
  graphlume plan-change auth.Login --json

With --symbols (and --files), it is a dry run of an edit you are about to
make, across everything it names: the exact and high callers to update, the
routes the symbols serve or call, the tables and configuration keys the
planned code touches (names only), the policy rules governing the planned
files, sibling worktrees with uncommitted edits to them, and the smallest
test command. A planned target the index does not hold is reported as "not in
index (new, excluded, or misspelled)", not as an error.

  graphlume plan-change --symbols Charge,Refund --files billing/ledger.go`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if cmd.Flags().Changed("symbols") || cmd.Flags().Changed("files") {
				if len(args) > 0 || cmd.Flags().Changed("min-confidence") {
					return errors.New("a dry run takes --symbols and --files only: put the symbol in --symbols")
				}
				return runPlanEdit(cmd, g, symbols, files)
			}
			if len(args) != 1 {
				return errors.New("name the symbol to plan a change to, or pass --symbols for a dry run of an edit")
			}
			targetSymbol := args[0]

			db, err := openReadOnly(ctx, g.DBPath())
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()

			reg := registry.New(db)
			currentRun, err := reg.CurrentRun(ctx)
			if err != nil {
				return fmt.Errorf("read current index run: %w", err)
			}
			if currentRun == nil {
				return fmt.Errorf("index is empty: run 'graphlume index' first")
			}

			gr := graph.New(db)
			caps := capability.NewDeps(reg, gr)
			planner := planchange.NewPlanner(caps)

			minConf := model.ConfidenceMedium
			if minConfStr != "" {
				minConf = model.Confidence(minConfStr)
				if !minConf.Valid() {
					return fmt.Errorf("unknown confidence %q: use exact, high, medium, or low", minConfStr)
				}
			}

			plan, err := planner.Plan(ctx, currentRun.ID, targetSymbol, planchange.Options{
				MinConfidence: minConf,
			})
			if err != nil {
				return fmt.Errorf("plan change: %w", err)
			}

			if g.JSON {
				// The two fields a Plan keeps out of its own JSON, so the command
				// that prints the plan does not drop what the agent tool says.
				return emitJSON(cmd.OutOrStdout(), struct {
					*planchange.Plan
					RiskPartial string              `json:"risk_partial,omitempty"`
					ValueUse    capability.ValueUse `json:"value_use"`
				}{plan, plan.RiskPartial, plan.ValueUse})
			}

			// Human readable output
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "GraphLume Change Plan for %s (%s)\n", plan.Target.Name, plan.Target.Kind)
			fmt.Fprintf(out, "Location:      %s:%d\n", plan.Target.FilePath, plan.Target.Line)
			if plan.ValueUse.Any() {
				// The same doubt the agent tool leads with: a function passed as a
				// value is reached without a call edge.
				fmt.Fprintf(out, "INCOMPLETE:    %s.\n", plan.ValueUse.Lead())
			}
			switch {
			case plan.RiskLevel == impact.LevelUnknown:
				fmt.Fprintf(out, "Risk Level:    UNKNOWN: %s.\n", strings.TrimSuffix(plan.RiskUndetermined, "."))
				fmt.Fprintln(out, "               The callers below are the ones the index could bind, not all of them.")
			case plan.RiskUndetermined != "":
				why := "counts only the callers that were bound"
				if plan.RiskPartial != "" {
					why += "; " + plan.RiskPartial
				}
				fmt.Fprintf(out, "Risk Level:    %s or higher (Score: %d/100 %s)\n",
					strings.ToUpper(plan.RiskLevel), plan.RiskScore, why)
			case plan.RiskPartial != "":
				fmt.Fprintf(out, "Risk Level:    %s or higher (Score: %d/100; %s)\n",
					strings.ToUpper(plan.RiskLevel), plan.RiskScore, plan.RiskPartial)
			default:
				fmt.Fprintf(out, "Risk Level:    %s (Score: %d/100)\n", strings.ToUpper(plan.RiskLevel), plan.RiskScore)
			}
			fmt.Fprintf(out, "Blast Radius:  %d direct caller(s), %d total reached\n\n", plan.DirectCallers, plan.TotalCallers)

			fmt.Fprintln(out, "Preconditions:")
			for _, pre := range plan.Preconditions {
				fmt.Fprintf(out, "  [ ] %s\n", pre)
			}
			fmt.Fprintln(out)

			fmt.Fprintln(out, "Execution Sequence:")
			for _, step := range plan.Steps {
				loc := ""
				if step.Path != "" {
					loc = fmt.Sprintf(" [%s]", step.Path)
				}
				fmt.Fprintf(out, "  Step %d: %s%s\n", step.Order, step.Description, loc)
				if step.Command != "" {
					fmt.Fprintf(out, "          Run: `%s`\n", step.Command)
				}
			}
			fmt.Fprintln(out)

			fmt.Fprintln(out, "Postconditions:")
			for _, post := range plan.Postconditions {
				fmt.Fprintf(out, "  [ ] %s\n", post)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&minConfStr, "min-confidence", "medium", "Lowest confidence edge to walk (exact, high, medium, low)")
	cmd.Flags().StringSliceVar(&symbols, "symbols", nil, "dry run: comma-separated symbols the edit will change")
	cmd.Flags().StringSliceVar(&files, "files", nil, "dry run: comma-separated files the edit will change, relative to the project root")
	return cmd
}

// runPlanEdit is plan-change's dry run of a planned edit.
func runPlanEdit(cmd *cobra.Command, g *Global, symbols, files []string) error {
	ctx := cmd.Context()
	s, err := openQuery(ctx, g)
	if err != nil {
		return err
	}
	defer s.close()
	root := g.Config().RepoRoot
	rep, err := planchange.PlanEdit(ctx, capability.NewDeps(s.reg, graph.NewForRun(s.db, s.runID)), s.runID, planchange.DryRunRequest{
		Symbols:   symbols,
		Files:     files,
		Data:      s.reg,
		Policy:    g.Config().Policy,
		Siblings:  acquiregit.SiblingWorktreeEdits(ctx, root),
		Workspace: tests.RootWorkspace(root),
	})
	if err != nil {
		return err
	}
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), struct {
			IndexRevision int64 `json:"index_revision"`
			planchange.DryRun
		}{s.runID, rep})
	}
	writePlanEdit(cmd.OutOrStdout(), rep)
	return nil
}

func writePlanEdit(out io.Writer, rep planchange.DryRun) {
	fmt.Fprintf(out, "Dry run of %d planned symbol(s) in %d planned file(s).\n", len(rep.Symbols), len(rep.Files))
	for _, m := range rep.Missing {
		fmt.Fprintf(out, "  %s (%s): %s\n", m.Target, m.Kind, m.Reason)
	}
	for _, a := range rep.Ambiguous {
		fmt.Fprintf(out, "  %s names several definitions; plan one of:\n    %s\n", a.Target, strings.Join(a.Candidates, "\n    "))
	}
	for _, ps := range rep.Symbols {
		fmt.Fprintf(out, "\n%s (%s:%d): %d exact or high caller(s) to update", ps.Target.Name, ps.Target.FilePath, ps.Target.Line, len(ps.Callers))
		if ps.BelowHigh > 0 {
			fmt.Fprintf(out, "; %d more at medium or low ('graphlume impact --enumerate %s')", ps.BelowHigh, ps.Target.FQN)
		}
		fmt.Fprintln(out)
		for _, c := range ps.Callers {
			fmt.Fprintf(out, "  %s:%d  %s  %s %s\n", c.File, c.Line, c.Caller.Name, c.Via, c.Confidence)
		}
		if ps.Unlisted > 0 {
			fmt.Fprintf(out, "  %d reference(s) spelled like it are bound to nothing, so no caller list carries them.\n", ps.Unlisted)
		}
	}
	section := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(out, "\n%s:\n", title)
		for _, l := range lines {
			fmt.Fprintf(out, "  %s\n", l)
		}
	}
	var lines []string
	for _, c := range rep.Contracts {
		lines = append(lines, fmt.Sprintf("%s %s %s (%s:%d)", c.Symbol, c.Role, c.Route, c.Path, c.Line))
	}
	section("Routes", lines)
	lines = nil
	for _, t := range rep.Tables {
		lines = append(lines, fmt.Sprintf("%s %s (%s:%d)", t.Access, t.Name, t.Path, t.Line))
	}
	section("Tables", lines)
	lines = nil
	for _, k := range rep.ConfigKeys {
		lines = append(lines, fmt.Sprintf("%s, read by %s (%s:%d); the value is never read", k.Name, k.Access, k.Path, k.Line))
	}
	section("Configuration keys", lines)
	lines = nil
	for _, l := range rep.PolicyRules {
		lines = append(lines, l.Line)
	}
	section("Policy rules governing the planned files", lines)
	lines = nil
	for _, o := range rep.SiblingConflicts {
		lines = append(lines, o.Advisory())
	}
	if rep.SiblingsSkipped != "" {
		lines = append(lines, "worktree check incomplete: "+rep.SiblingsSkipped+"; edits in the worktrees not checked are unknown, not absent")
	}
	section("Sibling worktrees", lines)
	writeTestPlan(out, rep.TestPlan)
	if len(rep.Unknowns) > 0 {
		fmt.Fprintln(out)
		for _, u := range rep.Unknowns {
			fmt.Fprintln(out, u)
		}
	}
}
