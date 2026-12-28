package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/tests"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/diffguard"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/report"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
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

// guardStaged, as the head of a check, is the index: what a commit made now
// would hold.
const guardStaged = "STAGED"

// guardWorkers is how many files are parsed at once: enough to answer while a
// commit waits, and no more than leaves the machine usable.
const guardWorkers = 4

// maxGuardFileBytes is the largest file of the working tree that is checked.
const maxGuardFileBytes = 8 << 20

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
	var staged bool

	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Check working-tree changes against a base revision using tree-sitter ASTs",
		Long: `Parses the before (base ref) and after (working tree) versions of every
changed file into tree-sitter ASTs, aligns modified functions by name, and runs
structural anti-slop and boundary checks. It also looks for credentials on the
lines added, and names the approved invariants the changed code is under.

--staged checks what is staged and nothing else, for a pre-commit hook.

Exits 1 if any blocking finding is detected.`,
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

			head := ""
			if staged {
				head = guardStaged
			}
			findings, checked, skipped, err := collectGuardFindings(ctx, g, base, head, threshold)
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
	cmd.Flags().BoolVar(&staged, "staged", false, "check what is staged, not the working tree")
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

// indexChecks are the checks that read the index: which changed functions
// many callers rest on with no linked test changed too, and which approved
// invariants the change is under. changed maps each changed file to the
// functions of it, true for those that changed; one it does not name may have
// changed, so nil means any of them. No index, or one that
// cannot be read, gives no finding.
func indexChecks(ctx context.Context, dbPath string, changed map[string]map[string]bool, threshold int) []diffguard.Finding {
	if len(changed) == 0 || dbPath == "" {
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
	return append(checkIndexBlastRadius(ctx, db, reg, run.ID, changed, threshold), checkInvariants(ctx, reg, changed)...)
}

// mayHaveChanged reports whether the change may touch a function the index
// holds. One the comparison did not see, in a form it does not read, counts as
// changed: a warning too many is better than one that is missing.
func mayHaveChanged(names map[string]bool, name string) bool {
	differs, seen := names[name]
	return differs || !seen
}

// checkIndexBlastRadius is the uncovered blast-radius check (AST004).
func checkIndexBlastRadius(ctx context.Context, db *store.DB, reg *registry.Registry, runID int64, changed map[string]map[string]bool, threshold int) []diffguard.Finding {
	modifiedFiles := make(map[string]bool, len(changed))
	var testFiles []string
	for p := range changed {
		modifiedFiles[p] = true
		if capability.IsTestPath(p) {
			testFiles = append(testFiles, p)
		}
	}
	sort.Strings(testFiles)
	// Read once, and only when a symbol is asked about: every definition of
	// every changed test file, which one read per symbol made most of the time
	// of a long branch.
	names := sync.OnceValue(func() []testFileNames { return readTestFileNames(ctx, reg, runID, testFiles) })

	type symbol struct {
		id   int64
		name string
		line int
	}
	var blasts []diffguard.SymbolBlast
	for path, funcs := range changed {
		if capability.IsTestPath(path) {
			continue
		}
		rows, err := db.QueryContext(ctx, `
			SELECT s.id, s.name, s.start_line
			FROM symbols s
			JOIN files f ON f.id = s.file_id
			WHERE s.index_run_id = ? AND f.path = ? AND s.kind IN ('function', 'method')`,
			runID, path,
		)
		if err != nil {
			continue
		}
		var syms []symbol
		for rows.Next() {
			var s symbol
			if rows.Scan(&s.id, &s.name, &s.line) == nil && mayHaveChanged(funcs, s.name) {
				syms = append(syms, s)
			}
		}
		_ = rows.Close()
		for _, s := range syms {
			inDeg, err := symbolCallerCount(ctx, db, runID, s.id)
			if err != nil || inDeg < threshold {
				continue
			}
			blasts = append(blasts, diffguard.SymbolBlast{
				FilePath: path, SymbolKey: path + "::" + s.name, Line: s.line, InDegree: inDeg,
				LinkedTestFiles: linkedTests(ctx, db, reg, runID, s.id, s.name, path, names()),
			})
		}
	}
	return diffguard.CheckBlastRadius(blasts, modifiedFiles, threshold)
}

// testFileNames is a changed test file and the names it defines that may be a
// test's, in lower case and with "test" cut from the front.
type testFileNames struct {
	path  string
	names []string
}

// readTestFileNames reads the names of files, in their order. Nil when the
// index cannot be read.
func readTestFileNames(ctx context.Context, reg *registry.Registry, runID int64, files []string) []testFileNames {
	if len(files) == 0 {
		return nil
	}
	defs, err := reg.DefinitionsInFiles(ctx, runID, files)
	if err != nil {
		return nil
	}
	out := make([]testFileNames, 0, len(files))
	for _, f := range files {
		t := testFileNames{path: f}
		if defs[f] != nil {
			for _, d := range defs[f].Symbols {
				if rest, ok := strings.CutPrefix(strings.ToLower(d.Name), "test"); ok {
					t.names = append(t.names, rest)
				}
			}
		}
		out = append(out, t)
	}
	return out
}

// linkedTests returns the first of the changed test files that covers a
// symbol, by the signals 'graphlume tests' uses: the file's name, a test's
// name, and calls that reach the symbol. It asks only about the test files the
// change touches, which is what the check turns on, so with none it reads
// nothing and never loads the index's symbols.
func linkedTests(ctx context.Context, db *store.DB, reg *registry.Registry, runID, id int64, name, path string, testFiles []testFileNames) []string {
	if len(testFiles) == 0 {
		return nil
	}
	touched := make(map[string]bool, len(testFiles))
	name = strings.ToLower(name)
	for _, tf := range testFiles {
		if capability.IsSiblingTestFile(path, tf.path) {
			return []string{tf.path}
		}
		touched[tf.path] = true
		for _, n := range tf.names {
			for _, prefix := range []string{"", "_"} {
				if rest, ok := strings.CutPrefix(n, prefix+name); ok && capability.ConventionalTestSuffix(rest) {
					return []string{tf.path}
				}
			}
		}
	}
	res, err := graph.New(db).Traverse(ctx, graph.Query{
		Deadline: graph.SoftDeadline(ctx), Roots: []int64{id}, Direction: graph.Incoming,
		Kinds:         []model.EdgeKind{model.EdgeCalls, model.EdgeInstantiates, model.EdgeReferences, model.EdgeTestedBy},
		MinConfidence: model.ConfidenceMedium, MaxDepth: tests.DefaultMaxDepth, MaxNodes: tests.DefaultMaxNodes,
	})
	if err != nil {
		return nil
	}
	ids := make([]int64, 0, len(res.Nodes))
	for _, n := range res.Nodes {
		ids = append(ids, n.SymbolID)
	}
	reached, err := reg.SymbolsByIDs(ctx, runID, ids)
	if err != nil {
		return nil
	}
	for _, s := range reached {
		if touched[s.FilePath] {
			return []string{s.FilePath}
		}
	}
	return nil
}

// guardInvariants is how many approved invariants one report repeats.
const guardInvariants = 10

// checkInvariants names the approved invariants the change is under (AST007):
// those of its files, their folders and the functions changed. Whether the
// change keeps one is for its author to say, so it is a warning.
func checkInvariants(ctx context.Context, reg *registry.Registry, changed map[string]map[string]bool) []diffguard.Finding {
	paths := make([]string, 0, len(changed))
	for p := range changed {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []diffguard.Finding
	seen := map[string]bool{}
	for _, p := range paths {
		keys := []string{""}
		for name, differs := range changed[p] {
			if differs {
				keys = append(keys, p+"::"+name)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			invs, err := reg.ApprovedInvariantsForTargets(ctx, p, key, registry.ModulePrefixesForFile(p), guardInvariants, 64<<10)
			if err != nil {
				return out
			}
			for _, inv := range invs {
				if seen[inv.ID] || len(out) == guardInvariants {
					continue
				}
				seen[inv.ID] = true
				out = append(out, diffguard.Finding{
					RuleID: diffguard.RuleInvariantInScope, Severity: diffguard.SeverityWarn, FilePath: p, SymbolKey: key,
					Message: fmt.Sprintf("an approved invariant covers this code (%s, %s): %s", inv.Severity, inv.TargetKey, inv.Title),
				})
			}
		}
	}
	return out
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
// is checked as committed, whatever the checkout holds; guardStaged checks
// what is staged.
func collectGuardFindings(ctx context.Context, g *Global, base, head string, threshold int) ([]diffguard.Finding, int, []guardSkip, error) {
	cfg := g.Config()
	root := cfg.RepoRoot
	if root == "" {
		root = "."
	}
	var entries []acquiregit.StatusEntry
	var err error
	headRev := head
	switch head {
	case "":
		entries, err = acquiregit.ChangedPaths(ctx, root, base)
	case guardStaged:
		headRev = ""
		entries, err = acquiregit.StagedPaths(ctx, root, base)
	default:
		entries, err = acquiregit.ChangedPathsBetween(ctx, root, base, head)
	}
	if err != nil {
		return nil, 0, nil, fmt.Errorf("guard diff: %w", err)
	}

	var paths, all []string
	var skipped []guardSkip
	changed := make(map[string]map[string]bool, len(entries))
	holdsSecrets, added := map[string]bool{}, map[string]bool{}
	// was is where a renamed file was: its lines are not new.
	was := map[string]string{}
	asked := []string{}
	for _, e := range entries {
		if e.Deleted() {
			continue
		}
		clean := filepath.ToSlash(e.Path)
		all, asked = append(all, clean), append(asked, clean)
		if e.X == 'R' && e.OrigPath != "" {
			was[clean] = filepath.ToSlash(e.OrigPath)
			asked = append(asked, was[clean])
		}
		if security.IsSecretBearingPath(clean) {
			holdsSecrets[clean] = true
			added[clean] = e.Untracked() || e.X == 'A' || e.X == 'C' || (was[clean] != "" && !security.IsSecretBearingPath(was[clean]))
			continue
		}
		if diffguard.DetectLanguage(clean) == "" {
			skipped = append(skipped, guardSkip{Path: clean, Reason: guardSkipUnsupported})
			continue
		}
		paths = append(paths, clean)
	}

	baseBlobs, _ := acquiregit.BlobsAt(ctx, root, base, asked)
	boundaryRules := boundaryRulesFromConfig(cfg)
	eng := diffguard.NewEngine()
	rootDir, err := os.OpenRoot(root)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("guard diff: open root: %w", err)
	}
	defer func() { _ = rootDir.Close() }()

	var headBlobs map[string][]byte
	if head != "" {
		if headBlobs, err = acquiregit.BlobsAt(ctx, root, headRev, all); err != nil {
			return nil, 0, nil, fmt.Errorf("guard diff: read %s: %w", head, err)
		}
	}

	read := func(p string) ([]byte, bool) {
		if head != "" {
			b, ok := headBlobs[p]
			return b, ok
		}
		if fi, err := rootDir.Lstat(filepath.FromSlash(p)); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxGuardFileBytes {
			return nil, false
		}
		b, err := rootDir.ReadFile(filepath.FromSlash(p))
		return b, err == nil
	}
	parsed := make(map[string]bool, len(paths))
	for _, p := range paths {
		parsed[p] = true
	}
	// Each file is checked on its own, a few at a time; the results are kept in
	// the files' order, so the report does not depend on which finished first.
	type fileCheck struct {
		findings []diffguard.Finding
		changed  map[string]bool
	}
	results := make([]fileCheck, len(all))
	eg, egCtx := errgroup.WithContext(ctx)
	eg.SetLimit(min(guardWorkers, runtime.GOMAXPROCS(0)))
	for i, p := range all {
		baseBytes, res := baseBlobs[p], &results[i]
		if from := was[p]; from != "" {
			baseBytes = baseBlobs[from]
		}
		eg.Go(func() error {
			headBytes, ok := read(p)
			if !ok {
				return nil
			}
			if holdsSecrets[p] {
				res.findings = diffguard.CheckSecretFile(p, baseBytes, headBytes, added[p], capability.IsTestPath(p))
				return nil
			}
			res.findings = diffguard.CheckSecrets(p, baseBytes, headBytes, capability.IsTestPath(p))
			if !parsed[p] {
				return nil
			}
			f, err := eng.CheckFile(egCtx, "", p, baseBytes, headBytes)
			if err != nil {
				return fmt.Errorf("guard diff %s: %w", p, err)
			}
			res.findings = append(res.findings, f...)
			if len(boundaryRules) > 0 {
				if bf, err := eng.CheckBoundary(egCtx, "", p, baseBytes, headBytes, boundaryRules); err == nil {
					res.findings = append(res.findings, bf...)
				}
			}
			// A file whose functions cannot be told apart counts as changed whole.
			if names, ok, err := eng.ChangedFunctions(egCtx, p, baseBytes, headBytes); err == nil && ok {
				res.changed = names
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, 0, nil, err
	}
	var findings []diffguard.Finding
	for i, p := range all {
		findings = append(findings, results[i].findings...)
		if parsed[p] {
			changed[p] = results[i].changed
		}
	}
	findings = append(findings, indexChecks(ctx, g.DBPath(), changed, threshold)...)
	return findings, len(paths), skipped, nil
}
