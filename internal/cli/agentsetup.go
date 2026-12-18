package cli

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/graph"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
)

// ---------------------------------------------------------------- guidance
//
// A PERFECT INDEX THE AGENT NEVER QUERIES IS WORTH NOTHING.
//
// GraphLume's MCP surface is deliberately small — see profileTools in
// internal/mcp/server.go, which argues that every exposed schema is injected
// into the agent's context on every request, so a wide surface spends the very
// context this product exists to save. That argument cuts both ways: a narrow
// surface only pays off if the agent knows WHEN to reach for the few tools
// there are. Tool descriptions can say what a tool does; they cannot say
// "before you edit a symbol, do this first", because they are only read once
// the agent has already decided to look at the tool list.
//
// This block is where that lives, and it is text rather than a tool on purpose:
// it costs a fixed handful of lines in project memory, once, instead of another
// schema on every request. Nothing here adds surface — every rule below names a
// tool that already exists.
//
// It is SHORT and DECISION-SHAPED because an agent skims. Each line is a
// trigger followed by an action, and each is grounded in behaviour the server
// actually has:
//
//   - context's own description opens "Call this BEFORE EDITING".
//   - impact and tests appear only in the 'standard' and 'full'
//     profiles, so the blast-radius rule names callers as the fallback
//     rather than an unavailable tool.
//   - the confidence vocabulary is references' own: exact | high | medium
//     | low.
//   - the empty-result rule is relationshipQuery's LOWER BOUND note.
//   - "COVERAGE TOO LOW" and "COVERAGE UNKNOWN" are the literal strings emitted
//     by coverage.caveat in internal/mcp/tools.go.
//   - "No index has been built" is the guide() text from server.go's noRun, and
//     the isError policy there depends on the agent treating it as a state of
//     the world rather than a broken toolset. The rule says so explicitly.

// agentGuidanceOpen and agentGuidanceClose delimit the block wherever it is
// pasted.
//
// HTML comments because the destination is Markdown — CLAUDE.md, AGENTS.md, a
// skill body — and a marker that renders as visible junk gets deleted by the
// first person who tidies the file. They also give --check something exact to
// look for, so "is the guidance wired up?" is answered by a substring match
// rather than by guessing at prose.
const (
	agentGuidanceOpen  = "<!-- graphlume:guidance -->"
	agentGuidanceClose = "<!-- /graphlume:guidance -->"
)

// agentGuidance is the canonical block. It is duplicated verbatim in
// .claude-plugin/skills/graphlume/SKILL.md, and TestAgentGuidanceMatchesSkill
// fails if the two ever drift.
const agentGuidance = agentGuidanceOpen + `
## GraphLume

GraphLume serves a resolved index of this repository over MCP. For questions
about code that already exists, prefer it to grep and to opening files.

- Before changing code, call ` + "`context`" + ` with the task in plain English.
  It returns the files, symbols, tests and tables the change touches, found by
  following the call graph. One call instead of a dozen exploratory ones.
- Before editing a symbol, ask for its blast radius: ` + "`impact`" + ` where the
  profile exposes it, otherwise ` + "`callers`" + `. Read it before the edit, not
  after a test fails.
- Before changing behaviour, ` + "`tests`" + ` says what to run and which signal
  found each test, where the profile exposes it; otherwise the tests among
  ` + "`callers`" + `. A proven call edge outranks a matching filename.
- Every result carries a confidence. ` + "`exact`" + ` means a compiler proved it;
  ` + "`high`" + `, ` + "`medium`" + ` and ` + "`low`" + ` were inferred and may be wrong. Treat anything
  below ` + "`exact`" + ` as a lead to verify, never as a fact to act on.
- An empty relationship result means UNRESOLVED, not absent. "No callers" is not
  proof a symbol is unused; do not delete or narrow one on that evidence.
- A ` + "`COVERAGE TOO LOW`" + ` or ` + "`COVERAGE UNKNOWN`" + ` note outranks the list beneath it.
  Run ` + "`graphlume resolve`" + ` and ask again rather than reporting that list.
- "No index" answers name the project folder the server looked in. If that is
  not this project, the server was started elsewhere: tell the user, do not
  build an index. Otherwise run ` + "`graphlume status`" + ` there first, build with
  ` + "`graphlume init --index`" + ` only if it reports no index, and never start a
  second index while one is running: on a large repository it takes minutes.
- ` + "`symbol`" + ` matches whole names only; use ` + "`search`" + ` for partial ones.
  Generated, oversized and excluded files are not indexed, so absence from the
  index is not absence from the repository.
- The index is a snapshot, not your working tree. Read files you have just
  edited directly, or keep the index current with ` + "`graphlume watch`" + `.
` + agentGuidanceClose + "\n"

// agentMCPName is the server name GraphLume registers under.
const agentMCPName = "graphlume"

// pluginManifestPath is where a Claude Code plugin manifest lives, relative to
// the plugin root. Verified against the plugin reference documentation.
const pluginManifestPath = ".graphlume/claude-plugin/.claude-plugin/plugin.json"

// pluginDirPath is where `setup --plugin` writes the plugin embedded in the
// binary, relative to the project root: the folder `claude --plugin-dir` loads.
const pluginDirPath = ".graphlume/claude-plugin"

// maxGuidanceScanBytes bounds how much of a candidate memory file --check will
// read looking for the marker.
//
// CLAUDE.md is meant to be short, but --check must not become a way to load an
// arbitrary file into memory because someone left a log at that path. A marker
// that is not in the first quarter-megabyte is not doing its job anyway.
const maxGuidanceScanBytes = 256 << 10

// agentMemoryFiles are the project-memory files a coding agent reads on its
// own, in the order --check reports them.
//
// Both, not one: Claude Code reads CLAUDE.md and several other tools read
// AGENTS.md, and a user who wired up the other one has wired it up. Reporting
// only the file GraphLume happens to prefer would tell him to do work he has
// already done.
var agentMemoryFiles = []string{"CLAUDE.md", "AGENTS.md"}

// ---------------------------------------------------------------- command

func newAgentCmd(g *Global) *cobra.Command {
	var (
		check    bool
		guidance bool
		write    string
		force    bool
	)

	cmd := &cobra.Command{
		Use:   "agent",
		Short: "Print the MCP registration and guidance an AI agent needs",
		Long: `Prints the two things that make GraphLume usable by an AI coding agent: the
MCP registration, and the guidance that tells the agent when to reach for it.

The second is the one that is usually missing. An agent with the tools wired up
but no guidance still greps, because nothing told it that a blast radius is
available before it edits a symbol, or that an empty caller list means
"unresolved" rather than "unused".

  graphlume agent                     print the registration and the guidance
  graphlume agent --guidance          print the guidance block alone, to pipe
  graphlume agent --check             report what is and is not wired up
  graphlume agent --write PATH        write the guidance block to a new file

This command does not touch your configuration. Wiring an agent into your
machine is your decision, so the default is to print and let you place the
output; --write creates a file you name, and refuses to replace one that
already exists unless you pass --force, which says what it replaced.

To add the guidance to project memory you already have, append it:

    graphlume agent --guidance >> CLAUDE.md

--check reads only. It never reports a missing piece as a failure — an
un-integrated project is the normal starting state, not a malfunction — so it
exits zero unless something is genuinely broken.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case check && (guidance || write != ""):
				return errors.New("--check only reports; it cannot be combined with --guidance or --write")
			case guidance && write != "":
				return errors.New("--guidance prints and --write writes: choose one")
			case force && write == "":
				return errors.New("--force only means something with --write")
			}

			switch {
			case check:
				return runAgentCheck(cmd, g)
			case guidance:
				return runAgentGuidance(cmd, g)
			case write != "":
				if err := checkAgentWritePath(g.Config().RepoRoot, write); err != nil {
					return err
				}
				return runAgentWrite(cmd, write, force)
			default:
				return runAgentPrint(cmd, g)
			}
		},
	}

	f := cmd.Flags()
	f.BoolVar(&check, "check", false, "report which parts of the agent integration are wired up")
	f.BoolVar(&guidance, "guidance", false, "print only the guidance block, for appending to CLAUDE.md or AGENTS.md")
	f.StringVar(&write, "write", "", "write the guidance block to this path (refuses to replace an existing file)")
	f.BoolVar(&force, "force", false, "with --write, replace an existing file and say so")
	return cmd
}

// ---------------------------------------------------------------- print

// agentIntegration is the printable form of everything a client needs.
type agentIntegration struct {
	Project string `json:"project"`
	Root    string `json:"root"`

	Server agentServerSpec `json:"mcp_server"`

	// ClaudeCode and PluginDir are the two ways to install the same server.
	// Both are given because they suit different users: one line to try it,
	// a plugin to ship it to a team along with the guidance.
	ClaudeCode string `json:"claude_code_command"`
	PluginDir  string `json:"claude_code_plugin_dir"`

	Profile string   `json:"mcp_profile"`
	Tools   []string `json:"mcp_tools,omitempty"`

	Guidance string `json:"guidance"`
}

// agentServerSpec is the stdio launch GraphLume needs, in the shape every MCP
// client asks for it.
type agentServerSpec struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func runAgentPrint(cmd *cobra.Command, g *Global) error {
	cfg := g.Config()
	spec := agentServerSpec{
		Name:    agentMCPName,
		Command: "graphlume",
		// --project is explicit rather than relying on the client's working
		// directory. An MCP client starts the server from wherever it happens
		// to be, and a server that silently indexes the wrong repository is
		// worse than one that fails to start.
		Args: []string{"--project", cfg.RepoRoot, "serve"},
	}

	integ := agentIntegration{
		Project:    cfg.ProjectName,
		Root:       cfg.RepoRoot,
		Server:     spec,
		ClaudeCode: fmt.Sprintf("claude mcp add %s -- %s %s", spec.Name, spec.Command, strings.Join(spec.Args, " ")),
		PluginDir:  fmt.Sprintf("claude --plugin-dir %s", filepath.Join(cfg.RepoRoot, filepath.FromSlash(pluginDirPath))),
		Profile:    string(cfg.MCPProfile),
		Tools:      agentToolNames(cmd.Context(), g),
		Guidance:   agentGuidance,
	}

	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), integ)
	}

	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "GraphLume agent integration for %q\n\n", integ.Project)

	_, _ = fmt.Fprintf(out, "1. Register the MCP server.\n\n")
	_, _ = fmt.Fprintf(out, "   Claude Code, one line:\n\n     %s\n\n", integ.ClaudeCode)
	_, _ = fmt.Fprintf(out, "   Claude Code, as a plugin — same server, plus the guidance below:\n\n     %s\n\n", integ.PluginDir)
	_, _ = fmt.Fprintf(out, "   Any other MCP client, over stdio:\n\n")
	_, _ = fmt.Fprintf(out, "     command  %s\n", spec.Command)
	_, _ = fmt.Fprintf(out, "     args     %s\n", strings.Join(spec.Args, " "))
	_, _ = fmt.Fprintf(out, "     transport stdio\n\n")

	// State the profile and its tools here rather than in the guidance block.
	// The block is portable text pasted into a memory file that outlives this
	// configuration; a tool list printed into it would be stale the moment
	// mcp.profile changes.
	if len(integ.Tools) > 0 {
		_, _ = fmt.Fprintf(out, "   Profile %q exposes %d tool(s): %s\n\n",
			integ.Profile, len(integ.Tools), strings.Join(integ.Tools, ", "))
	} else {
		_, _ = fmt.Fprintf(out, "   Profile %q. Build the index to see which tools it exposes.\n\n", integ.Profile)
	}

	_, _ = fmt.Fprintf(out, "2. Give the agent the guidance below — this is the part that decides\n")
	_, _ = fmt.Fprintf(out, "   whether it uses the index or greps anyway. Append it to project memory:\n\n")
	_, _ = fmt.Fprintf(out, "     graphlume agent --guidance >> CLAUDE.md\n\n")
	_, _ = fmt.Fprintf(out, "3. Confirm it landed:\n\n     graphlume agent --check\n\n")
	_, _ = fmt.Fprintf(out, "%s", agentGuidance)
	return nil
}

func runAgentGuidance(cmd *cobra.Command, g *Global) error {
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), map[string]string{"guidance": agentGuidance})
	}
	// No banner, no trailing advice: this output is meant to be appended to a
	// Markdown file, and anything that is not the block itself becomes litter
	// in someone's CLAUDE.md.
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s", agentGuidance)
	// The SessionStart hook runs this with the event on standard input. After
	// a compaction the agent has lost what it changed, so a bounded capsule
	// follows the guidance; any other start prints the guidance alone.
	// Only a hook run reads standard input (Claude Code sets
	// CLAUDE_PROJECT_DIR for hooks), so a script holding a silent pipe open
	// is never made to wait.
	if os.Getenv("CLAUDE_PROJECT_DIR") == "" {
		return nil
	}
	start := time.Now()
	if sessionStartSource(cmd.InOrStdin(), capsuleDeadline) == "compact" {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), compactCapsule(cmd.Context(), g, capsuleDeadline-time.Since(start)))
	}
	return nil
}

// agentToolNames reports the tools the active profile would expose, or nil when
// that cannot be determined.
//
// Best-effort by design: an index that is absent or unreadable is exactly the
// state this command exists to help a user out of, so failing to print the
// registration because the tool list was unavailable would withhold the useful
// half of the answer over the decorative half.
func agentToolNames(ctx stdctx.Context, g *Global) []string {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()

	srv, err := devmcp.New(devmcp.Deps{
		Registry: registry.New(db),
		Graph:    graph.New(db),
		Config:   g.Config(),
	})
	if err != nil {
		return nil
	}
	return srv.Tools()
}

// ---------------------------------------------------------------- write

// checkAgentWritePath refuses a --write value that is a flag (`agent --write
// --force` wrote a file named --force) or a path outside the project: the
// guidance belongs to the project, and the end-to-end audit had it written
// two directories up. Somewhere else is a redirect of --guidance away.
func checkAgentWritePath(root, path string) error {
	if strings.HasPrefix(path, "-") {
		return exitUsage(fmt.Errorf("%w: --write takes a path, and %q is a flag; write --write=./%s for a file of that name",
			errInvalidArgument, path, path))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("agent: resolve %s: %w", path, err)
	}
	if !pathWithin(root, abs) {
		return exitUsage(fmt.Errorf("%w: --write %s is outside the project %s; to put the guidance elsewhere, "+
			"run 'graphlume agent --guidance > %s'", errInvalidArgument, path, root, path))
	}
	return nil
}

// pathWithin reports whether p is root or below it, after resolving links in
// the part of each that exists.
func pathWithin(root, p string) bool {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	// The deepest part of p that exists is resolved; the rest is appended.
	head, tail := filepath.Clean(p), ""
	for {
		if d, err := filepath.EvalSymlinks(head); err == nil {
			p = filepath.Join(d, tail)
			break
		}
		parent := filepath.Dir(head)
		if parent == head {
			break
		}
		tail = filepath.Join(filepath.Base(head), tail)
		head = parent
	}
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func runAgentWrite(cmd *cobra.Command, path string, force bool) error {
	// NEVER SILENTLY. Overwriting a file the user wrote is a decision only he
	// can make, so the default refusal names the append that is almost always
	// what he meant, and --force announces the loss on stderr before causing
	// it rather than after.
	switch _, err := os.Stat(path); {
	case err == nil && !force:
		return fmt.Errorf("%s already exists and GraphLume will not overwrite it — "+
			"append instead with 'graphlume agent --guidance >> %s', or pass --force to replace it",
			path, path)
	case err == nil:
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
			"replacing %s — its previous contents are discarded\n", path)
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("agent: inspect %s: %w", path, err)
	}

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("agent: create %s: %w", dir, err)
		}
	}
	if err := writeFileAtomic(path, []byte(agentGuidance)); err != nil {
		return fmt.Errorf("agent: write %s: %w", path, err)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s (%d bytes)\n", path, len(agentGuidance))
	return nil
}

// ---------------------------------------------------------------- check

// runAgentCheck reports the state of the integration.
//
// NOTHING MISSING IS A FAILURE HERE. A project that has not been wired up yet
// is the normal case — it is why the command exists — and renderChecks turns
// "fail" into a non-zero exit, which would make `graphlume agent --check` in a
// CI job or a setup script look like a broken tool rather than a to-do list.
// The same reasoning as internal/mcp's isError policy: reserve the alarm for
// something the reader cannot fix by following the instruction. Only a genuinely
// unreadable index is "fail".
func runAgentCheck(cmd *cobra.Command, g *Global) error {
	ctx := cmd.Context()
	root := g.Config().RepoRoot

	checks := agentIndexChecks(ctx, g)
	wiring, err := agentWiringChecks(ctx, root)
	if err != nil {
		return err
	}
	return renderChecks(cmd, g, append(checks, wiring...), nil)
}

func agentIndexChecks(ctx stdctx.Context, g *Global) []check {
	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return []check{{
			Name:   "index",
			Status: "warn",
			Detail: "absent at " + dbPath,
			Impact: "every tool answers \"no index has been built\", so the agent gets nothing and falls back to grep",
			Remedy: "graphlume init && graphlume index && graphlume resolve",
		}}
	}

	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		// The one genuine malfunction this command can meet: the index is
		// there and cannot be read. Distinct from "absent", because the remedy
		// is different and because a broken store must not be reported as a
		// setup step nobody has got to yet.
		return []check{{
			Name:   "index",
			Status: "fail",
			Detail: err.Error(),
			Impact: "GraphLume cannot serve this project at all",
			// The store's own error names its fix — a stale schema says
			// "run 'graphlume index'". Repeating a generic remedy over the
			// specific one would send the reader past the useful sentence.
			Remedy: "do what the message above says; if it persists, 'graphlume doctor --verify-index'",
		}}
	}
	defer func() { _ = db.Close() }()

	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			return []check{{
				Name:   "index",
				Status: "warn",
				Detail: "initialised but never indexed",
				Impact: "there is a database and no content in it; every query returns nothing",
				Remedy: "graphlume index && graphlume resolve",
			}}
		}
		return []check{{
			Name:   "index",
			Status: "fail",
			Detail: err.Error(),
			Impact: "the committed revision could not be read",
			Remedy: "graphlume doctor --verify-index",
		}}
	}

	out := make([]check, 0, 3)

	counts, err := reg.Counts(ctx, run.ID)
	switch {
	case err != nil:
		out = append(out, check{
			Name: "index", Status: "fail", Detail: err.Error(),
			Impact: "index contents could not be counted",
			Remedy: "graphlume doctor --verify-index",
		})
	case counts.Symbols == 0:
		out = append(out, check{
			Name: "index", Status: "warn",
			Detail: fmt.Sprintf("revision %d is committed and empty", run.ID),
			Impact: "no symbols were recorded, so every query returns nothing",
			Remedy: "graphlume index --full, and check that this project's languages are supported",
		})
	default:
		out = append(out, check{
			Name: "index", Status: "ok",
			Detail: fmt.Sprintf("revision %d — %d files, %d symbols, %d relationships",
				run.ID, counts.Files, counts.Symbols, counts.Edges),
		})
	}

	// Resolution is reported separately from indexing because they fail
	// separately and mean different things to an agent. An indexed, unresolved
	// project answers "where is this symbol" perfectly and answers "what calls
	// it" with silence — and silence is the answer most likely to be mistaken
	// for a fact.
	if rs, err := reg.ResolutionStats(ctx, run.ID); err == nil {
		switch {
		case rs.Total == 0:
			out = append(out, check{
				Name: "resolution", Status: "warn",
				Detail: "no references recorded",
				Impact: "the call graph is empty, so callers, impact and tests answer nothing",
				Remedy: "graphlume index && graphlume resolve",
			})
		case rs.Pending == rs.Total:
			out = append(out, check{
				Name: "resolution", Status: "warn",
				Detail: fmt.Sprintf("%d reference(s) extracted, none resolved", rs.Total),
				Impact: "callers and references return nothing until the graph is built",
				Remedy: "graphlume resolve",
			})
		// BindingRate against capability.CoverageFloor, the same rate and the
		// same floor the MCP tools gate on. This check exists to predict what
		// those tools will say, so measuring it differently made it wrong
		// exactly when it mattered. Unresolved is named in the detail because
		// the rate's denominator excludes it.
		case rs.BindingRate() < capability.CoverageFloor:
			out = append(out, check{
				Name: "resolution", Status: "warn",
				Detail: fmt.Sprintf("%.0f%% of the %d references that name something this index defines are bound (%d matched nothing here)",
					rs.BindingRate()*100, rs.Bindable(), rs.Unresolved),
				Impact: "relationship answers carry a COVERAGE TOO LOW caveat and should not be reported as answers",
				Remedy: "graphlume resolve, or import a compiler index with 'graphlume scip import'",
			})
		default:
			out = append(out, check{
				Name: "resolution", Status: "ok",
				Detail: fmt.Sprintf("%.0f%% of the %d references that name something this index defines are bound (%d matched nothing here)",
					rs.BindingRate()*100, rs.Bindable(), rs.Unresolved),
			})
		}
	}

	if srv, err := devmcp.New(devmcp.Deps{
		Registry: reg,
		Graph:    graph.New(db),
		Config:   g.Config(),
	}); err == nil {
		tools := srv.Tools()
		c := check{
			Name:   "mcp tools",
			Status: "ok",
			Detail: fmt.Sprintf("profile %q exposes %d: %s",
				g.Config().MCPProfile, len(tools), strings.Join(tools, ", ")),
		}
		// Not a warning. A small surface is the intended configuration, not a
		// deficiency — see profileTools in internal/mcp/server.go. The line
		// exists so a reader who wants the blast-radius tools knows the one
		// setting that adds them, without being told his default is wrong.
		if !slices.Contains(tools, "impact") {
			c.Impact = "impact and tests are not exposed on this profile; the guidance falls back to callers"
			c.Remedy = "set mcp.profile: standard in .graphlume.yml to add them"
		}
		out = append(out, c)
		out = append(out, clientToolLimitChecks(g.Config().RepoRoot, len(tools), string(g.Config().MCPProfile))...)
	}
	return out
}

// clientToolLimitChecks warns for each detected client that takes fewer tools
// than the profile exposes.
func clientToolLimitChecks(root string, tools int, profile string) []check {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var out []check
	for _, c := range mcpClients(home, root) {
		if c.ToolLimit == 0 || tools <= c.ToolLimit || !clientInstalled(c) || strings.HasSuffix(c.Name, projectScopedSuffix) {
			continue
		}
		out = append(out, check{
			Name: "tool limit", Status: "warn",
			Detail: fmt.Sprintf("profile %q exposes %d tools; %s accepts %d", profile, tools, c.Name, c.ToolLimit),
			Impact: "the client drops tools or refuses the server, so some answers are never asked for",
			Remedy: "set mcp.profile: standard in .graphlume.yml, or run graphlume install --profile standard",
		})
	}
	return out
}

// agentWiringChecks reports the parts of the integration that live in files
// rather than in the index.
//
// Read-only, and it says so: this command's whole contract is that it does not
// modify a user's configuration, and a --check that quietly created what it
// found missing would break that in the one mode a user runs without thinking.
func agentWiringChecks(ctx stdctx.Context, root string) ([]check, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]check, 0, 3)

	// Project-scope MCP registration. User- and local-scope registrations live
	// outside the repository, so a miss here is reported as "not visible from
	// this repository" rather than "not registered" — claiming the latter
	// would be wrong for every user who registered it globally.
	mcpPath := filepath.Join(root, ".mcp.json")
	switch registered, err := mcpJSONNames(mcpPath); {
	case err != nil:
		out = append(out, check{
			Name: "mcp registration", Status: "warn",
			Detail: fmt.Sprintf(".mcp.json present but unreadable: %v", err),
			Impact: "whether this project registers GraphLume could not be determined",
			Remedy: "check .mcp.json is valid JSON",
		})
	case slices.Contains(registered, agentMCPName):
		out = append(out, check{
			Name: "mcp registration", Status: "ok",
			Detail: fmt.Sprintf("%q in .mcp.json (project scope)", agentMCPName),
		})
	default:
		out = append(out, check{
			Name: "mcp registration", Status: "warn",
			Detail: "not in this repository's .mcp.json",
			Impact: "no project-scope registration; a user- or local-scope one is not visible from here",
			Remedy: "graphlume agent, and run the 'claude mcp add' line it prints",
		})
	}

	// Guidance in project memory.
	found, err := guidanceFiles(root)
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		out = append(out, check{
			Name: "guidance", Status: "ok",
			Detail: fmt.Sprintf("present in %s", strings.Join(found, ", ")),
		})
	} else {
		out = append(out, check{
			Name: "guidance", Status: "warn",
			Detail: "not found in " + strings.Join(agentMemoryFiles, " or "),
			Impact: "the agent has the tools but no rule telling it when to use them, so it will keep grepping",
			Remedy: "graphlume agent --guidance >> CLAUDE.md",
		})
	}

	out = append(out, pluginCheck(root))
	return out, nil
}

// guidanceFiles reports which project-memory files carry the guidance marker.
func guidanceFiles(root string) ([]string, error) {
	var found []string
	for _, name := range agentMemoryFiles {
		ok, err := fileHasMarker(filepath.Join(root, name), agentGuidanceOpen)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, name)
		}
	}
	return found, nil
}

// fileHasMarker reports whether the first maxGuidanceScanBytes of a file
// contain a marker. A missing file is not an error: not having a CLAUDE.md is
// the ordinary state of most repositories.
func fileHasMarker(path, marker string) (bool, error) {
	f, err := os.Open(path) //nolint:gosec // path is root plus a fixed filename
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("agent: read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	buf, err := io.ReadAll(io.LimitReader(f, maxGuidanceScanBytes))
	if err != nil {
		return false, fmt.Errorf("agent: read %s: %w", path, err)
	}
	content := string(buf)
	return strings.Contains(content, marker), nil
}

// mcpJSONNames reports the server names declared in an MCP client config.
//
// An absent file yields no names and no error — most repositories have none,
// and that is a state of the world rather than a problem. Only a file that
// exists and cannot be parsed is worth reporting, because that one silently
// registers nothing while looking like it does.
func mcpJSONNames(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // path is root plus a fixed filename
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.NewDecoder(io.LimitReader(f, maxGuidanceScanBytes)).Decode(&doc); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(doc.MCPServers))
	for name := range doc.MCPServers {
		names = append(names, name)
	}
	return names, nil
}
