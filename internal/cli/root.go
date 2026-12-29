// Package cli assembles GraphLume's command-line interface.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/binname"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/internal/observe"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/spf13/cobra"
)

// Build metadata, injected via -ldflags at release time. Spec §64.
var (
	Version   = "dev"
	Commit    = "none"
	BuildTime = "unknown"
)

// Global holds flags shared by every command.
type Global struct {
	dbOverride string // an index the registry recorded away from the default location
	// ExitCodes, set by --exit-codes, selects the legacy exit codes.
	ExitCodes string

	// keepNested, set by --keep-nested on init and index, keeps the indexes
	// of sub-folders this index covers. nestedAfterResolve makes the index
	// step leave them for init to remove once resolution has finished too;
	// nestedFound is what that step found.
	keepNested bool
	// watchWorkers is watch's --workers: the parse concurrency of its updates (0: the default).
	watchWorkers       int
	nestedAfterResolve bool
	nestedFound        []string

	// TraceFile, set by --trace-file, is where the command's phases are
	// written as a Chrome trace when it ends.
	TraceFile string
	// Pprof and PprofOut, set by --pprof and --pprof-out, ask for a Go
	// profile of the command.
	Pprof    string
	PprofOut string
	// AllowRoot, set by --allow-root, lets a command run as root.
	AllowRoot bool
	// Color, set by --color, is auto, always or never; the pre-run hands it
	// to colorSupported (setColorMode).
	Color string
	// hookReadOnly, set by the hook group's pre-run, is true when a hook runs
	// as root without --allow-root: it then records and keeps nothing.
	hookReadOnly bool
	JSON         bool
	Verbose      bool
	// LogLevel, set by --log-level, is debug, info, warn or error; empty
	// leaves -v, -q or the default (warn) to decide (resolveLogLevel).
	LogLevel string
	// At, set by --at, is the revision a read command answers at; see at.go.
	At string
	// ephemeral is set on the Global that indexes a temporary checkout for
	// --at: the checkout is recorded in no project registry or shared store.
	ephemeral bool
	Quiet     bool
	Project   string
	// cleanLegacyProject holds a --project value that clean reads as a
	// registered project (its former meaning); see newCleanCmd.
	cleanLegacyProject string
	// Workspace, set by --workspace on the commands that walk the
	// repository, narrows the index to one monorepo workspace.
	Workspace string

	cfg config.Config
	log *slog.Logger
	// configErr is why the configuration could not be read, when a command
	// that does not depend on it ran on the defaults instead (see
	// configTolerant).
	configErr error

	// sem is the semantic model for this command, loaded on first use.
	semOnce sync.Once
	sem     *semanticRuntime
	// semModels, set by a shared server on each repository's Global, is
	// the process's one copy of each semantic model.
	semModels *semanticModels
	// embedDeferred: index passes publish without vectors; see
	// setEmbedDeferred.
	embedDeferred bool

	// osPolicy reads the administrator's policy file; nil reads
	// security.PolicyPath(). A test hands newRoot a Global whose osPolicy
	// returns a policy a test could not install (one root owns).
	osPolicy func() security.PolicyFile

	// noExternalCompilers skips spawning out-of-process compiler indexers
	// (such as scip-python and scip-typescript) during background git-hook
	// runs; built-in go/types and cached SCIP restoration still run.
	noExternalCompilers bool
	// backgroundWorkers caps walk/parse concurrency for background runs when
	// > 0, without triggering the CLI --workers flag warning on incremental.
	backgroundWorkers int
	// refreshBatch and refreshBudget make an incremental update a slice: it
	// applies a large change refreshBatch files at a time and starts no new
	// step once refreshBudget has passed. Zero is one unbounded step, which is
	// what a person at a terminal running `graphlume index` gets.
	refreshBatch  int
	refreshBudget time.Duration
	// refreshResolveCap bounds the files one step re-resolves; the rest wait
	// in a backlog beside the index. Set with refreshBatch for a slice.
	refreshResolveCap int
	// refreshBulk is set when `index` found the change too large for an
	// in-place update and rebuilt instead, so the caller knows references
	// still need binding.
	refreshBulk *atomic.Bool
	// bulkRebuild lets an update that is too large give way to a rebuild.
	bulkRebuild bool
	// background is set on the Global a background pass (auto-index) runs
	// with. It decides whether a large change may become a full rebuild; see
	// mayBulkRebuild.
	background bool
	// bulkCtx, when set, is the context a full rebuild runs under instead of
	// the pass's own, so a pass timeout cannot cancel a rebuild part way.
	bulkCtx context.Context
	// refreshRemaining receives how many changed files a slice left for the
	// next one, when set.
	refreshRemaining *atomic.Int64
}

// cloneForBackground returns a copy of g for background subcommands without
// copying sync.Once.
func (g *Global) cloneForBackground(workers int, noExternalCompilers bool) *Global {
	return &Global{
		TraceFile:           g.TraceFile,
		Pprof:               g.Pprof,
		PprofOut:            g.PprofOut,
		JSON:                g.JSON,
		Verbose:             g.Verbose,
		Quiet:               g.Quiet,
		LogLevel:            g.LogLevel,
		Project:             g.Project,
		Workspace:           g.Workspace,
		cfg:                 g.cfg,
		log:                 g.log,
		configErr:           g.configErr,
		osPolicy:            g.osPolicy,
		noExternalCompilers: noExternalCompilers,
		backgroundWorkers:   workers,
		refreshBatch:        g.refreshBatch,
		refreshBudget:       g.refreshBudget,
		refreshResolveCap:   g.refreshResolveCap,
		refreshBulk:         g.refreshBulk,
		refreshRemaining:    g.refreshRemaining,
		background:          true,
	}
}

// loadOSPolicy reads the OS policy file for this command.
func (g *Global) loadOSPolicy() security.PolicyFile {
	if g.osPolicy != nil {
		return g.osPolicy()
	}
	return security.LoadPolicyFile(security.PolicyPath())
}

// IndexDir is where GraphLume stores its registry inside a project.
const IndexDir = ".graphlume"

// IndexFile is the SQLite registry filename.
const IndexFile = "index.db"

// Config returns the resolved configuration.
func (g *Global) Config() config.Config { return g.cfg }

// Log returns the logger.
func (g *Global) Log() *slog.Logger {
	if g.log == nil {
		return slog.Default()
	}
	return g.log
}

// DBPath returns the registry path for the resolved project root.
func (g *Global) DBPath() string {
	if g.dbOverride != "" {
		return g.dbOverride
	}
	return projectIndexPath(g.cfg.RepoRoot)
}

// NewRoot builds the root command tree.
func NewRoot() *cobra.Command { return NewRootNamed(binname.Canonical) }

// NewRootNamed builds the root command tree under name, the name the user ran
// the binary as ("graphlume" or its short link "gl"), so help, usage and
// errors repeat what they typed.
func NewRootNamed(name string) *cobra.Command {
	root := newRoot(&Global{})
	if name != binname.Canonical {
		root.Use = name
		root.Long = rootLong(name)
	}
	return root
}

// rootLong is the root's long help, its QUICK START lines run as name.
func rootLong(name string) string {
	return strings.ReplaceAll(rootLongTemplate, "{{name}}", name)
}

const rootLongTemplate = `GraphLume builds a queryable knowledge graph of a software system —
symbols, references, APIs, database access, tests, configuration and Git
history — and serves it to AI coding agents over MCP.

Every relationship it reports carries a confidence level and the source
location that justifies it, so an agent can tell a compiler-proven fact from
a heuristic guess.

QUICK START:
  {{name}} init --all     Initialize repository & connect all coding agents
  {{name}} ui             Serve the local web portal and print its address (--open opens it)
  {{name}} status         Inspect index health, entity counts, and language breakdown
  {{name}} blindspots     Detect code intelligence blindspots and hidden risks
  {{name}} doctor         Diagnose environment & verify graph integrity
  {{name}} bundle         Export sanitized diagnostic bundle for bug reports & issues`

// newRoot builds the command tree over g, so a test can hand a command state
// (a semantic runtime) it would otherwise build itself.
func newRoot(g *Global) *cobra.Command {

	root := &cobra.Command{
		Use:           "graphlume",
		Version:       Version,
		Short:         "Deterministic code intelligence & change safety for AI coding agents",
		Long:          rootLong(binname.Canonical),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// Every command's output and errors go through termGuard, so
			// indexed text cannot reach the terminal as a control sequence
			// (termsafe.go). Execute installs it already; this covers a root
			// run with writers of its own (tests, the agent server).
			guardCommandOutput(cmd)
			if err := checkExitCodesFlag(g.ExitCodes); err != nil {
				return err
			}
			if err := checkColorMode(g.Color); err != nil {
				return err
			}
			setColorMode(g.Color)
			// A command run as root would leave ~/.graphlume and the index
			// root-owned (rootguard.go).
			if err := refuseRoot(effectiveUID(), os.Getenv("SUDO_USER"), g.AllowRoot, cmd.CommandPath()); err != nil {
				return err
			}
			// ~/.graphlume holds the index-trust key and the registry; a
			// mode an earlier build left open to the group is tightened.
			tightenUserDir()
			// Every request GraphLume sends, whichever command sends it, is
			// recorded where `stats --card` reads it back.
			download.SetLedger(download.LedgerPath())
			if g.TraceFile != "" {
				phasetrace.Enable(cmd.CommandPath())
			}
			if g.Pprof != "" {
				if err := startPprof(g.Pprof, g.PprofOut); err != nil {
					return err
				}
			}
			if strings.HasPrefix(g.Project, "${") {
				// A client that does not know its own workspace variable passes
				// it on as written; the working directory decides then.
				g.Project = ""
			}
			if err := checkAtFlag(cmd, g); err != nil {
				return err
			}
			if err := refuseEmptyRevisionFlags(cmd); err != nil {
				return err
			}
			return g.setup(cmd)
		},
	}

	pf := root.PersistentFlags()
	pf.BoolVar(&g.JSON, "json", false, "emit machine-readable JSON on stdout")
	pf.StringVar(&g.ExitCodes, "exit-codes", "", "set to legacy to restore the exit codes used before the 0/1/2/3/4 convention (one release)")
	pf.BoolVarP(&g.Verbose, "verbose", "v", false, "verbose output and debug logging (--log-level debug)")
	pf.BoolVarP(&g.Quiet, "quiet", "q", false, "no progress output, and log errors only (--log-level error)")
	pf.StringVar(&g.LogLevel, "log-level", "", "log records at this level and above to stderr: debug, info, warn or error (default warn)")
	pf.StringVar(&g.Project, "project", "", "project root (default: current directory)")
	pf.StringVar(&g.At, "at", "", atHelp)
	pf.StringVar(&g.Pprof, "pprof", "", "write a Go profile of this command when it ends: cpu|heap|heap-peak|block|mutex (heap-peak: the heap at its largest; read it with go tool pprof)")
	pf.StringVar(&g.PprofOut, "pprof-out", "", "where --pprof writes (default graphlume-<kind>.pprof)")
	pf.BoolVar(&g.AllowRoot, "allow-root", false, "run as root (refused otherwise: it would make ~/.graphlume and the index root-owned)")
	pf.StringVar(&g.Color, "color", "auto", "colour the output: auto (a terminal; FORCE_COLOR and CLICOLOR_FORCE force it, NO_COLOR turns it off), always or never")
	pf.StringVar(&g.TraceFile, "trace-file", "", "write where this command's time went to this file, as a Chrome trace (open it in chrome://tracing or ui.perfetto.dev); local only")

	root.AddCommand(
		newInitCmd(g),
		newStatuslineCmd(g),
		newIndexCmd(g),
		newIndexersCmd(g),
		newSemanticCmd(g),
		newResolveCmd(g),
		newEdgeCmd(g),
		newSCIPCmd(g),
		newServeCmd(g),
		newWatchCmd(g),
		newServiceCmd(g),
		newAPICmd(g),
		newArchCmd(g),
		newDocsCmd(g),
		newVerifyCmd(g),
		newAuditCmd(g),
		newDiffCmd(g),
		newCompatCmd(g),
		newCompareCmd(g),
		newAgentCmd(g),
		newInstallCmd(g),
		newSetupCmd(g),
		newCleanCmd(g),
		newDuCmd(g),
		newGCCmd(g),
		newUninstallCmd(g),
		newWhoCmd(g),
		newImpactCmd(g),
		newPRImpactCmd(g),
		newOverlapCmd(g),
		newAffectedCmd(g),
		newInfraCmd(g),
		newSystemCmd(g),
		newWorkspaceCmd(g),
		newUICmd(g),
		newViewCmd(g),
		newEnrichCmd(g),
		newWhyCmd(g),
		newLogsCmd(g),
		newPsCmd(g),
		newUpkeepCmd(g),
		newReloadCmd(g),
		newHooksCmd(g),
		newHookCmd(g),
		newExecCmd(g),
		newDiscoverCmd(g),
		newGainCmd(g),
		newAutoIndexCmd(g),
		newCoverageCmd(g),
		newTraceCmd(g),
		newTracesCmd(g),
		newCompileCmd(g),
		newRenameCmd(g),
		newMoveCmd(g),
		newBenchCmd(g),
		newConfigCmd(g),
		newMigrateCmd(g),
		newDepsCmd(g),
		newDBCmd(g),
		newSearchCmd(g),
		newSymbolCmd(g),
		newReferencesCmd(g),
		newCallersCmd(g),
		newCalleesCmd(g),
		newExploreCmd(g),
		newContextCmd(g),
		newStatusCmd(g),
		newDoctorCmd(g),
		newBundleCmd(g),
		newAccuracyCmd(g),
		newVersionCmd(g),
		newUpgradeCmd(g),
		newLicensesCmd(g),
		newLanguagesCmd(g),
		newExportCmd(g),
		newPackCmd(g),
		newPromptCmd(g),
		newHandoffCmd(g),
		newTraceLookupCmd(g),
		newSnapshotCmd(g),
		newScopeCmd(g),
		newPruneCmd(g),
		newDiffMinimizeCmd(g),
		newMissedCmd(g),
		newPlanChangeCmd(g),
		newPartitionCmd(g),
		newBriefCmd(g),
		newEventsCmd(g),
		newReportCmd(),
		newToolCmd(g),
		newStatsCmd(g),
		newDeadCodeCmd(g),
		newDeprecatedCmd(g),
		newHotspotsCmd(g),
		newBusFactorCmd(g),
		newCommunitiesCmd(g),
		newWikiCmd(g),
		newPathCmd(g),
		newTourCmd(g),
		newLessonCmd(g),
		newMentionsCmd(g),
		newPatternCmd(g),
		newImplementationsCmd(g),
		newTestsCmd(g),
		newDocsCheckCmd(g),
		newQueryCmd(g),
		newSBOMCmd(g),
		newVulnsCmd(g),
		newCICmd(g),
		newPolicyCmd(g),
		newGuardCmd(g),
		newInvariantCmd(g),
		newNoteCmd(g),
		newLockCmd(g),
	)
	for _, mk := range optionalCommands {
		root.AddCommand(mk(g))
	}
	wireAt(root, g)
	rejectUnknownCompletionShell(root)
	refuseStrayArgs(root)
	registerCompletions(root)
	applyCommandGroups(root)
	applyShortHelp(root)
	addActivity(root, g)
	origHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == root && !g.Quiet && !g.JSON {
			NewUI(cmd.OutOrStdout()).BrandWordmark(Version)
		}
		origHelp(cmd, args)
	})
	answerGroupsUnderJSON(root, g)
	root.SetVersionTemplate(`{{versionText .}}`)
	flagNoticesToStderr(root)
	return root
}

func init() {
	cobra.AddTemplateFunc("versionText", versionText)
}

// versionText is what --version prints: the version command's JSON document
// under --json, the usual line otherwise.
func versionText(cmd *cobra.Command) string {
	if asJSON, _ := cmd.Root().PersistentFlags().GetBool("json"); asJSON {
		var b strings.Builder
		_ = emitJSON(&b, versionDoc())
		return b.String()
	}
	// The commit tells two builds of one unreleased version apart.
	var about []string
	if Commit != "none" {
		about = append(about, "commit "+Commit)
	}
	if len(BuildTags) > 0 {
		about = append(about, "tags "+buildTagsText(BuildTags))
	}
	line := "graphlume version " + cmd.Root().Version
	if len(about) > 0 {
		line += " (" + strings.Join(about, ", ") + ")"
	}
	return line + "\n"
}

// versionDoc is the JSON answer of `version` and `--version`.
func versionDoc() map[string]string {
	return map[string]string{
		"version":    Version,
		"commit":     Commit,
		"build_time": BuildTime,
		"go_os":      osName(),
		"go_arch":    archName(),
		// The build tags, comma separated ("" for none): two builds of
		// one commit with different tags carry different features.
		"build_tags": buildTagsText(BuildTags),
		// "release" for a binary built with the grammar tags,
		// "development" for one that must not be redistributed.
		"grammar_set": grammarSetName(grammarsLinked),
	}
}

// answerGroupsUnderJSON gives every group of commands that runs nothing of its
// own (hooks, indexers, the root itself) an answer under --json: an
// invalid_argument error naming its subcommands, rather than its help text on
// stdout. Without --json it prints its help, as before.
// unknownSubcommand refuses any argument to a group as an unknown subcommand,
// naming the closest ones cobra suggests.
func unknownSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
	if s := cmd.SuggestionsFor(args[0]); len(s) > 0 {
		msg += "; did you mean " + strings.Join(s, " or ") + "?"
	}
	return fmt.Errorf("%s; run '%s --help' for its subcommands", msg, cmd.CommandPath())
}

// groupOnlyAnnotation marks a command whose own run is only the group answer.
const groupOnlyAnnotation = "graphlume_group_only"

func answerGroupsUnderJSON(c *cobra.Command, g *Global) {
	for _, k := range c.Commands() {
		answerGroupsUnderJSON(k, g)
	}
	if !c.HasSubCommands() || c.Runnable() {
		return
	}
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[groupOnlyAnnotation] = "true"
	// cobra checks only the root for an unknown subcommand: below it, a
	// group took `graphlume hook nosuchcmd` as an argument and printed its
	// help with exit 0, so a hook naming a subcommand this binary lacks ran
	// as a silent no-op. A word after a group is an unknown subcommand.
	if c.Args == nil {
		c.Args = unknownSubcommand
	}
	c.RunE = func(cmd *cobra.Command, _ []string) error {
		if !g.JSON {
			return cmd.Help()
		}
		var names []string
		for _, k := range cmd.Commands() {
			if k.IsAvailableCommand() {
				names = append(names, k.Name())
			}
		}
		return fmt.Errorf("%w: '%s' is a group of commands with no output of its own; run one of its subcommands: %s",
			errInvalidArgument, cmd.CommandPath(), strings.Join(names, ", "))
	}
}

func (g *Global) setup(cmd *cobra.Command) error {
	if err := checkLimitFlags(cmd); err != nil {
		return err
	}
	if err := checkIntFlags(cmd); err != nil {
		return err
	}
	if err := checkJSONOutput(cmd, g.JSON); err != nil {
		return err
	}
	// Diagnostics stay out of what a person reads unless they ask for them:
	// commands print their own progress and results.
	levelSet := false
	if f := cmd.Flags().Lookup("log-level"); f != nil {
		levelSet = f.Changed
	}
	level, err := resolveLogLevel(g.LogLevel, levelSet, g.Verbose, g.Quiet)
	if err != nil {
		return err
	}
	g.log = observe.New(observe.Options{Level: level, JSON: g.JSON})
	// At a terminal, and unless debug records were asked for or are read
	// by a program (--json), a record is shown the way a person reads it.
	if !g.JSON && level != "debug" && colorSupported(cmd.ErrOrStderr()) {
		g.log = slog.New(observe.WithTrace(newHumanLogHandler(cmd.ErrOrStderr(), observe.Level(level))))
	}

	// clean used to take its own --project (a registered project's id or
	// name). A value that is no directory is that old use: hand it to clean
	// as a registered project instead of failing on it as a root.
	if cmd.Name() == "clean" && g.Project != "" {
		if fi, err := os.Stat(g.Project); err != nil || !fi.IsDir() {
			g.cleanLegacyProject, g.Project = g.Project, ""
		}
	}

	root := g.Project
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("determine working directory: %w", err)
		}
		root = wd
		if servesAnIndex[cmd.Name()] {
			// An agent started from a user-level config runs this in its
			// working folder, which may be below the project root.
			if found := nearestIndexedRoot(wd); found != "" {
				root = found
			}
		} else if !ownFolderOnly[cmd.Name()] {
			// A sub-folder of an indexed project is answered, and indexed,
			// by the project's index rather than by a second one of its own.
			if parent := coveringIndex(cmd.Context(), wd); parent != "" {
				root = parent
				if projectCommands[cmd.CommandPath()] {
					noteLine(cmd.ErrOrStderr(), "graphlume: ", fmt.Sprintf(
						"%s is covered by the index of %s, so that index is used. "+
							"To index this folder on its own instead, run with --project %s "+
							"(the parent's next index removes it unless run with --keep-nested).", wd, parent, wd))
				}
			}
		}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve project root %q: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("project root %q: %w", abs, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("project root %q is not a directory", abs)
	}
	// Before any command reads or writes the index: an install cut off
	// between its renames left the index as index.db.bak.
	if err := restoreInterruptedInstall(projectIndexPath(abs)); err != nil {
		return err
	}
	if shouldRefuseBroadRoot(cmd) {
		if err := refuseBroadRoot(abs); err != nil {
			return err
		}
		// A bare repository has no work tree: indexing it read the hook
		// samples, HEAD, config and object files as source and wrote
		// .graphlume inside the git directory.
		if acquiregit.IsBareRepository(abs) {
			return exitRefused(fmt.Errorf("%s is a bare git repository: it has no work tree, so there is nothing to index. "+
				"Clone it, or add a work tree with 'git worktree add', and run this there", abs))
		}
	}

	opts := config.LoadOptions{OSPolicy: g.loadOSPolicy()}
	cfg, err := config.LoadWith(abs, opts)
	if err != nil {
		if !configTolerant(cmd) {
			return err
		}
		// A broken config.yml or .graphlume.yml must not take away the
		// commands that diagnose it. These run on the defaults, under the
		// restrictions that can still be read, and say so.
		g.configErr = err
		cfg = config.Fallback(abs, opts)
		warnLine(cmd.ErrOrStderr(), "warning: ", fmt.Sprintf("the configuration could not be read, so the defaults are used: %v", err))
	}
	// Settings the config read and deliberately ignored (a repository's
	// semantic: key) are said out loud, even under --quiet: a setting that
	// silently does nothing is how a user ends up debugging it.
	for _, w := range cfg.Warnings {
		warnLine(cmd.ErrOrStderr(), "graphlume: warning: ", w)
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(abs)
	}
	// A workspace init chose is kept for every command that walks the
	// repository; an explicit --workspace wins, and --workspace "" on init
	// forgets it.
	if f := cmd.Flags().Lookup("workspace"); f != nil && !f.Changed && g.Workspace == "" {
		g.Workspace = persistedWorkspace(abs)
	}
	if g.Workspace != "" {
		if err := applyWorkspace(cmd, g, &cfg); err != nil {
			return err
		}
	}
	engine.SetEdgeCorrectness(cfg.EdgeCorrectness)
	g.cfg = cfg
	pipeline.SetCalibration(calibratedTiers(cfg))
	return clampRepoBuildFlag(cmd, cfg.Restrictions)
}

// clampRepoBuildFlag turns --allow-repo-build off, out loud, on any command
// that has it, when a restriction forbids repository builds: the flag is a
// request, and allow_repo_build: false (from the OS policy, or a weaker
// layer) is the answer. Every command that runs a build reads the flag
// after this, so none can see it set.
func clampRepoBuildFlag(cmd *cobra.Command, r security.Restrictions) error {
	f := cmd.Flags().Lookup("allow-repo-build")
	if f == nil || f.Value.String() != "true" || r.PermitRepoBuild(true) {
		return nil
	}
	if err := cmd.Flags().Set("allow-repo-build", "false"); err != nil {
		return err
	}
	warnLine(cmd.ErrOrStderr(), "graphlume: warning: ", fmt.Sprintf("--allow-repo-build is ignored: %s sets %s: false, "+
		"so no repository's own build runs", r.RepoBuildForbiddenBy, security.KeyAllowRepoBuild))
	return nil
}

// configTolerant reports a command that is useful, and correct, without the
// user's or the repository's configuration: status and doctor diagnose the
// setup, and policy explain prints documentation.
func configTolerant(cmd *cobra.Command) bool {
	switch cmd.CommandPath() {
	case "graphlume status", "graphlume doctor", "graphlume policy explain", "graphlume version",
		"graphlume config validate":
		return true
	}
	return false
}

// refuseStrayArgs gives every runnable command that declares no Args
// cobra.NoArgs. Without a validator cobra accepted anything: `index a b c`
// exited 0 ("is up to date"), likewise status, resolve, doctor, init and 25
// more, so a mistyped flag value or a stray path was silently dropped. The
// root itself is left alone: cobra answers an unknown command there.
func refuseStrayArgs(root *cobra.Command) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c != root && c.Args == nil && (c.RunE != nil || c.Run != nil) {
			c.Args = cobra.NoArgs
		}
		for _, k := range c.Commands() {
			walk(k)
		}
	}
	walk(root)
}

// textOnlyOutput marks a command whose output is text only. --json is a
// global flag, so every command accepts it; one that would print text anyway
// refuses it instead, and the refusal is itself a JSON error document. The CLI
// audit found these printing text on stdout under --json, which a script
// cannot parse.
const textOnlyOutput = "graphlume/text-only-output"

// checkJSONOutput refuses --json for a command that prints text only.
func checkJSONOutput(cmd *cobra.Command, asJSON bool) error {
	if asJSON && cmd.Annotations[textOnlyOutput] == "true" {
		return fmt.Errorf("%w: '%s' prints text only and has no --json output; run it without --json", errInvalidArgument, cmd.CommandPath())
	}
	return nil
}

// errInvalidArgument marks an error as the caller's argument being wrong.
var errInvalidArgument = errors.New("invalid argument")

// checkLimitFlags enforces one rule for every command's -n/--limit: when the
// flag is given it must be a positive number. Zero would otherwise mean "the default"
// in one command and "no limit" in another, and a negative number would be passed
// to a query as it is. An unset flag keeps the command's own default.
//
// The one exception is a paged list (api, db, config: addListPageFlags),
// whose help says "0 returns every row": there 0 is the documented way to ask
// for the complete answer the command gave before it was paged (audit C-4).
func checkLimitFlags(cmd *cobra.Command) error {
	f := cmd.Flags().Lookup("limit")
	if f == nil || !f.Changed || f.Value.Type() != "int" {
		return nil
	}
	n, err := strconv.Atoi(f.Value.String())
	if err == nil && n == 0 && cmd.Annotations[limitZeroMeansAll] == "true" {
		return nil
	}
	if err != nil || n < 1 {
		return fmt.Errorf("%w: --limit must be positive, got %s (omit it for the default)", errInvalidArgument, f.Value.String())
	}
	return nil
}

// jsonError is the object a failing command prints on stdout under --json.
type jsonError struct {
	Error jsonErrorBody `json:"error"`
}

type jsonErrorBody struct {
	Message string `json:"message"`
	Code    string `json:"code"`
}

// Classes of failure a --json error document names in its code. An error is
// given one by wrapping it (classed), so its message stays as written.
var (
	// errNotIndexed: the project has no index yet.
	errNotIndexed = errors.New("not indexed")
	// errNotFound: the symbol or other thing asked about is not in the index.
	errNotFound = errors.New("not found")
	// errRefused: a restriction or a safety check forbids what was asked.
	errRefused = errors.New("refused")
)

// classedError is an error whose message is msg and whose class, for
// errors.Is, is class.
type classedError struct {
	class error
	err   error
}

func (e *classedError) Error() string { return e.err.Error() }

func (e *classedError) Unwrap() []error { return []error{e.class, e.err} }

// classed marks err as one of the classes above, keeping its message.
func classed(class, err error) error {
	if err == nil {
		return nil
	}
	return &classedError{class: class, err: err}
}

// errNoIndex is the error of a command run before there is an index. It names
// the smallest step that makes one: init --index creates the index and fills
// it, where --all would also connect every coding agent on the machine.
// In a folder that is no project (the filesystem root, the home directory) it
// names none: init refuses that folder.
func errNoIndex(dbPath string) error {
	if broad := refuseBroadRoot(filepath.Dir(filepath.Dir(dbPath))); broad != nil {
		return classed(errNotIndexed, fmt.Errorf("no index at %s: %s", dbPath, broad.Error()))
	}
	return classed(errNotIndexed, fmt.Errorf("no index at %s — run 'graphlume init --index' first", dbPath))
}

// jsonErrorCode is the code of err's --json error document: invalid_argument,
// not_indexed, not_found, refused, port_in_use, or error for anything else.
func jsonErrorCode(err error) string {
	// An agent tool's refusal carries the tool's own code.
	if tf := (*toolFailure)(nil); errors.As(err, &tf) && tf.code != "" {
		return tf.code
	}
	switch {
	case errors.Is(err, errInvalidArgument) || exitFor(err, false) == exitCodeUsage:
		return "invalid_argument"
	case errors.Is(err, errNotIndexed):
		return "not_indexed"
	case errors.Is(err, errNotFound) || errors.Is(err, capability.ErrTargetNotFound):
		return "not_found"
	case isAmbiguousName(err):
		return "ambiguous_name"
	case errors.Is(err, errRefused):
		return "refused"
	case errors.Is(err, syscall.EADDRINUSE):
		return "port_in_use"
	}
	return "error"
}

// isUsageError reports an invocation mistake cobra or pflag found: an
// unknown command or flag, a wrong number of arguments, a bad flag value.
func isUsageError(err error) bool {
	msg := err.Error()
	for _, p := range usageErrorPrefixes {
		if strings.HasPrefix(msg, p) || strings.Contains(msg, ": "+p) {
			return true
		}
	}
	return strings.HasPrefix(msg, "invalid argument ") || flagValueError.MatchString(msg)
}

// flagValueError is how this package words a flag value it refuses:
// `--limit 9000: want 1 to 1000`, `--check needs --out: ...`. An error that
// only mentions a flag, as advice does, starts otherwise.
var flagValueError = regexp.MustCompile(`^(?:[a-z][a-z -]*: )?--[a-z][a-z-]*(?:(?:, | and )--[a-z][a-z-]*)*(?: "[^"]*"| [^" :]+)?(?:: want |: must | must | needs )`)

// writeJSONError prints err as a JSON object so a consumer reading stdout gets
// a document, not empty input.
func writeJSONError(w io.Writer, err error) {
	_ = emitJSON(w, jsonError{Error: jsonErrorBody{Message: err.Error(), Code: jsonErrorCode(err)}})
}

// ExitCodeError is an error that carries the process exit code it wants.
//
// It exists so a command whose exit code IS its output — `verify`, whose four
// dispositions a CI job branches on — can express that without calling os.Exit
// from inside RunE. A command that exits the process directly cannot be tested
// for the one behaviour that matters about it, and the codes would then be the
// only untested part of a gate whose entire job is to fail correctly.
type ExitCodeError struct {
	Code int
	// Legacy is the code --exit-codes=legacy restores; 0 means Code.
	Legacy int
	// Silent is set when the command already printed its report. The code is
	// the message at that point, and an "error:" line beneath a rendered report
	// reads as a malfunction rather than a verdict.
	Silent bool
	Err    error
}

func (e *ExitCodeError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitCodeError) Unwrap() error { return e.Err }

// usageErrorPrefixes are how cobra and pflag word an invocation mistake.
var usageErrorPrefixes = []string{
	"accepts ", "requires at least ", "requires at most ", "required flag(s) ",
	"unknown command ", "unknown flag: ", "unknown shorthand flag: ", "flag needs an argument: ",
}

// usageHint follows an invocation error with the command's usage line and
// its help command, so the next attempt does not start from a guess.
func usageHint(w io.Writer, ran *cobra.Command, err error) {
	if ran == nil || err == nil {
		return
	}
	msg := err.Error()
	for _, p := range usageErrorPrefixes {
		if strings.HasPrefix(msg, p) || strings.Contains(msg, ": "+p) {
			nextStepLine(w, "Usage:", ran.UseLine())
			nextStepLine(w, "Help:", ran.CommandPath()+" --help")
			return
		}
	}
}

// Execute runs the CLI, returning a process exit code.
func Execute(ctx context.Context) int {
	configureStorageProcess()
	root := NewRootNamed(binname.Invoked(os.Args[0]))
	stdout, stderr := terminalOut(os.Stdout), terminalOut(os.Stderr)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return executeRootArgs(ctx, root, os.Args[1:], stdout, stderr)
}

// executeRootArgs is executeRoot for the command line args. The args are
// also read for --json directly: an unknown command, or an unknown flag
// before --json, stops cobra before it parses --json, and the error document
// is still owed.
func executeRootArgs(ctx context.Context, root *cobra.Command, args []string, stdout, stderr io.Writer) int {
	root.SetArgs(args)
	return executeRootJSON(ctx, root, jsonInArgs(args), stdout, stderr)
}

// jsonInArgs reports whether args ask for --json before any "--".
func jsonInArgs(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "--json", "--json=true", "--json=1":
			return true
		}
	}
	return false
}

// executeRoot runs root and reports its error as text on stderr and, under
// --json, as a JSON object on stdout too, so a consumer parsing stdout is
// never handed empty input.
func executeRoot(ctx context.Context, root *cobra.Command, stdout, stderr io.Writer) (code int) {
	return executeRootJSON(ctx, root, false, stdout, stderr)
}

// executeRootJSON is executeRoot; argsJSON says the command line asked for
// --json whether or not cobra got as far as parsing it.
func executeRootJSON(ctx context.Context, root *cobra.Command, argsJSON bool, stdout, stderr io.Writer) (code int) {
	// The error lines below name what the command was asked about, which
	// can be indexed text: they go through the same guard as its output.
	stdout, stderr = newTermGuard(stdout), newTermGuard(stderr)
	defer func() {
		flushTermGuard(root.OutOrStdout())
		flushTermGuard(root.ErrOrStderr())
		flushTermGuard(stdout)
		flushTermGuard(stderr)
	}()
	// Written whether the command succeeded or not: a failed slow run is the
	// one most worth reading. A file that could not be written fails a run
	// that otherwise succeeded; a command's own failure keeps its code.
	defer func() {
		if p, _ := root.PersistentFlags().GetString("trace-file"); p != "" && phasetrace.Enabled() {
			if err := phasetrace.Write(p); err != nil {
				errorLine(stderr, "write the trace: "+err.Error())
				if code == 0 {
					code = 1
				}
			}
			phasetrace.Disable()
		}
		if path, err := stopPprof(); err != nil {
			errorLine(stderr, "write the profile: "+err.Error())
			if code == 0 {
				code = 1
			}
		} else if path != "" {
			_, _ = fmt.Fprintln(stderr, "Profile written to "+path+"; read it with: go tool pprof "+path)
		}
	}()
	if ran, err := root.ExecuteContextC(ctx); err != nil {
		// A corrupt index surfaces as a bare driver error from wherever the
		// first query ran; say what it means and how to recover.
		err = store.ExplainCorrupt(err)
		// A wrong argument or flag is answered with how to call the command,
		// not only with what was wrong.
		defer usageHint(stderr, ran, err)
		asJSON, _ := root.PersistentFlags().GetBool("json")
		asJSON = asJSON || argsJSON
		exitCodes, _ := root.PersistentFlags().GetString("exit-codes")
		legacy := exitCodes == exitCodesLegacy
		var ec *ExitCodeError
		if errors.As(err, &ec) {
			if !ec.Silent {
				errorLine(stderr, err.Error())
				if asJSON {
					writeJSONError(stdout, err)
				}
			}
			return exitFor(err, legacy)
		}
		// Ctrl-C reaches a command as a cancelled context, and its error as
		// "...: context canceled": say it was stopped, not that it failed.
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			detail := "Work already finished is kept."
			var st *stoppedError
			if errors.As(err, &st) {
				detail = st.detail
			}
			switch {
			case asJSON:
				writeJSONError(stdout, err)
			case colorSupported(stderr):
				_, _ = fmt.Fprintf(stderr, "\n%s⚠ Stopped (Ctrl-C).%s %s\n", ansiYellow, ansiReset, detail)
			default:
				// The plain line scripts and the troubleshooting guide match.
				errorLine(stderr, err.Error())
			}
			return 130
		}
		errorLine(stderr, err.Error())
		if asJSON {
			writeJSONError(stdout, err)
		}
		return exitFor(err, legacy)
	}
	return 0
}

func newVersionCmd(g *Global) *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print version and build metadata",
		Long: `Print version and build metadata.

--check also looks up the latest release (one request, recorded in the network
ledger) and says whether 'graphlume upgrade' or the package manager that
installed this binary has a newer one. GRAPHLUME_OFFLINE=1, or a restriction
that forbids downloads, skips the lookup and says so.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var rep *upgradeReport
			if check {
				var err error
				if rep, err = runUpgrade(cmd.Context(), g, "", false, true); err != nil {
					return err
				}
			}
			if g.JSON {
				if rep == nil {
					return emitJSON(cmd.OutOrStdout(), versionDoc())
				}
				doc := map[string]any{}
				for k, v := range versionDoc() {
					doc[k] = v
				}
				doc["update"] = rep
				return emitJSON(cmd.OutOrStdout(), doc)
			}
			fmt.Fprintln(cmd.OutOrStdout(), versionLine(BuildTags))
			if note := grammarSetNote(grammarsLinked); note != "" {
				fmt.Fprintln(cmd.OutOrStdout(), note)
			}
			if rep != nil {
				printVersionCheck(cmd.OutOrStdout(), rep)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "also look up the latest release and say whether an upgrade is available")
	return cmd
}

// projectCommands are the commands that walk, index or register the project
// root. Run in a home directory they would read every folder in it (on macOS
// that asks for Music, Photos and the rest) and register the whole home
// directory with every agent, so they refuse a root that cannot be a project.
var projectCommands = map[string]bool{
	"graphlume init": true, "graphlume setup": true, "graphlume install": true,
	"graphlume index": true, "graphlume resolve": true, "graphlume watch": true,
	"graphlume auto-index": true,
}

func shouldRefuseBroadRoot(cmd *cobra.Command) bool {
	path := cmd.CommandPath()
	if !projectCommands[path] {
		return false
	}
	if path == "graphlume watch" {
		if all, err := cmd.Flags().GetBool("all"); err == nil && all {
			return false
		}
	}
	return true
}

// refuseBroadRoot reports an error when root is a home directory, the
// directory that holds home directories, or a filesystem root.
func refuseBroadRoot(root string) error {
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	r := clean(root)
	why := ""
	if filepath.Dir(r) == r {
		why = "the root of the filesystem"
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		h := clean(home)
		switch r {
		case h:
			why = "your home directory"
		case filepath.Dir(h):
			why = "the folder that holds home directories"
		}
	}
	if why == "" {
		return nil
	}
	return classed(errRefused, fmt.Errorf("%s is %s, not a project: GraphLume indexes one repository at a time. "+
		"cd into a project and run the command there, or pass --project <path to the project>", r, why))
}

// stoppedError is a command's own account of a Ctrl-C: msg is the plain
// error line, detail what a person at the terminal is told was kept.
type stoppedError struct{ msg, detail string }

func (e *stoppedError) Error() string { return e.msg }
func (e *stoppedError) Unwrap() error { return context.Canceled }

// errInterrupted ends a command the user stopped with Ctrl-C. It has already
// said what it stopped, so no "error:" line follows; 130 is the shell's code
// for a process ended by SIGINT.
var errInterrupted = &ExitCodeError{Code: 130, Silent: true}

// servesAnIndex are the commands an agent or a person starts from anywhere
// inside a project, which therefore look upward for its index.
var servesAnIndex = map[string]bool{"serve": true, "ui": true}

// nearestIndexedRoot is the closest directory at or above dir that has a
// GraphLume index, or "" when none does before the home directory or the
// filesystem root.
func nearestIndexedRoot(dir string) string {
	home, _ := os.UserHomeDir()
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if refuseBroadRoot(d) != nil || (home != "" && d == filepath.Clean(home)) {
			return ""
		}
		if _, err := os.Stat(projectIndexPath(d)); err == nil {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// optionalCommands are commands a file registers for itself (in an init
// function), so a build that leaves the file out simply has no such command
// and nothing else changes. The public source tree leaves out the Studio this
// way.
var optionalCommands []func(*Global) *cobra.Command

// resolveLogLevel is the log level a run uses. --log-level wins when given;
// -v means debug and -q means error. A combination that asks for two levels
// is refused rather than one being picked silently.
func resolveLogLevel(level string, levelSet, verbose, quiet bool) (string, error) {
	if verbose && quiet {
		return "", fmt.Errorf("%w: --verbose and --quiet contradict each other; pass one of them, or --log-level", errInvalidArgument)
	}
	if levelSet {
		switch level {
		case "debug", "info", "warn", "error":
		default:
			return "", fmt.Errorf("%w: --log-level %q: want debug, info, warn or error", errInvalidArgument, level)
		}
		if verbose && level != "debug" {
			return "", fmt.Errorf("%w: --verbose means --log-level debug, and --log-level %s was given too; pass one", errInvalidArgument, level)
		}
		if quiet && level != "error" {
			return "", fmt.Errorf("%w: --quiet means --log-level error, and --log-level %s was given too; pass one", errInvalidArgument, level)
		}
		return level, nil
	}
	switch {
	case verbose:
		return "debug", nil
	case quiet:
		return "error", nil
	}
	return "warn", nil
}
