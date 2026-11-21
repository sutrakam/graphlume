package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/missed"
	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

// `graphlume report`: CI artefacts rendered from other commands' --json output.
//
// It reads files rather than the index on purpose. CI already runs `arch`,
// `missed` and `impact`; re-running them here would produce a second answer
// that could disagree with the one the gate enforced.
func newReportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Render SARIF or a pull-request comment from other commands' --json output",
		Long: `Turns the --json output of arch, missed and impact into CI artefacts.

  graphlume --json arch   > arch.json
  graphlume --json blindspots > missed.json
  graphlume --json impact --base origin/main --head HEAD > impact.json

  graphlume report sarif --arch arch.json --blindspots missed.json --out graphlume.sarif
  graphlume report pr --impact impact.json --arch arch.json --blindspots missed.json --out comment.md

An input you do not pass is reported as "not run", never as zero findings.`,
	}
	cmd.AddCommand(newReportSARIFCmd(), newReportPRCmd())
	return cmd
}

type reportInputs struct {
	impactPath, missedPath, archPath string
}

func (in *reportInputs) bind(cmd *cobra.Command, withImpact bool) {
	if withImpact {
		cmd.Flags().StringVar(&in.impactPath, "impact", "", "output of 'graphlume --json impact'")
	}
	cmd.Flags().StringVar(&in.missedPath, "blindspots", "", "output of 'graphlume --json blindspots'")
	cmd.Flags().StringVar(&in.archPath, "arch", "", "output of 'graphlume --json arch'")
}

func (in *reportInputs) load() (report.PRInput, error) {
	var pr report.PRInput
	if in.impactPath == "" && in.missedPath == "" && in.archPath == "" {
		return pr, errors.New("pass at least one of --impact, --blindspots, --arch")
	}
	if in.impactPath != "" {
		pr.Impact = &impact.DiffReport{}
		if err := readJSONFile(in.impactPath, "base_rev", pr.Impact); err != nil {
			return pr, err
		}
	}
	if in.missedPath != "" {
		pr.Missed = &missed.Report{}
		if err := readJSONFile(in.missedPath, "blindspots", pr.Missed); err != nil {
			return pr, err
		}
	}
	if in.archPath != "" {
		// arch --json embeds the Report beside architecture_declared.
		var wrapped struct {
			Declared bool `json:"architecture_declared"`
			architecture.Report
		}
		if err := readJSONFile(in.archPath, "architecture_declared", &wrapped); err != nil {
			return pr, err
		}
		// An undeclared architecture was not checked: report it as "not run"
		// rather than as a clean pass with zero violations.
		if wrapped.Declared {
			pr.Arch = &wrapped.Report
		}
	}
	return pr, nil
}

func newReportSARIFCmd() *cobra.Command {
	var (
		in         reportInputs
		out        string
		pathPrefix string
	)
	cmd := &cobra.Command{
		Use:   "sarif",
		Short: "Write blindspots and architecture violations as one SARIF 2.1.0 run",
		RunE: func(cmd *cobra.Command, _ []string) error {
			pr, err := in.load()
			if err != nil {
				return err
			}
			var findings []report.Finding
			if pr.Missed != nil {
				findings = append(findings, report.FromBlindspots(pr.Missed.Blindspots)...)
			}
			if pr.Arch != nil {
				findings = append(findings, report.FromViolations(pr.Arch.Violations)...)
				findings = append(findings, report.FromDataViolations(pr.Arch.DataViolations)...)
			}
			var opts []report.SARIFOption
			if pathPrefix != "" {
				opts = append(opts, report.WithPathPrefix(pathPrefix))
			}
			data, err := json.MarshalIndent(report.BuildSARIF(Version, findings, opts...), "", "  ")
			if err != nil {
				return fmt.Errorf("encode SARIF: %w", err)
			}
			return writeOutput(cmd, out, append(data, '\n'))
		},
	}
	in.bind(cmd, false)
	cmd.Flags().StringVar(&out, "out", "-", "output file, or - for stdout")
	cmd.Flags().StringVar(&pathPrefix, "path-prefix", "", "prefix joined onto every file path, for an index built from a subdirectory of the repository")
	return cmd
}

func newReportPRCmd() *cobra.Command {
	var (
		in      reportInputs
		out     string
		maxRows int
	)
	cmd := &cobra.Command{
		Use:   "pr",
		Short: "Render the pull-request comment (Markdown, with a sticky marker)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			pr, err := in.load()
			if err != nil {
				return err
			}
			pr.MaxRows = maxRows
			return writeOutput(cmd, out, []byte(report.RenderPR(pr)))
		},
	}
	in.bind(cmd, true)
	cmd.Flags().StringVar(&out, "out", "-", "output file, or - for stdout")
	cmd.Flags().IntVar(&maxRows, "max-rows", report.DefaultPRRows, "rows per table before the rest are counted")
	return cmd
}

// readJSONFile decodes path into v after checking that it carries requiredKey.
// A file handed to the wrong flag would otherwise decode to an all-zero value
// and render as a clean result.
func readJSONFile(path, requiredKey string, v any) error {
	data, err := os.ReadFile(filepath.Clean(path)) //nolint:gosec // explicit CLI argument naming a report file
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if _, ok := keys[requiredKey]; !ok {
		return fmt.Errorf("%s does not look like 'graphlume --json <cmd>' output (missing %q)", path, requiredKey)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func writeOutput(cmd *cobra.Command, path string, data []byte) error {
	if path == "" || path == "-" {
		if _, err := cmd.OutOrStdout().Write(data); err != nil {
			return fmt.Errorf("write stdout: %w", err)
		}
		return nil
	}
	if err := os.WriteFile(filepath.Clean(path), data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
