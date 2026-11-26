package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/dx"
	"github.com/spf13/cobra"
)

func newScopeCmd(g *Global) *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "scope <task>",
		Short: "Generate a pre-coding scoping brief for a task or issue",
		Long: `Deterministic pre-coding scoping: combines entity extraction, risk tier,
repo conventions, negative context ('do_not_read') guardrails, and recommended tests.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			taskText := args[0]

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			files, err := s.reg.Files(ctx, s.runID)
			if err != nil {
				return fmt.Errorf("read files: %w", err)
			}

			candidatePaths := make([]string, len(files))
			for i, f := range files {
				candidatePaths[i] = f.Path
			}

			brief := dx.ScopeTask(dx.ScopeOptions{
				Task:           taskText,
				CandidateFiles: candidatePaths,
			})

			if jsonOut {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(brief)
			}

			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "# Scope Brief: %s\n", taskText)
			fmt.Fprintf(w, "Risk Tier: %s\n\n", strings.ToUpper(brief.RiskTier))

			fmt.Fprintf(w, "## Entry Files (%d)\n", len(brief.EntryFiles))
			for _, ef := range brief.EntryFiles {
				fmt.Fprintf(w, "- %s\n", ef)
			}

			if len(brief.DoNotRead) > 0 {
				fmt.Fprintf(w, "\n## Do Not Read (%d)\n", len(brief.DoNotRead))
				for _, dnr := range brief.DoNotRead {
					fmt.Fprintf(w, "- %s\n", dnr)
				}
			}

			if len(brief.Conventions) > 0 {
				fmt.Fprintf(w, "\n## Mined Conventions (%d)\n", len(brief.Conventions))
				for _, c := range brief.Conventions {
					fmt.Fprintf(w, "- %s\n", c)
				}
			}

			if len(brief.RecommendedTests) > 0 {
				fmt.Fprintf(w, "\n## Recommended Verification Tests (%d)\n", len(brief.RecommendedTests))
				for _, t := range brief.RecommendedTests {
					fmt.Fprintf(w, "- %s\n", t)
				}
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output scoping brief as JSON")
	return cmd
}
