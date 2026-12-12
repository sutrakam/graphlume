package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

type setupOptions struct {
	dryRun      bool
	noIndex     bool
	noRules     bool
	agentsMD    bool
	hooks       bool
	skills      bool
	subagent    bool
	plugin      bool
	force       bool
	local       bool
	profile     string
	onlyClients []string
}

func newSetupCmd(g *Global) *cobra.Command {
	opts := setupOptions{
		profile: string(config.DefaultProfile),
	}
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "One-stop zero-config setup: initialize, register MCP in detected agents, and index",
		Long: `One-stop zero-config setup command for developers and teams.
1. Initializes GraphLume registry and schema (.graphlume/index.db).
2. Auto-detects installed coding agents (Claude Code, Cursor, Windsurf, VS Code, Zed, Copilot, etc.) and registers the GraphLume MCP server idempotently.
3. Injects canonical agent guidance into the agent instruction files the project
   already has (CLAUDE.md, .cursorrules, ...); AGENTS.md only with --agents-md.
4. Performs initial codebase indexing and reference resolution so the knowledge graph is queryable immediately.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runSetup(cmd, g, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "show actions without modifying files or config")
	cmd.Flags().BoolP("yes", "y", false, "accepted for uniformity with the other commands: setup never prompts")
	cmd.Flags().BoolVar(&opts.noIndex, "no-index", false, "skip initial indexing and resolution")
	cmd.Flags().BoolVar(&opts.noRules, "no-rules", false, "skip injecting AGENTS.md / CLAUDE.md guidance")
	cmd.Flags().BoolVar(&opts.agentsMD, "agents-md", false, "also create AGENTS.md or write the GraphLume block into it (opt-in)")
	cmd.Flags().BoolVar(&opts.hooks, "session-hook", false,
		"also add a Claude Code SessionStart hook (.claude/settings.json) that puts the GraphLume guidance in front of the agent at every session start and after compaction")
	// --hooks meant git hooks in init and clean; the old spelling stays one
	// release as a hidden alias. Both names set the same value, so the new
	// name can never lose to the old one.
	cmd.Flags().BoolVar(&opts.hooks, "hooks", false, "deprecated alias for --session-hook")
	_ = cmd.Flags().MarkDeprecated("hooks", "use --session-hook")
	cmd.Flags().BoolVar(&opts.skills, "skills", false,
		"also install the GraphLume agent skills (explore, impact, refactor, debug, pr-review) into .claude/skills, .cursor/rules and .factory/skills")
	cmd.Flags().BoolVar(&opts.subagent, "subagent", false,
		"also install the read-only graphlume-explorer subagent into .claude/agents (an existing file is kept)")
	cmd.Flags().BoolVar(&opts.plugin, "plugin", false,
		"also write the Claude Code plugin built into this binary to .graphlume/claude-plugin, for 'claude --plugin-dir' (files you edited are kept)")
	cmd.Flags().BoolVar(&opts.force, "force", false, "with --plugin, replace plugin files that differ from the built-in copy")
	cmd.Flags().BoolVar(&opts.local, "local", false, "write only project-scoped configs (.mcp.json, .cursor/mcp.json, ...)")
	cmd.Flags().BoolVar(&opts.local, "project-scope", false, "alias for --local")
	addProfileFlag(cmd, &opts.profile, string(config.DefaultProfile))
	cmd.Flags().StringSliceVar(&opts.onlyClients, "client", nil, "comma-separated client names to configure (e.g. 'Cursor,Claude Code')")
	return cmd
}

func runSetup(cmd *cobra.Command, g *Global, opts setupOptions) error {
	if err := checkProfileFlag(opts.profile); err != nil {
		return err
	}
	if opts.agentsMD && opts.noRules {
		return fmt.Errorf("%w: --agents-md writes guidance into AGENTS.md and --no-rules skips it; pass one", errInvalidArgument)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if err := checkOnlyClients(home, g.cfg.RepoRoot, opts.onlyClients); err != nil {
			return err
		}
	}
	ctx := cmd.Context()
	if g.cfg.RepoRoot == "" {
		if g.Project != "" {
			g.cfg.RepoRoot = g.Project
		} else {
			g.cfg.RepoRoot, _ = os.Getwd()
		}
		if g.cfg.ProjectName == "" {
			g.cfg.ProjectName = filepath.Base(g.cfg.RepoRoot)
		}
	}
	cfg := g.Config()
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()

	dir := filepath.Join(cfg.RepoRoot, IndexDir)
	primary := filepath.Join(dir, IndexFile)

	var (
		version int
		applied []int
	)

	if !opts.dryRun {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		_ = writeIfAbsent(filepath.Join(dir, ".gitignore"), "*\n")

		unlockSetup, err := lockIndex(ctx, primary)
		if err != nil {
			return err
		}
		db, err := store.Open(ctx, store.Options{Path: primary})
		if err != nil {
			unlockSetup()
			return fmt.Errorf("open index db: %w", err)
		}
		// As init does: an index without FTS5 cannot answer a search, so
		// setup stops here rather than report a ready index.
		if err := store.VerifyFTS5(ctx, db.DB); err != nil {
			_ = db.Close()
			unlockSetup()
			return err
		}
		applied, err = store.Migrate(ctx, db.DB, time.Now().Unix)
		if err != nil {
			_ = db.Close()
			unlockSetup()
			return fmt.Errorf("apply schema: %w", err)
		}
		version, err = store.SchemaVersion(ctx, db.DB)
		if err != nil {
			_ = db.Close()
			unlockSetup()
			return fmt.Errorf("read schema version: %w", err)
		}
		_ = db.Close()
		unlockSetup()
		registerThisProject(ctx, g, cfg, dir, primary, version)
	}
	// A dry run reports the index as it is: its schema version when it
	// exists, 0 when there is none yet.
	indexExists := false
	if opts.dryRun {
		if _, err := os.Stat(primary); err == nil {
			indexExists = true
			if db, err := store.Open(ctx, store.Options{Path: primary, ReadOnly: true}); err == nil {
				version, _ = store.SchemaVersion(ctx, db.DB)
				_ = db.Close()
			}
		}
	}

	// failures are the steps that failed without stopping setup: the rest
	// still run and are reported, and setup then exits non-zero. They were
	// dropped or only logged, so a setup that registered no agent exited 0.
	var failures []string
	var installSummary []installResult
	home, err := os.UserHomeDir()
	if err == nil {
		serverArgs := []string{"--project", cfg.RepoRoot, "serve"}
		p := config.MCPProfile(opts.profile)
		if p.Valid() {
			serverArgs = append(serverArgs, "--profile", opts.profile)
		} else {
			serverArgs = append(serverArgs, "--profile", string(config.DefaultProfile))
		}
		serverArgs = append(serverArgs, "--audit-log", filepath.Join(cfg.RepoRoot, IndexDir, "audit.jsonl"))
		spec := agentServerSpec{
			Name:    agentMCPName,
			Command: "graphlume",
			Args:    serverArgs,
		}
		results, err := installClients(home, cfg.RepoRoot, spec, false, opts.dryRun, opts.local, opts.onlyClients)
		if err == nil {
			installSummary = results
		} else {
			failures = append(failures, "register the MCP server with agents: "+err.Error())
		}
	}

	// rulesInjected is whether guidance was (or, in a dry run, would be)
	// written; the step's own per-file lines say where, and are printed
	// after the plan's heading. Under --json stdout carries one JSON
	// document, so those lines go to stderr.
	rulesInjected := false
	var guidanceSaid bytes.Buffer
	if !opts.noRules {
		err := injectAgentGuidanceTo(&guidanceSaid, cfg.RepoRoot, opts.dryRun, opts.agentsMD)
		if err != nil {
			failures = append(failures, "write agent guidance: "+err.Error())
		} else {
			rulesInjected = guidanceChanges(guidanceSaid.String())
		}
		if g.JSON {
			_, _ = errOut.Write(guidanceSaid.Bytes())
		}
	}

	var hookPath string
	hookChanged := false
	if opts.hooks {
		p, changed, err := installSessionHook(cfg.RepoRoot, opts.dryRun)
		if err != nil {
			return fmt.Errorf("session hook: %w", err)
		}
		hookPath, hookChanged = p, changed
	}

	var skillsDid []string
	if opts.skills {
		d, err := installSkills(cfg.RepoRoot, opts.dryRun)
		if err != nil {
			failures = append(failures, "install skills: "+err.Error())
		}
		skillsDid = d
	}

	var pluginWrote, pluginKept []string
	if opts.plugin {
		w, k, err := installPlugin(cfg.RepoRoot, opts.dryRun, opts.force)
		if err != nil {
			failures = append(failures, "install plugin: "+err.Error())
		}
		pluginWrote, pluginKept = w, k
	}

	var subagentPath string
	var subagentWrote bool
	if opts.subagent {
		p, w, err := installSubagent(cfg.RepoRoot, opts.dryRun)
		if err != nil {
			failures = append(failures, "install subagent: "+err.Error())
		}
		subagentPath, subagentWrote = p, w
	}

	// Under --json the index and resolve steps write their own JSON documents;
	// they are kept and nested in setup's one document instead of printed.
	var idxJSON, resJSON bytes.Buffer
	stepOut := func(buf *bytes.Buffer) io.Writer {
		if g.JSON {
			return buf
		}
		return out
	}
	var nested []nestedOutcome
	if !opts.noIndex && !opts.dryRun {
		g.nestedAfterResolve = true
		idxCmd := newIndexCmd(g)
		idxCmd.SetContext(ctx)
		idxCmd.SetOut(stepOut(&idxJSON))
		idxCmd.SetErr(errOut)
		if err := idxCmd.RunE(idxCmd, nil); err != nil {
			return fmt.Errorf("initial index: %w", err)
		}

		resCmd := newResolveCmd(g)
		resCmd.SetContext(ctx)
		resCmd.SetOut(stepOut(&resJSON))
		resCmd.SetErr(errOut)
		if err := resCmd.RunE(resCmd, nil); err != nil {
			return fmt.Errorf("initial resolve: %w", err)
		}
		// Indexed and resolved: sub-folders' own indexes are covered now.
		if len(g.nestedFound) > 0 {
			home, _ := os.UserHomeDir()
			nested = removeNestedIndexes(cfg.RepoRoot, home, g.nestedFound)
			if !g.JSON {
				writeNestedOutcomes(out, cfg.ProjectName, nested)
			}
		}
	}

	var failed error
	if len(failures) > 0 {
		failed = fmt.Errorf("setup did not finish: %s", strings.Join(failures, "; "))
	}

	if g.JSON {
		doc := map[string]any{
			"project":              cfg.ProjectName,
			"index_path":           primary,
			"index_schema_version": version,
			"migrations_applied":   applied,
			"clients":              installSummary,
			"rules_injected":       rulesInjected,
			"session_hook":         hookPath,
			"session_hook_added":   hookChanged,
			"skills":               skillsDid,
			"dry_run":              opts.dryRun,
			"index":                nestedJSON(idxJSON.Bytes()),
			"resolve":              nestedJSON(resJSON.Bytes()),
			"nested_indexes":       nested,
			"errors":               failures,
		}
		if note := agentsMDSkipNote(guidanceSaid.String()); note != "" {
			doc["agents_md"] = note
		}
		if err := emitJSON(out, doc); err != nil {
			return err
		}
		if failed != nil {
			// The document above carries the errors; a second, error
			// document on stdout would leave a consumer two to parse.
			return &ExitCodeError{Code: 1, Silent: true, Err: failed}
		}
		return nil
	}

	if opts.dryRun {
		_, _ = fmt.Fprintf(out, "[dry-run] Setup plan for %q:\n", cfg.ProjectName)
		latest, _ := store.LatestVersion()
		switch {
		case !indexExists:
			_, _ = fmt.Fprintf(out, "  - Would create %s (schema v%d)\n", primary, latest)
		case version < latest:
			_, _ = fmt.Fprintf(out, "  - Would update %s from schema v%d to v%d\n", primary, version, latest)
		default:
			_, _ = fmt.Fprintf(out, "  - %s exists (schema v%d)\n", primary, version)
		}
	} else {
		_, _ = fmt.Fprintf(out, "Initialized GraphLume for %q\n", cfg.ProjectName)
	}

	if len(installSummary) > 0 {
		written := printInstallResults(out, installSummary, opts.dryRun)
		changed := false
		for _, r := range installSummary {
			changed = changed || r.Action == "created" || r.Action == "updated"
		}
		switch {
		case changed:
			verb := "Registered"
			if opts.dryRun {
				verb = "Would register"
			}
			_, _ = fmt.Fprintf(out, "%s GraphLume MCP server in detected coding agents.\n", verb)
		case written > 0:
			_, _ = fmt.Fprintln(out, "GraphLume MCP server already registered in detected coding agents.")
		}
	}

	if guidanceSaid.Len() > 0 {
		for _, l := range strings.Split(strings.TrimSpace(guidanceSaid.String()), "\n") {
			kind := "same"
			if strings.HasSuffix(l, agentsMDSkipped) {
				kind = "info"
			} else if strings.HasPrefix(l, "skipped ") || strings.Contains(l, "no end marker") {
				kind = "warn"
			} else if guidanceChanges(l) {
				kind = "done"
				if opts.dryRun {
					kind = "info"
				}
			}
			guidanceLine(out, kind, l)
		}
	}

	if opts.hooks {
		switch {
		case !hookChanged:
			_, _ = fmt.Fprintf(out, "SessionStart hook already present in %s.\n", hookPath)
		case opts.dryRun:
			_, _ = fmt.Fprintf(out, "Would add a SessionStart hook to %s.\n", hookPath)
		default:
			_, _ = fmt.Fprintf(out, "%sAdded a SessionStart hook to %s.\n", donePrefix(out), hookPath)
		}
	}

	if opts.skills {
		printSkillsInstall(out, skillsDid, opts.dryRun)
	}
	if opts.plugin {
		printPluginInstall(out, pluginWrote, pluginKept, opts.dryRun)
	}
	if opts.subagent {
		printSubagentInstall(out, subagentPath, subagentWrote, opts.dryRun)
	}

	if failed != nil {
		// What succeeded is printed above; the error line says what did not.
		return failed
	}
	if !opts.dryRun {
		_, _ = fmt.Fprintln(out, "\nGraphLume is ready! Coding agents can now query your codebase via MCP.")
		_, _ = fmt.Fprintln(out, "To verify the installation, run: graphlume doctor")
	}

	return nil
}

// nestedJSON is a step's --json output for nesting in another document: the
// document itself when it is one, its text when it is not, nil when empty.
func nestedJSON(b []byte) any {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil
	}
	if json.Valid(b) {
		return json.RawMessage(b)
	}
	return string(b)
}

// guidanceChanges reports whether the guidance step's lines say a file was
// written, or in a dry run would be.
func guidanceChanges(lines string) bool {
	for _, l := range strings.Split(lines, "\n") {
		for _, p := range []string{"created ", "appended guidance to ", "updated guidance in ",
			"would create ", "would append guidance to ", "would update guidance in "} {
			if strings.HasPrefix(l, p) {
				return true
			}
		}
	}
	return false
}
