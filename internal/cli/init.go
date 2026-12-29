package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/gotypes"
	"github.com/sutrakam/graphlume/internal/semantic/fetch"
	"github.com/sutrakam/graphlume/internal/sharedstore"
	"github.com/sutrakam/graphlume/internal/store"
)

// newInitCmd initializes GraphLume for the repository and configures coding agents.
func newInitCmd(g *Global) *cobra.Command {
	var (
		force        bool
		withAll      bool
		withIndex    bool
		withAgents   bool
		withRules    bool
		agentsMD     bool
		withIndexers bool
		withSemantic bool
		withClaude   bool
		personal     bool
		withHooks    bool
		noHooks      bool
		noStatusline bool
		hookMode     string
		noSemantic   bool
		assumeYes    bool
		allowBuild   bool
		dryRun       bool
		planOnly     bool
		localOnly    bool
		profileFlag  string
		ide          string
		clientFlag   []string
		workers      int
		memLimit     string
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize GraphLume and configure coding agents for this repository",
		Long: `Initializes GraphLume for the current project:
1. Applies the SQLite registry schema to .graphlume/index.db.
2. Auto-registers GraphLume in detected coding agents (when --agents, --ide all or --all is
   passed). Only clients installed on this machine are written, and --local keeps it to the
   project's own files.
3. Injects agent guidance into the agent instruction files the project already has
   (when --rules or --all is passed); AGENTS.md only with --agents-md, which implies --rules.
4. Walks you through the compiler indexers the detected languages need, before indexing (when
   --indexers or --all is passed, and at a terminal before --index). Compilers prove most
   relationships; without one a language's answers are graded, not proven. For each language
   that has none, it says what is missing, what would be downloaded, from where and about how
   big, then asks:
     [Y/n]  a small pinned, checksum-verified indexer (scip-python, scip-typescript)
     [y/N]  a toolchain (the .NET SDK, Node.js, a JDK, Maven, Gradle), installed with Homebrew
            on macOS when you say yes, otherwise its official download page is printed
     [y/N]  generating compile_commands.json for C/C++ (CMake configure, or the build under
            bear), which runs the repository's own build scripts
   A "no" is remembered in your user config (accuracy.indexers.declined), never in the
   repository. At a terminal the next init offers it again with no as the default, so
   Enter keeps it skipped; without one it stays skipped until
   'graphlume indexers install --ask-again' forgets those answers.
   Without a terminal nothing is asked and nothing is installed: the plan is printed. --yes
   accepts only the [Y/n] offers; a repository build also needs --allow-repo-build; a toolchain
   is never installed without a yes typed at a terminal. A failure is reported and indexing
   always goes on.
5. Turns on semantic (by-meaning) search (when --semantic or --all is passed). Release builds carry
   the model, so this downloads nothing and asks nothing; --no-semantic leaves it off, and an earlier
   no is kept. A build without the model (go install, a source build) has no default download
   location: it uses a cached copy, --model-dir or GRAPHLUME_MODEL_MIRROR, and otherwise skips with
   one line and makes no request. With a mirror, --all at a terminal names the model, its size, the
   mirror and its SHA-256, and asks [Y/n]; without a terminal it downloads only with --yes.
   --semantic needs no question: the flag is the consent. A model that fails its checksum is never
   kept: --semantic exits non-zero, --all warns and carries on. On an existing repository,
   --semantic is the same as 'graphlume semantic enable'.
6. Performs initial indexing and reference resolution (when --index or --all is passed).
   With --hooks or --all it then installs GraphLume's git hooks (post-commit, post-merge,
   post-checkout, post-rewrite), which update the index in the background after commits,
   merges, branch switches and the end of a rebase; nothing keeps running between them.
   Hooks kept in the work tree (core.hooksPath, shared with the team) are left for
   'graphlume hooks install'. --no-hooks leaves them out of --all.
   With --all, when Claude Code is detected and no settings file sets a statusLine, GraphLume's is
   installed; another status line is never replaced (the command to switch is printed).
   --no-statusline leaves it out.
7. Registers the Claude Code hook that wraps noisy commands and answers whole-file reads and
   symbol searches from the index (when --claude is passed). It changes how Claude Code's tool
   calls run, so --all does not imply it. 'graphlume clean --agents' takes it out.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sweepAbandonedTemp()
			if err := validateMemoryFlags(workers, memLimit); err != nil {
				return err
			}
			if withSemantic && noSemantic {
				return fmt.Errorf("%w: --semantic and --no-semantic contradict each other", errInvalidArgument)
			}
			if err := checkProfileFlag(profileFlag); err != nil {
				return err
			}
			// --hook only chooses how the hook --claude registers runs;
			// without --claude it was accepted and did nothing.
			if cmd.Flags().Changed("hook") && !withClaude {
				return fmt.Errorf("%w: --hook needs --claude: it chooses how the hook --claude registers runs", errInvalidArgument)
			}
			if personal && !withClaude {
				return fmt.Errorf("%w: --personal needs --claude: it chooses the settings file --claude writes", errInvalidArgument)
			}
			claudeFile := claudeSharedSettings
			if personal {
				claudeFile = claudePersonalSettings
			}
			if len(clientFlag) > 0 {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				if err := checkOnlyClients(home, g.cfg.RepoRoot, clientFlag); err != nil {
					return err
				}
				// Naming a client is asking for it to be registered.
				withAgents = true
			}
			switch ide {
			case "":
			case "all":
				// The same detection as --agents, named the way people ask
				// for it: every supported client found here, nothing created
				// for one that is not.
				withAgents = true
			default:
				return fmt.Errorf("%w: --ide %q: the only value is all (every supported client detected on this machine, as --agents); "+
					"for named clients, use --client <name>", errInvalidArgument, ide)
			}
			if agentsMD {
				withRules = true
			}
			wizard := withAll
			if withAll {
				withIndex = true
				withAgents = true
				withRules = true
				withIndexers = true
				withHooks = !noHooks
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
			dir := filepath.Join(cfg.RepoRoot, IndexDir)
			// The index file is where every later command looks for it:
			// projectIndexPath moves it off a network file system (Docker for
			// Mac's virtiofs bind mounts among them) to ~/.cache/graphlume/idx/.
			// Writing it to dir/IndexFile here left index and every other
			// command looking for a lock in a directory nobody created.
			primary := g.DBPath()
			// Before anything is read or written through it.
			if err := refuseLinkedIndexDir(dir); err != nil {
				return err
			}
			if err := refuseTrackedIndexDir(cfg.RepoRoot); err != nil {
				return err
			}

			if planOnly {
				return runIndexPlan(ctx, cmd.OutOrStdout(), g)
			}
			if dryRun {
				return runInitDryRun(cmd.OutOrStdout(), g.JSON, initPlan{
					root: cfg.RepoRoot, force: force, index: withIndex, agents: withAgents, rules: withRules, agentsMD: agentsMD,
					hooks: withHooks, claude: withClaude, claudeFile: claudeFile, hookMode: hookMode, indexers: withIndexers,
					semantic: withSemantic || (wizard && !noSemantic), profile: askedProfile(cmd, profileFlag),
					localOnly: localOnly, clients: clientFlag,
				})
			}
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return fmt.Errorf("create %s: %w", dir, err)
			}
			if idxDir := filepath.Dir(primary); idxDir != dir {
				if err := os.MkdirAll(idxDir, 0o700); err != nil {
					return fmt.Errorf("create %s: %w", idxDir, err)
				}
			}
			if err := writeIfAbsent(filepath.Join(dir, ".gitignore"), "*\n"); err != nil {
				return err
			}
			// The index lock is taken before an existing index is removed
			// (--force) or set aside, and held through Migrate: a watcher, a
			// hook or an index writing it meanwhile would otherwise write into
			// a file being removed, or have its new database deleted under it.
			unlockInit, err := lockIndex(ctx, primary)
			if err != nil {
				return err
			}
			locked := true
			releaseInit := func() {
				if locked {
					locked = false
					unlockInit()
				}
			}
			defer releaseInit()

			existed := false
			var carried *heldRows
			if _, err := os.Stat(primary); err == nil && !force {
				// Running init again is how people check their setup, so it
				// reuses the index rather than failing. A damaged index is
				// moved aside and rebuilt; nothing is deleted.
				stopCheck := busy(cmd.OutOrStdout(), g, "Checking the existing index")
				moved, err := setAsideIfCorrupt(ctx, primary)
				stopCheck()
				if err != nil {
					return err
				} else if moved != "" {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The index at %s was damaged. It was moved to %s, and a new one is built now.\n", primary, moved)
				} else if aside, why, err := setAsideIfForeign(ctx, primary); err != nil {
					return err
				} else if aside != "" {
					// Not "already set up": the index there was not built on
					// this machine (a repository can commit one).
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The index at %s was not built on this machine (%s), so it is not used. "+
						"It was moved to %s, and a new one is built now.\n", primary, why, aside)
				} else {
					existed = true
					if !withIndex && !withAgents && !withRules && !withIndexers && !withSemantic && !withClaude && !withHooks {
						w := cmd.OutOrStdout()
						if g.JSON {
							return emitJSON(w, map[string]any{
								"project": cfg.ProjectName, "index": primary, "already_set_up": true,
								"next": []string{"graphlume index", "graphlume init --all", "graphlume init --force"},
							})
						}
						_, _ = fmt.Fprintf(w, "%sGraphLume is already set up for %q (index at %s).\n", donePrefix(w), cfg.ProjectName, primary)
						nextStepLine(w, "Update the index:", "graphlume index")
						nextStepLine(w, "Connect agents:", "graphlume init --all")
						nextStepLine(w, "Start over:", "graphlume init --force")
						return nil
					}
				}
			} else if err == nil && force {
				// Invariants and notes are written by people and their agents;
				// a rebuild cannot recreate them. They are held in memory across the remove and put into
				// the new index, and the old file is kept as index.db.pre-force
				// until the next successful index.
				kept, err := holdHumanRows(ctx, primary)
				if err != nil {
					return err
				}
				if kept != nil {
					defer kept.close()
					carried = kept
					checkpointForBackup(ctx, primary)
					_ = os.Remove(primary + preForceSuffix)
					if err := os.Rename(primary, primary+preForceSuffix); err != nil {
						return fmt.Errorf("set the existing index aside: %w", err)
					}
				} else {
					// Nothing to carry, and still never deleted: the old index
					// is set aside as index.db.replaced-<timestamp>, -wal and
					// -shm with it, and kept as long as any set-aside copy
					// (pruneSetAside).
					checkpointForBackup(ctx, primary)
					moved, err := store.SetAside(primary, "replaced", time.Now())
					if err != nil {
						return fmt.Errorf("set the existing index aside: %w", err)
					}
					pruneSetAside(primary, time.Now())
					g.Log().Warn("set the existing index aside", "path", primary, "moved_to", moved)
				}
				// Only with index.db.pre-force above: its log was folded into
				// it by checkpointForBackup, and a -wal left beside a new
				// index.db would be replayed into it. This and pruneSetAside's
				// retention are the only deletions of an index's files.
				_ = os.Remove(primary + "-wal")
				_ = os.Remove(primary + "-shm")
			}

			// A new index starts from the shared store's committed index of
			// HEAD or its nearest ancestor, or from another worktree's live
			// index (see seedFromSharedStore), when there is one; the pass
			// below then updates it to the working tree. --force starts over.
			var shared *sharedstore.Store
			seededFrom, seededWords := "", ""
			if withIndex {
				shared = sharedStoreFor(g)
			}
			if shared != nil && !existed && !force {
				if _, err := os.Lstat(primary); os.IsNotExist(err) {
					seededFrom, seededWords = startIndex(ctx, g, shared)
				}
			}

			initSpin := newProgressBar(cmd.ErrOrStderr(), "init", g.Quiet || g.JSON)
			initSpin.StartSpinCycleTTYOnly([]string{
				"Initializing local SQLite WAL store...",
				"Verifying FTS5 & schema migrations...",
				"Registering project workspace...",
			})
			defer initSpin.Stop()

			db, err := store.Open(ctx, store.Options{Path: primary})
			if err != nil {
				releaseInit()
				return err
			}

			if err := store.VerifyFTS5(ctx, db.DB); err != nil {
				_ = db.Close()
				releaseInit()
				return err
			}
			applied, err := migrateOpened(ctx, db, primary)
			if err != nil {
				_ = db.Close()
				releaseInit()
				return fmt.Errorf("apply schema: %w", err)
			}
			if len(applied) > 0 && applied[0] == 1 {
				// Created here, and stamped: see forgetLegacyIndex.
				if err := forgetLegacyIndex(ctx, primary); err != nil {
					g.Log().Warn("could not record that the index is stamped", "path", primary, "error", err)
				}
			}
			version, err := store.SchemaVersion(ctx, db.DB)
			if err != nil {
				_ = db.Close()
				releaseInit()
				return err
			}
			keptInvariants := 0
			if carried != nil && carried.db != nil {
				var kept map[string]int
				if kept, err = store.CarryHumanTablesByTable(ctx, carried.db.DB, db); err != nil {
					_ = db.Close()
					releaseInit()
					return fmt.Errorf("put the invariants and notes back (they are still in %s): %w", primary+preForceSuffix, err)
				}
				keptInvariants = kept["invariants"]
			}
			_ = db.Close()
			releaseInit()

			if cmd.Flags().Changed("workspace") {
				if err := persistWorkspace(cfg.RepoRoot, g.Workspace); err != nil {
					return err
				}
				if g.Workspace != "" && !g.JSON && !g.Quiet {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Scoped to workspace %q; later commands use it too (graphlume init --workspace \"\" to undo).\n", g.Workspace)
				}
			}
			// A temporary checkout (--at) is removed once it is indexed, so
			// it gets no registry entry.
			if !g.ephemeral {
				registerThisProject(ctx, g, cfg, dir, primary, version)
			}

			var hookDid []string
			if withClaude {
				if hookMode != hookModeCommand && hookMode != hookModeMCP {
					return fmt.Errorf("--hook %q: use command or mcp", hookMode)
				}
				if hookDid, err = setupClaudeHookMode(cfg.RepoRoot, hookMode, claudeFile); err != nil {
					return err
				}
			}

			// JSON runs the same onboarding as text and reports it as one
			// document at the end. Everything below writes its prose to out,
			// which is discarded here.
			var doc map[string]any
			if g.JSON {
				doc = map[string]any{
					"project":              cfg.ProjectName,
					"index_path":           primary,
					"index_schema_version": version,
					"migrations_applied":   applied,
					"accuracy_mode":        cfg.Accuracy,
					"indexed":              false,
				}
				if carried != nil {
					doc["kept_invariants"] = keptInvariants
				}
				if seededFrom != "" {
					doc["seeded_from"] = seededFrom
				}
				if withClaude {
					doc["claude_hook"] = hookDid
				}
			}

			initSpin.Stop()
			out := cmd.OutOrStdout()
			if g.JSON {
				out = io.Discard
			}
			ui := NewUI(out)
			if wizard || withIndex {
				ui.BrandHeader("Setup Wizard", cfg.ProjectName)
			}
			if existed {
				_, _ = fmt.Fprintf(out, "Using the existing GraphLume index for %q; it is updated below.\n", cfg.ProjectName)
			} else {
				_, _ = fmt.Fprintf(out, "Initialized GraphLume for %q\n", cfg.ProjectName)
			}
			if seededFrom != "" {
				_, _ = fmt.Fprintf(out, "Started the index from %s; it is updated below.\n", seededWords)
			}
			if withClaude {
				printClaudeHookSetup(out, hookDid)
			}
			if carried != nil {
				if carried.db == nil {
					_, _ = fmt.Fprintf(out, "The old index could not be read, so no invariants were carried over; it stays at %s "+
						"(graphlume invariant export can read it once it is moved back).\n", primary+preForceSuffix)
				} else {
					_, _ = fmt.Fprintf(out, "kept %d invariant(s); the old index stays at %s until the next successful graphlume index\n",
						keptInvariants, primary+preForceSuffix)
				}
			}
			if !hasProjectFiles(cfg.RepoRoot) {
				_, _ = fmt.Fprintf(out, "No source files in %s yet, so the index will be empty. Run graphlume index after you add code.\n", cfg.RepoRoot)
			}
			if fsName, network := store.NetworkFileSystem(filepath.Dir(primary)); network {
				ui.Warn("The index is on a network file system (%s). SQLite's write-ahead log is not safe there: "+
					"two machines, or a container and its host, using this index can corrupt it. "+
					"Keep the project on a local disk if you can.", fsName)
			}

			// The guided setup runs whenever indexers would be installed, and
			// is offered at a terminal before a plain --index too. Without a
			// terminal it prints the plan and installs only what --yes covers.
			setupRan := false
			// One reader for every question init asks, so an answer typed
			// ahead is not lost to the first reader's buffer.
			in := bufio.NewReader(cmd.InOrStdin())
			// A temporary checkout's build (--at) writes to no one, so it
			// asks nothing: a question would wait unseen.
			// Non-interactive init --index still prints the indexer plan and
			// installs nothing: the help already promises that, and a silent
			// skip left TypeScript and Python at 0 exact edges with no offer.
			wantIndexers := !g.ephemeral && (!existed || force || cmd.Flags().Changed("indexers")) &&
				(withIndexers || withIndex)
			wantIndexers = wantIndexers && (!g.JSON || assumeYes)
			if wantIndexers {
				if note := indexer.HostPlatformProofNote(); note != "" {
					ui.Info("%s (a C++ or Ruby indexer you install yourself still works)", note)
				}
				runGuidedSetup(ctx, g, in, out, assumeYes, allowBuild)
				setupRan = true
				if ctx.Err() != nil {
					return errInterrupted
				}
			}

			// Semantic search comes before indexing, so that when it is on the
			// index pass embeds the symbols it writes. A failure never stops
			// the rest of the onboarding; --semantic reports it at the end.
			var semanticErr error
			if g.JSON && withSemantic {
				// An explicit flag is never silently ignored, JSON or not.
				res, err := g.enableSemantic(ctx, fetch.Ask{Explicit: true}, "", true, io.Discard)
				if err != nil {
					return enableFailure(res, err)
				}
				doc["semantic"] = res.report()
			} else if !g.JSON && !noSemantic && (withSemantic || wizard) {
				semanticErr = runInitSemantic(ctx, g, in, out, ui, initSemantic{
					explicit: withSemantic, assumeYes: assumeYes, embedNow: !withIndex,
					recheck: !existed || force || cmd.Flags().Changed("indexers"),
				})
				if ctx.Err() != nil {
					return errInterrupted
				}
			}
			if existed && !force && !wantIndexers && withIndex {
				ui.Info("Existing toolchain setup preserved; running incremental index update (pass --indexers or --force to re-check).")
			}

			// Before the index pass: written after it, the comment made every
			// answer say the file on disk differs from the index.
			if creatingForIndex(ctx) {
				// index created this index: the user's files stay as they are.
			} else if err := tagConfigSchema(cfg.RepoRoot); err != nil {
				g.Log().Warn("add the schema comment to "+config.RepoConfigName, "error", err)
			}

			if withIndex {
				// The graph is published before any vector: the index
				// passes below defer them, and the embedding job writes
				// them once the graph answers.
				g.setEmbedDeferred(true)
				_, _ = fmt.Fprintln(out)
				ui.StepHeader(1, 2, "Indexing codebase files")
				g.nestedAfterResolve = true
				idxCmd := newIndexCmd(g)
				idxCmd.Annotations = map[string]string{"caller": "init"}
				forwardMemoryFlags(idxCmd, workers, memLimit)
				idxCmd.SetContext(ctx)
				idxCmd.SetOut(out)
				idxCmd.SetErr(cmd.ErrOrStderr())
				if err := idxCmd.RunE(idxCmd, nil); err != nil {
					return fmt.Errorf("initial index: %w", err)
				}

				_, _ = fmt.Fprintln(out)
				ui.StepHeader(2, 2, "Resolving cross-file reference graph")
				resCmd := newResolveCmd(g)
				forwardMemoryFlags(resCmd, workers, memLimit)
				if allowBuild {
					_ = resCmd.Flags().Set("allow-repo-build", "true")
				}
				resCmd.SetContext(ctx)
				resCmd.SetOut(out)
				resCmd.SetErr(cmd.ErrOrStderr())
				if err := resCmd.RunE(resCmd, nil); err != nil {
					return fmt.Errorf("initial resolve: %w", err)
				}
				// Known limit: embedding is deferred, so the committed index
				// holds no vector yet, and a committed index is never
				// replaced; a worktree seeded from it runs its own embedding
				// job. Committing here keeps the graph shared the moment it
				// answers, before init writes its own files.
				commitToSharedStore(ctx, g, shared, primary)
				g.markEmbeddingPending(ctx)
				if !allowBuild {
					writeJavaProofNote(out, ctx, cfg.RepoRoot)
				}
				if counts := indexedLanguageCounts(ctx, g); counts != nil {
					writeHeuristicOnlyNote(out, counts)
				}
				if doc != nil {
					doc["indexed"] = true
				}
				// Indexed and resolved: sub-folders' own indexes are covered.
				if len(g.nestedFound) > 0 {
					home, _ := os.UserHomeDir()
					nested := removeNestedIndexes(cfg.RepoRoot, home, g.nestedFound)
					g.nestedFound = nil
					_, _ = fmt.Fprintln(out)
					writeNestedOutcomes(out, cfg.ProjectName, nested)
					if doc != nil {
						doc["nested_indexes"] = nested
					}
				}
			}

			// Wire installed coding agents and guidance only after indexing &
			// resolution succeed so no agent points at an empty index.
			if withAgents {
				home, err := os.UserHomeDir()
				if err == nil {
					spec := serverSpec(cfg.RepoRoot, askedProfile(cmd, profileFlag))
					results, _ := installClients(home, cfg.RepoRoot, spec, false, false, localOnly, clientFlag)
					if doc != nil {
						doc["agents"] = results
					}
					_, _ = fmt.Fprintln(out)
					ui.Header("Coding Agents & IDE Setup")
					if g.Verbose {
						written := printInstallResults(out, results, false)
						if written > 0 {
							ui.Success("Registered GraphLume MCP server in detected coding agents.")
						}
					} else {
						printInstallSummary(out, results)
					}
				} else if doc != nil {
					doc["agents"] = nil
				}
			} else if doc != nil {
				doc["agents"] = nil
			}

			if withAll && !noStatusline {
				// Claude Code's status line, only where none is set.
				if home, err := os.UserHomeDir(); err == nil {
					state, err := initStatusline(home, cfg.RepoRoot, localOnly, out)
					if err != nil {
						g.Log().Warn("install status line", "error", err)
						state = "failed: " + err.Error()
					}
					if doc != nil {
						doc["statusline"] = state
					}
				}
			}

			if withRules {
				var said strings.Builder
				if err := injectAgentGuidanceTo(&said, cfg.RepoRoot, false, agentsMD); err != nil {
					g.Log().Warn("inject agent guidance", "error", err)
					if doc != nil {
						doc["rules"] = "failed: " + err.Error()
					}
				} else {
					if line := guidanceSummary(said.String()); line != "" {
						ui.Success("%s", line)
					}
					note := agentsMDSkipNote(said.String())
					if note != "" {
						noteLine(out, "Note: ", note)
					}
					if doc != nil {
						doc["rules"] = guidanceSummary(said.String())
						if note != "" {
							doc["agents_md"] = note
						}
					}
				}
			} else if doc != nil {
				doc["rules"] = nil
			}

			if withHooks {
				// Git hooks keep the index current on commits, merges, branch
				// switches and rebases with no process left running. A hook
				// directory inside the work tree (core.hooksPath = .husky) is
				// committed and shared with the team, so init does not edit
				// it unasked.
				switch {
				case !insideGitRepository(cfg.RepoRoot):
				case hooksInWorkTree(cfg.RepoRoot):
					noteLine(out, "Note: ", "this repository keeps its git hooks in the work tree (core.hooksPath), shared with everyone; "+
						"run 'graphlume hooks install' to add GraphLume's block to them")
					if doc != nil {
						doc["hooks"] = "skipped: hooks are in the work tree"
					}
				default:
					st, err := InstallCommitHook(cfg.RepoRoot, resolveOwnBinary(cfg.RepoRoot))
					switch {
					case err != nil:
						g.Log().Warn("install git hooks", "error", err)
						if doc != nil {
							doc["hooks"] = "failed: " + err.Error()
						}
					default:
						if !st.AlreadyCurrent {
							ui.Success("Git hooks installed: the index updates after commits, merges, branch switches and rebases")
						}
						if doc != nil {
							doc["hooks"] = "installed"
						}
					}
				}
			} else if doc != nil {
				doc["hooks"] = nil
			}

			// The agent configs and guidance just written (.mcp.json,
			// AGENTS.md) are files of the repository, written after the index
			// pass; without a second, incremental pass the index is out of
			// date the moment init returns, by init's own files.
			if withIndex && (withAgents || withRules) {
				// This pass prints nothing and can take half a minute on a
				// large Go repository (it type-checks again), so say so: a
				// silent pause here reads as a hang.
				spin := newProgressBar(cmd.ErrOrStderr(), "refresh", g.Quiet || g.JSON)
				spin.StartSpinTTYOnly("Refreshing the index with the files init just wrote...")
				refreshAfterOwnFiles(ctx, g)
				spin.Stop()
			}

			if withIndex {
				// The graph is committed and answering; now its vectors.
				g.setEmbedDeferred(false)
				if p := startEmbeddingJob(ctx, g, ui, out); p != nil && doc != nil {
					doc["embedding_job"] = p
				}
				if ctx.Err() != nil {
					return errInterrupted
				}
			}

			if !setupRan {
				setupHints(ctx, g, out)
			}

			if !insideGitRepository(cfg.RepoRoot) {
				_, _ = fmt.Fprintln(out)
				noteLine(out, "Note: ", cfg.RepoRoot+" is not a git repository, so answers that read history (owners, hotspots, bus-factor, impact over commits) are unavailable.")
			}
			if !withIndex {
				ui.NextSteps(cfg.ProjectName, existed)
			} else {
				printInitQualitySummary(ctx, g, out)
				_, _ = fmt.Fprintln(out)
				ui.Header("GraphLume is ready!")
				ui.NextSteps(cfg.ProjectName, true)
			}
			if doc != nil {
				if semanticErr != nil {
					doc["semantic_error"] = semanticErr.Error()
				}
				if err := emitJSON(cmd.OutOrStdout(), doc); err != nil {
					return err
				}
			}
			return semanticErr
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print every file init would write and every hook it would install, and write nothing")
	cmd.Flags().BoolVar(&planOnly, "plan", false, "walk only and report what indexing this repository would cover and cost (languages with proof tier, indexers found or missing, largest excluded trees, time, memory and size estimates), and write nothing")
	cmd.Flags().BoolVar(&force, "force", false, "recreate the index if it already exists")
	cmd.Flags().BoolVar(&g.keepNested, "keep-nested", false, keepNestedHelp)
	cmd.Flags().BoolVar(&withAll, "all", false, "run full onboarding wizard (guided compiler indexer setup, index, resolve, register agents, inject rules)")
	cmd.Flags().BoolVar(&withIndex, "index", false, "run initial indexing and symbol resolution passes")
	cmd.Flags().BoolVar(&withAgents, "agents", false, "auto-register MCP server with detected coding agents")
	cmd.Flags().StringVar(&hookMode, "hook", hookModeCommand, "with --claude: how the PreToolUse hook runs; mcp asks the running graphlume server instead of starting a process per tool call (needs a Claude Code that runs mcp_tool PreToolUse hooks; not yet verified against one)")
	cmd.Flags().BoolVar(&withClaude, "claude", false, "register GraphLume's PreToolUse hook in this project's .claude/settings.json (other hooks are kept), write a default .graphlume/pipeline.toml, and ignore .graphlume/tee/ in .gitignore and .claudeignore; not part of --all")
	cmd.Flags().BoolVar(&personal, "personal", false, "with --claude: register the hooks in .claude/settings.local.json, which Claude Code keeps out of the repository, instead of .claude/settings.json")
	cmd.Flags().StringSliceVar(&clientFlag, "client", nil, "register the MCP server only in the named clients (e.g. --client cursor,claude-code); implies --agents")
	cmd.Flags().StringVar(&ide, "ide", "", "all: register the MCP server in every supported coding agent and IDE detected on this machine (an alias of --agents)")
	_ = cmd.Flags().MarkDeprecated("ide", "use --agents, or --client <name>")
	cmd.Flags().BoolVar(&withRules, "rules", false, "inject agent guidance into existing agent instruction files (CLAUDE.md, .cursorrules, ...)")
	cmd.Flags().BoolVar(&agentsMD, "agents-md", false, "also create AGENTS.md or write the GraphLume block into it (opt-in; implies --rules)")
	cmd.Flags().BoolVar(&withIndexers, "indexers", false, "walk through the compiler indexers detected languages need, before indexing (implied by --all); says what each download is and asks first")
	cmd.Flags().BoolVar(&withSemantic, "semantic", false, "turn on semantic (by-meaning) search and embed the index, without asking (the flag is the consent); a build without the built-in model takes it from --model-dir or GRAPHLUME_MODEL_MIRROR, verified first (on an existing repository, run \"graphlume semantic enable\" instead)")
	cmd.Flags().BoolVar(&withHooks, "hooks", false, "install GraphLume's git hooks (post-commit, post-merge, post-checkout, post-rewrite), which update the index in the background (implied by --all)")
	cmd.Flags().BoolVar(&noStatusline, "no-statusline", false, "with --all, do not install GraphLume's Claude Code status line")
	cmd.Flags().BoolVar(&noHooks, "no-hooks", false, "with --all, do everything except installing git hooks")
	cmd.Flags().BoolVar(&noSemantic, "no-semantic", false, "with --all, do everything except the semantic search model")
	cmd.Flags().BoolVarP(&assumeYes, "yes", "y", false, "without a terminal, accept the default-yes offers: the small pinned, checksum-verified indexers and, with --all, the semantic search model; never a toolchain or a repository build")
	cmd.Flags().BoolVar(&allowBuild, "allow-repo-build", false, "let setup generate compile_commands.json by running the repository's own build, and let resolve run indexers that execute code the repository chooses")
	addMemoryFlags(cmd, &workers, &memLimit)
	cmd.Flags().BoolVar(&localOnly, "local", false, "write only project-scoped configs (.mcp.json, .cursor/mcp.json, ...)")
	cmd.Flags().BoolVar(&localOnly, "project-scope", false, "alias for --local")
	addProfileFlag(cmd, &profileFlag, string(config.DefaultProfile))
	addWorkspaceFlag(cmd, g)
	return cmd
}

// refreshAfterOwnFiles indexes, quietly and incrementally, what init wrote
// into the repository after its index pass. A failure is logged: the files
// are picked up by the next index, as any edit is.
func refreshAfterOwnFiles(ctx context.Context, g *Global) {
	idx := newIndexCmd(g)
	idx.Annotations = map[string]string{"caller": "init"}
	idx.SetContext(ctx)
	idx.SetOut(io.Discard)
	idx.SetErr(io.Discard)
	if err := idx.RunE(idx, nil); err != nil {
		g.Log().Warn("index the files init wrote", "error", err)
	}
}

// initSemantic says how init's semantic step may obtain consent.
type initSemantic struct {
	// explicit is --semantic: the flag is the consent, and a failure is an
	// error. Without it (the --all wizard) a failure is a warning.
	explicit  bool
	assumeYes bool
	// embedNow embeds the index that already exists; false when init
	// indexes next and that pass embeds.
	embedNow bool
	// recheck is a run that sets up again (a new project, --force or
	// --indexers): only then is an earlier no asked again, as for the
	// indexers. A plain re-run keeps every earlier answer.
	recheck bool
}

// runInitSemantic is init's semantic step. It returns an error only for an
// explicit --semantic; the --all wizard warns and carries on.
func runInitSemantic(ctx context.Context, g *Global, in *bufio.Reader, out io.Writer, ui *UI, o initSemantic) error {
	ask := fetch.Ask{Explicit: o.explicit, AssumeYes: o.assumeYes}
	if !o.explicit {
		ask.Interactive = setupInteractive()
		ask.Prompt = newSemanticPrompter(in, out).prompt
	}
	_, _ = fmt.Fprintln(out)
	// A no given at this question before is asked again at a terminal with
	// no as the default, as a declined indexer is offered again, and in the
	// same runs (o.recheck): Enter keeps it off, and only a typed yes (never
	// --yes) turns it on. Otherwise it is skipped; `semantic enable` and
	// --semantic still turn it on.
	uc, ucErr := config.UserConfigPath()
	if !o.explicit && ucErr == nil {
		if pin, ok := lookupSemanticPin(semanticDefaultName); ok {
			if c, err := config.ReadSemanticConsent(uc); err == nil && !c.Covers(pin.ModelID, pin.SHA256) && c.Declined(pin.SHA256) {
				reask := ask.Interactive && o.recheck
				if reask {
					p := newSemanticPrompter(in, out)
					p.declinedBefore = true
					ask.Prompt = p.prompt
					ask.AssumeYes = false
				} else if ui.color {
					ui.ActionNotice("info", "Semantic search skipped", "you declined it before", nil, "Enable at any time", "graphlume semantic enable")
				} else {
					_, _ = fmt.Fprintf(out, "Semantic search: skipped; you declined it before (`graphlume semantic enable` turns it on).\n")
				}
				if !reask {
					return nil
				}
			}
		}
	}
	res, err := g.enableSemantic(ctx, ask, "", o.embedNow, out)
	if err != nil {
		if ctx.Err() != nil {
			return err // the caller reports the interruption
		}
		if o.explicit {
			return enableFailure(res, err)
		}
		msg := enableFailure(res, err).Error()
		ui.Warn("%s", strings.ToUpper(msg[:1])+msg[1:])
		_, _ = fmt.Fprintf(out, "Everything else is set up. Run `graphlume semantic enable` to try again.\n")
		return nil
	}
	if !res.Outcome.Enabled {
		if res.Outcome.Declined && ucErr == nil {
			if err := config.RememberSemanticDeclined(uc, res.Pin.SHA256); err != nil {
				ui.Warn("Could not remember that you declined semantic search (%v); the next init asks again.", err)
			}
		}
		if ui.color && res.Outcome.Skipped != "" {
			msg := res.Outcome.Skipped
			ui.Info("%s", strings.ToUpper(msg[:1])+msg[1:])
		} else {
			_, _ = fmt.Fprintf(out, "%s\n", res.Outcome.Skipped)
		}
		return nil
	}
	res.print(ui)
	return nil
}

func printInitQualitySummary(ctx context.Context, g *Global, out io.Writer) {
	db, err := openReadOnly(ctx, g.DBPath())
	if err != nil {
		return
	}
	defer func() { _ = db.Close() }()

	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return
	}
	var edges int64
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM edges_v WHERE index_run_id = ?`, run.ID).Scan(&edges); err != nil || edges == 0 {
		return
	}
	st := statusReport{Edges: edges}
	if goFiles, checked, exactEdges, err := reg.GoTypesCoverage(ctx, run.ID, gotypes.Detail); err == nil && goFiles > 0 {
		st.GoTypes = &goTypesStatus{GoFiles: goFiles, FilesWithProof: checked, ExactEdges: exactEdges}
		if graded, err := reg.GoFilesWithOnlyGradedCode(ctx, run.ID, gotypes.Detail); err == nil {
			st.GoTypes.GradedOnlyFiles = graded
		}
	}
	if langs, err := reg.CompilerCoverage(ctx, run.ID, gotypes.Detail); err == nil {
		for _, l := range langs {
			if l.Language != "go" && !documentLanguage[l.Language] {
				st.Compiler = append(st.Compiler, l)
			}
		}
	}
	es, _ := enrich.Load(filepath.Dir(g.DBPath()))
	if v := qualityVerdictWith(st, es); v != "" {
		writeQualityVerdict(out, v)
	}
}

// setAsideIfCorrupt moves a damaged index, with its WAL and shared-memory
// files, to a dated backup beside it and returns the backup's path; older
// backups are pruned (pruneSetAside). An index
// that opens and passes SQLite's quick check is left alone ("" is returned).
//
// Only damage moves it: SQLite saying the file is not a readable database
// (store.IsCorrupt) or quick_check failing. An index that cannot be opened
// or read for another reason (no permission, locked, busy, a directory it
// cannot open) is reported as an error and left where it is: setting it
// aside would discard a good index.
func setAsideIfCorrupt(ctx context.Context, primary string) (string, error) {
	damaged := false
	db, err := store.Open(ctx, store.Options{Path: primary, ReadOnly: true})
	if err != nil {
		if !store.IsCorrupt(err) {
			return "", fmt.Errorf("open the index at %s to check it: %w", primary, err)
		}
		damaged = true
	} else {
		var verdict string
		err := db.DB.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&verdict)
		_ = db.Close()
		switch {
		case err != nil && !store.IsCorrupt(err):
			return "", fmt.Errorf("check the index at %s: %w", primary, err)
		case err != nil || verdict != "ok":
			damaged = true
		}
	}
	if !damaged {
		return "", nil
	}
	backup, err := store.SetAside(primary, "damaged", time.Now())
	if err != nil {
		return "", fmt.Errorf("move the damaged index aside: %w", err)
	}
	pruneSetAside(primary, time.Now())
	return backup, nil
}

// hasProjectFiles reports whether root holds anything besides what GraphLume
// and the agents it configures write there.
func hasProjectFiles(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return true
	}
	own := map[string]bool{".git": true, IndexDir: true, "AGENTS.md": true, "CLAUDE.md": true, ".mcp.json": true,
		".cursor": true, ".vscode": true, ".graphlume.yml": true, ".gitignore": true, ".claude": true, ".claudeignore": true}
	for _, e := range entries {
		if !own[e.Name()] {
			return true
		}
	}
	return false
}

// insideGitRepository reports whether root or a directory above it has .git.
func insideGitRepository(root string) bool {
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil { //nolint:gosec // G703: the project root and its parents, joined with a fixed name
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

// writeHeuristicOnlyNote tells the user which of the indexed languages have no
// compiler-backed indexer. counts maps a language to its indexed file count.
// It reports whether it wrote.
func writeHeuristicOnlyNote(out io.Writer, counts map[string]int) bool {
	var names []string
	for _, l := range indexer.HeuristicOnlyLanguages() {
		if counts[l] > 0 {
			names = append(names, indexer.HeuristicOnlyDisplay(l))
		}
	}
	if len(names) == 0 {
		return false
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintf(out, "%s: heuristic only. No compiler-backed indexer exists for it yet, so its call and reference edges stay graded, never exact.\n", strings.Join(names, ", "))
	return true
}

// writeJavaProofNote names the command that gives a Java or Kotlin repository
// compiler proof. scip-java runs the repository's own Maven or Gradle build,
// so it never runs unasked: either the user opts in with --allow-repo-build,
// or the build runs in a Docker container. It reports whether it wrote.
func writeJavaProofNote(out io.Writer, ctx context.Context, root string) bool {
	projects, err := indexer.Detect(ctx, root)
	if err != nil {
		return false
	}
	var java, kotlinWithoutProof bool
	for _, p := range projects {
		if p.Language == indexer.LangJava && indexer.JavaBuildCovered(p) {
			java = true
			kotlinWithoutProof = kotlinWithoutProof || !indexer.KotlinCovered(p)
		}
	}
	if !java {
		return false
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "Java and Kotlin: compiler proof needs the repository's own build to run.")
	_, _ = fmt.Fprintln(out, "  Run `graphlume resolve --allow-repo-build`, or set accuracy.indexers.runner to docker to build in a Docker container.")
	if kotlinWithoutProof {
		_, _ = fmt.Fprintln(out, "  Any Kotlin files get proof under a Gradle build only; under Maven they stay graded.")
	}
	return true
}

// indexedLanguageCounts reads the per-language file counts of the current run,
// or nil when there is no readable index.
func indexedLanguageCounts(ctx context.Context, g *Global) map[string]int {
	db, err := openReadOnly(ctx, g.DBPath())
	if err != nil {
		return nil
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	run, err := reg.CurrentRun(ctx)
	if err != nil {
		return nil
	}
	counts, err := reg.LanguageCounts(ctx, run.ID)
	if err != nil {
		return nil
	}
	return counts
}
