package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/missed"
	"github.com/satyendrakumarsingh/graphlume/internal/compat"
	"github.com/satyendrakumarsingh/graphlume/internal/proofsource"
	"github.com/satyendrakumarsingh/graphlume/internal/report"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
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
		Long: `Turns the --json output of arch, missed, impact, verify and hotspots into CI
artefacts.

  graphlume --json arch   > arch.json
  graphlume --json blindspots > missed.json
  graphlume --json impact --base origin/main --head HEAD > impact.json
  graphlume --json verify --base origin/main > verify.json
  graphlume --json hotspots > hotspots.json

  graphlume report sarif --arch arch.json --blindspots missed.json --out graphlume.sarif
  graphlume report pr --impact impact.json --verify verify.json --hotspots hotspots.json \
    --arch arch.json --blindspots missed.json --out comment.md

The comment states verify's findings as raw factors: broken callers by the
confidence of the call, new table writes, new configuration key names,
untested changed symbols, changed hotspots (commits, size, symbols, inbound
relationships; never the score), policy and credential-file findings, and the
commands that run the tests found. Nothing is scored, and nothing is asked of
the index, the network or a model: the files are the whole input.

An input you do not pass is reported as "not run", never as zero findings.`,
	}
	cmd.AddCommand(newReportSARIFCmd(), newReportPRCmd())
	return cmd
}

type reportInputs struct {
	impactPath, missedPath, archPath string
	verifyPath, hotspotsPath         string
	verdictPath, compatPath          string
	overlapPath                      string
}

// bind registers the input flags. The change inputs (impact, verify,
// hotspots) belong to the pull-request comment only.
func (in *reportInputs) bind(cmd *cobra.Command, withChange bool) {
	if withChange {
		cmd.Flags().StringVar(&in.impactPath, "impact", "", "output of 'graphlume --json impact'")
		cmd.Flags().StringVar(&in.verifyPath, "verify", "", "output of 'graphlume --json verify'")
		cmd.Flags().StringVar(&in.verdictPath, "verdict", "", "output of 'graphlume --json pr-impact' (its verdict is shown at the top)")
		cmd.Flags().StringVar(&in.compatPath, "compat", "", "output of 'graphlume --json compat'")
		cmd.Flags().StringVar(&in.hotspotsPath, "hotspots", "", "output of 'graphlume --json hotspots'")
		cmd.Flags().StringVar(&in.overlapPath, "overlap", "", "output of 'graphlume --json overlap' (other pull requests that change the same symbols)")
	}
	cmd.Flags().StringVar(&in.missedPath, "blindspots", "", "output of 'graphlume --json blindspots'")
	cmd.Flags().StringVar(&in.archPath, "arch", "", "output of 'graphlume --json arch'")
}

func (in *reportInputs) load() (report.PRInput, error) {
	var pr report.PRInput
	if in.impactPath == "" && in.missedPath == "" && in.archPath == "" && in.verifyPath == "" && in.hotspotsPath == "" && in.compatPath == "" && in.verdictPath == "" && in.overlapPath == "" {
		return pr, errors.New("pass at least one of --impact, --verify, --verdict, --hotspots, --compat, --overlap, --blindspots, --arch")
	}
	if in.impactPath != "" {
		// impact --json prints impact-summary/2 (seeds under files), --detail
		// prints every seed's report, and files saved before summary/2 hold a
		// flat seeds array: DecodeDiffJSON reads all three.
		var raw json.RawMessage
		if err := readJSONFile(in.impactPath, "base_rev", &raw); err != nil {
			return pr, err
		}
		rep, _, err := impact.DecodeDiffJSON(raw)
		if err != nil {
			return pr, fmt.Errorf("parse %s: %w", in.impactPath, err)
		}
		pr.Impact = &rep
	}
	if in.verifyPath != "" {
		pr.Verify = &report.VerifyInput{}
		if err := readJSONFile(in.verifyPath, "disposition", pr.Verify); err != nil {
			return pr, err
		}
	}
	if in.verdictPath != "" {
		var wrapped struct {
			Verdict report.Verdict `json:"verdict"`
		}
		if err := readJSONFile(in.verdictPath, "verdict", &wrapped); err != nil {
			return pr, err
		}
		pr.Verdict = &wrapped.Verdict
	}
	if in.hotspotsPath != "" {
		pr.Hotspots = &hotspots.Report{}
		if err := readJSONFile(in.hotspotsPath, "hotspots", pr.Hotspots); err != nil {
			return pr, err
		}
	}
	if in.compatPath != "" {
		pr.Compat = &compat.Report{}
		if err := readJSONFile(in.compatPath, "verdict", pr.Compat); err != nil {
			return pr, err
		}
	}
	if in.overlapPath != "" {
		pr.Overlap = &report.OverlapReport{}
		if err := readJSONFile(in.overlapPath, "overlaps", pr.Overlap); err != nil {
			return pr, err
		}
	}
	if pr.Verdict != nil && pr.Compat != nil {
		// The saved verdict did not see compat: a break withholds APPROVE.
		v := report.ApplyCompat(*pr.Verdict, pr.Compat)
		pr.Verdict = &v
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
			if wd, err := os.Getwd(); err == nil {
				if rec, ok := proofsource.Load(filepath.Join(wd, IndexDir)); ok {
					opts = append(opts, report.WithProofSource(rec.Label()))
				}
			}
			data, err := json.MarshalIndent(report.BuildSARIF(Version, findings, opts...), "", "  ")
			if err != nil {
				return fmt.Errorf("encode SARIF: %w", err)
			}
			return writeOutput(cmd, out, append(data, '\n'))
		},
	}
	in.bind(cmd, false)
	cmd.Flags().StringVarP(&out, "out", "o", "-", "output file, or - for stdout")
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
		// The comment is Markdown, so --json is refused rather than answered
		// with text a script cannot parse; ci check --format json is the JSON
		// form of the same report.
		Annotations: map[string]string{textOnlyOutput: "true"},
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
	cmd.Flags().StringVarP(&out, "out", "o", "-", "output file, or - for stdout")
	cmd.Flags().IntVar(&maxRows, "max-rows", report.DefaultPRRows, "rows per table before the rest are counted")
	return cmd
}

// maxReportInputBytes bounds one JSON input of a report; a larger file is
// refused, not read.
const maxReportInputBytes = 64 << 20

// readJSONFile decodes path into v after checking that it carries requiredKey.
// A file handed to the wrong flag would otherwise decode to an all-zero value
// and render as a clean result.
func readJSONFile(path, requiredKey string, v any) error {
	data, err := security.ReadRegularFile(filepath.Clean(path), maxReportInputBytes)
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
