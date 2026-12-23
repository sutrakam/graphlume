package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/diffguard"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/report"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/spf13/cobra"
)

func newGuardCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "guard",
		Short: "Run structural AST and graph anti-slop checks on code changes",
		Long: `Runs tree-sitter AST and call-graph structural checks over changed files
to catch assertion erosion, test weakening, silent error swallowing, uncovered
blast radius, and architectural boundary violations.`,
	}
	cmd.AddCommand(newGuardDiffCmd(g))
	return cmd
}

type guardDiffOutput struct {
	Base         string              `json:"base"`
	FilesChecked int                 `json:"files_checked"`
	BlockCount   int                 `json:"block_count"`
	WarnCount    int                 `json:"warn_count"`
	Findings     []diffguard.Finding `json:"findings"`
	// Skipped lists changed files that were not checked, and why.
	Skipped []guardSkip `json:"skipped,omitempty"`
}

// guardSkip is a changed file guard diff did not check.
type guardSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// guardSkipUnsupported is the reason for a file in a language diffguard has
// no queries for (anything but Go, Python, JavaScript, TypeScript and Java).
const guardSkipUnsupported = "unsupported language"

// guardSkipLine is the text output's note on skipped files, at most ten
// named.
func guardSkipLine(skipped []guardSkip) string {
	names := make([]string, 0, min(len(skipped), 10))
	for _, s := range skipped[:min(len(skipped), 10)] {
		names = append(names, s.Path)
	}
	line := "  skipped: " + guardSkipUnsupported + ": " + strings.Join(names, ", ")
	if n := len(skipped) - len(names); n > 0 {
		line += fmt.Sprintf(" and %d more", n)
	}
	return line + "\n"
}

func newGuardDiffCmd(g *Global) *cobra.Command {
	var base string
	var format string
	var threshold int

	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Check working-tree changes against a base revision using tree-sitter ASTs",
		Long: `Parses the before (base ref) and after (working tree) versions of every
changed file into tree-sitter ASTs, aligns modified functions by name, and runs
structural anti-slop and boundary checks.

Exits 2 if any blocking finding is detected.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if format == "" {
				if g.JSON {
					format = "json"
				} else {
					format = "text"
				}
			}
			switch format {
			case "text", "json", "sarif":
			default:
				return fmt.Errorf("--format %q: want text, json, or sarif", format)
			}

			findings, checked, skipped, err := collectGuardFindings(ctx, g, base, "", threshold)
			if err != nil {
				return err
			}
			blockCount, warnCount := 0, 0
			for _, f := range findings {
				if f.Severity == diffguard.SeverityBlock {
					blockCount++
				} else {
					warnCount++
				}
			}

			out := cmd.OutOrStdout()
			switch format {
			case "json":
				if findings == nil {
					findings = []diffguard.Finding{}
				}
				if err := emitJSON(out, guardDiffOutput{
					Base:         base,
					FilesChecked: checked,
					BlockCount:   blockCount,
					WarnCount:    warnCount,
					Findings:     findings,
					Skipped:      skipped,
				}); err != nil {
					return err
				}
			case "sarif":
				rf := make([]report.Finding, 0, len(findings))
				for _, f := range findings {
					sev := "medium"
					if f.Severity == diffguard.SeverityBlock {
						sev = "high"
					}
					rf = append(rf, report.Finding{
						RuleID:          f.RuleID,
						RuleDescription: f.RuleID,
						Severity:        sev,
						Message:         f.Message,
						Path:            f.FilePath,
						Line:            f.Line,
						Confidence:      "high",
					})
				}
				if err := emitStandardJSON(out, report.BuildSARIF(Version, rf)); err != nil {
					return err
				}
			default:
				u := NewUI(out)
				if len(findings) == 0 {
					u.Success("AST Diff Guard (%s): %d file(s) checked, 0 findings", base, checked)
				} else {
					u.Header(fmt.Sprintf("AST Diff Guard · base %s (%d file(s) checked)", base, checked))
					for _, f := range findings {
						_, _ = fmt.Fprintf(out, "  %s  %s  %s:%d — %s\n",
							u.SeverityBadge(f.Severity), f.RuleID, f.FilePath, f.Line, f.Message)
					}
					u.Error("Guard summary: %d block, %d warn", blockCount, warnCount)
				}
				if len(skipped) > 0 {
					_, _ = fmt.Fprint(out, guardSkipLine(skipped))
				}
			}

			if blockCount > 0 {
				return &ExitCodeError{
					Code: exitCodeVerdict, Legacy: 2,
					Err: fmt.Errorf("guard diff found %d blocking issue(s)", blockCount),
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "HEAD", "base git revision to compare against")
	cmd.Flags().StringVar(&format, "format", "", "output format: text, json, or sarif")
	cmd.Flags().IntVar(&threshold, "threshold", 5, "caller in-degree threshold for AST004 uncovered blast-radius warnings")
	return cmd
}

func boundaryRulesFromConfig(cfg config.Config) []diffguard.BoundaryRule {
	var out []diffguard.BoundaryRule
	for _, r := range cfg.Policy.ForbidEdge {
		if r.From != "" && r.To != "" {
			name := r.Name
			if name == "" {
				name = r.From + "->" + r.To
			}
			out = append(out, diffguard.BoundaryRule{
				Name:         name,
				FromPrefix:   r.From,
				ForbidImport: r.To,
			})
		}
	}
	return out
}

func checkIndexBlastRadius(ctx context.Context, dbPath string, modifiedFiles map[string]bool, threshold int) []diffguard.Finding {
	if len(modifiedFiles) == 0 || dbPath == "" {
		return nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()

	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return nil
	}
	deps := capability.Deps{Graph: graph.New(db), Registry: reg}

	var blasts []diffguard.SymbolBlast
	for path := range modifiedFiles {
		rows, err := db.QueryContext(ctx, `
			SELECT s.id, s.name, s.start_line
			FROM symbols s
			JOIN files f ON f.id = s.file_id
			WHERE s.index_run_id = ? AND f.path = ? AND s.kind IN ('function', 'method')`,
			run.ID, path,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id int64
			var name string
			var line int
			if err := rows.Scan(&id, &name, &line); err != nil {
				continue
			}
			inDeg, err := symbolCallerCount(ctx, db, run.ID, id)
			if err != nil || inDeg < threshold {
				continue
			}
			var testFiles []string
			if td, err := tests.FindTests(ctx, deps, run.ID, name); err == nil {
				for _, t := range td.Tests {
					if t.FilePath != "" {
						testFiles = append(testFiles, t.FilePath)
					}
				}
			}
			blasts = append(blasts, diffguard.SymbolBlast{
				FilePath:        path,
				SymbolKey:       path + "::" + name,
				Line:            line,
				InDegree:        inDeg,
				LinkedTestFiles: testFiles,
			})
		}
		_ = rows.Close()
	}
	return diffguard.CheckBlastRadius(blasts, modifiedFiles, threshold)
}

// symbolCallerCount is the number of distinct symbols with a CALLS edge to id
// in the run: the in-degree the blast-radius check compares to its threshold.
func symbolCallerCount(ctx context.Context, db *store.DB, runID, id int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT src_id) FROM edges_v
		WHERE index_run_id = ? AND dst_id = ? AND kind = 'CALLS'`,
		runID, id,
	).Scan(&n)
	return n, err
}

// collectGuardFindings runs the structural checks over every changed file
// against base and returns the findings, the number of files checked and the
// changed files it skipped. It
// is shared by `guard diff` and `pr-impact`, so the verdict reads the same
// findings the guard command prints. head "" checks the working tree; a
// revision checks that commit's blobs, so a pull request fetched into a ref
// is checked as committed, whatever the checkout holds.
func collectGuardFindings(ctx context.Context, g *Global, base, head string, threshold int) ([]diffguard.Finding, int, []guardSkip, error) {
	cfg := g.Config()
	root := cfg.RepoRoot
	if root == "" {
		root = "."
	}
	var entries []acquiregit.StatusEntry
	var err error
	if head == "" {
		entries, err = acquiregit.ChangedPaths(ctx, root, base)
	} else {
		entries, err = acquiregit.ChangedPathsBetween(ctx, root, base, head)
	}
	if err != nil {
		return nil, 0, nil, fmt.Errorf("guard diff: %w", err)
	}

	var paths []string
	var skipped []guardSkip
	modifiedFiles := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.Deleted() {
			continue
		}
		clean := filepath.ToSlash(e.Path)
		if diffguard.DetectLanguage(clean) == "" {
			skipped = append(skipped, guardSkip{Path: clean, Reason: guardSkipUnsupported})
			continue
		}
		paths = append(paths, clean)
		modifiedFiles[clean] = true
	}

	baseBlobs, _ := acquiregit.BlobsAt(ctx, root, base, paths)
	boundaryRules := boundaryRulesFromConfig(cfg)
	eng := diffguard.NewEngine()
	rootDir, err := os.OpenRoot(root)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("guard diff: open root: %w", err)
	}
	defer func() { _ = rootDir.Close() }()

	var headBlobs map[string][]byte
	if head != "" {
		if headBlobs, err = acquiregit.BlobsAt(ctx, root, head, paths); err != nil {
			return nil, 0, nil, fmt.Errorf("guard diff: read %s: %w", head, err)
		}
	}

	var findings []diffguard.Finding
	for _, p := range paths {
		var headBytes []byte
		if head != "" {
			var ok bool
			if headBytes, ok = headBlobs[p]; !ok {
				continue
			}
		} else if headBytes, err = rootDir.ReadFile(filepath.FromSlash(p)); err != nil {
			continue
		}
		baseBytes := baseBlobs[p]
		f, err := eng.CheckFile(ctx, "", p, baseBytes, headBytes)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("guard diff %s: %w", p, err)
		}
		findings = append(findings, f...)

		if len(boundaryRules) > 0 {
			bf, err := eng.CheckBoundary(ctx, "", p, baseBytes, headBytes, boundaryRules)
			if err == nil {
				findings = append(findings, bf...)
			}
		}
	}

	if blast := checkIndexBlastRadius(ctx, g.DBPath(), modifiedFiles, threshold); len(blast) > 0 {
		findings = append(findings, blast...)
	}
	return findings, len(paths), skipped, nil
}
