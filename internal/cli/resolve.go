package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/lsp"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

// resolveBatchSize is how many edges `resolve` buffers before it writes (and
// four times as many reference outcomes). The pipeline's own default is 2,000.
// Every write is a transaction that updates the reference and edge indexes at
// random positions, so a larger batch visits each index page once per batch
// instead of once per few thousand rows: on the 8,800-file server module of
// Elasticsearch the outcome writes took 112 s at 2,000 and 86 s at 20,000.
const resolveBatchSize = 25_000

func newResolveCmd(g *Global) *cobra.Command {
	var minConfidence string
	var noSCIP bool
	var withLSP bool
	var accuracy string
	var allowBuild bool
	var reResolve bool
	var resolveTimeout time.Duration
	var foreground bool
	var workers int
	var memLimit string

	cmd := &cobra.Command{
		Use:   "resolve",
		Short: "Bind extracted references to their definitions",
		Long: `Resolves references to symbol definitions, building the call graph.

Indexing extracts references but cannot bind them: doing so requires the
complete symbol table, which does not exist until every file is parsed.

Every binding records the evidence that justified it and a confidence level.
The heuristic pass never produces 'exact' confidence: that is reserved for what
a compiler proved. Two things can: a SCIP index found in the project root, and,
for Go, the standard library's own type checker, which resolve runs by default
(accuracy auto or exact) after the heuristic pass, with no tool to install. It
checks the host platform's view of the code, raises the heuristic edges it
confirms to exact, adds the ones the heuristic could not bind, and withdraws
heuristic call edges it proves false.

For the other languages (accuracy auto or exact), resolve runs the compiler
indexer already installed for each project, as 'graphlume indexers list'
shows it: scip-typescript, scip-python, scip-clang (C and C++, needs a
compile_commands.json), rust-analyzer (a single Cargo package) and scip-java
where the plan allows it. Java (in a container too), C/C++ and Rust execute code the
repository chooses, so they run only with --allow-repo-build, which only your
command line sets. When a language with many files has no
indexer installed, resolve says so and prints the command; it never installs. It installs nothing and runs nothing the plan marks blocked. Each index is
written under .graphlume/scip/ and imported; one whose inputs have not changed
since it was written is imported again without being re-run. --accuracy fast
skips all of it.

Pass --lsp to also query installed language servers (clangd, gopls, pyright,
typescript-language-server, rust-analyzer, jdtls, csharp-ls, ruby-lsp,
phpactor) for remaining ambiguous call sites (requires --allow-repo-build for
servers that evaluate project build files).`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateMemoryFlags(workers, memLimit); err != nil {
				return err
			}
			limiter, err := newIndexMemoryLimit(memLimit, g.Log())
			if err != nil {
				return err
			}
			defer limiter.Restore()
			ctx := cmd.Context()
			cfg := g.Config()
			start := time.Now()
			stopProfile := startResolveProfile(os.Getenv(resolveProfileEnv))
			defer stopProfile()

			dbPath := g.DBPath()
			if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
				return errNoIndex(dbPath)
			}
			announceEnrichment(g, cmd.OutOrStdout())
			hold, done, err := holdIndex(ctx, dbPath, cfg.Freshness.Fair())
			if err != nil {
				return err
			}
			defer done()
			db, err := openWritable(ctx, g, dbPath)
			if err != nil {
				return err
			}
			defer func() { _ = db.Close() }()

			reg := registry.New(db)
			run, err := reg.CurrentRun(ctx)
			if err != nil {
				// Distinguish "nothing indexed yet" from "the database is
				// locked or corrupt". Collapsing both into one message sent
				// users to re-run indexing when the real problem was a held
				// lock, which indexing would also hit.
				if errors.Is(err, registry.ErrNoCommittedRun) {
					return fmt.Errorf("no committed index — run 'graphlume index' first")
				}
				return fmt.Errorf("read current index revision: %w", err)
			}

			switch accuracy {
			case "", string(config.AccuracyFast), string(config.AccuracyAuto), string(config.AccuracyExact):
			default:
				return fmt.Errorf("--accuracy %q: want fast, auto or exact", accuracy)
			}
			min := model.Confidence(minConfidence)
			if minConfidence != "" && !min.Valid() {
				return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
			}

			// Resolve rewrites most of the run's edges and sums the file
			// rollups whole when it finishes; until then their triggers need
			// not record each write.
			if err := reg.MarkFileRollupStale(ctx, run.ID); err != nil {
				return err
			}

			// What --re-resolve cleared, for the JSON answer.
			var refsReset, edgesDropped int
			if reResolve {
				stopReset := busy(cmd.OutOrStdout(), g, "Clearing heuristic resolutions")
				refsReset, edgesDropped, err = reg.ResetHeuristicResolutions(ctx, run.ID)
				stopReset()
				if err != nil {
					return fmt.Errorf("reset heuristic resolutions: %w", err)
				}
				if !g.Quiet && !g.JSON {
					fmt.Fprintf(cmd.OutOrStdout(), "Reset %d heuristic reference(s), dropped %d heuristic edge(s) for re-resolution\n", refsReset, edgesDropped)
				}
			}

			// Deployment units join to endpoints in the same pass, and the
			// summary is captured rather than dropped: "0 endpoints bound" and
			// "no manifests declare a build context" are different facts, and a
			// user who cannot tell them apart will read the first as a bug.
			var infra pipeline.InfraBindSummary
			var eventsMerged int
			ui := NewUI(cmd.OutOrStdout())
			var bar *progressBar
			if !g.Quiet && !g.JSON {
				bar = newProgressBar(cmd.OutOrStdout(), "Binding cross-file references", false)
			}
			endBind := phasetrace.Begin("resolve", "bind references")
			stats, err := pipeline.Resolve(ctx, reg, run.ID, pipeline.ResolveOptions{
				MinConfidence: min,
				BatchSize:     resolveBatchSize,
				RepoRoot:      cfg.RepoRoot,
				OnProgress: func(done int64) {
					if bar != nil {
						bar.Update(done, run.FilesIndexed)
					}
				},
				OnInfraUnits:   func(s pipeline.InfraBindSummary) { infra = s },
				OnEventsMerged: func(n int) { eventsMerged = n },
			})
			endBind()
			if err != nil {
				if bar != nil {
					bar.Stop()
				}
				if ctx.Err() != nil {
					return &stoppedError{msg: "resolve stopped: " + ctx.Err().Error(),
						detail: "References bound so far are kept; graphlume resolve finishes the rest."}
				}
				return err
			}
			if bar != nil {
				bar.Finish("Bound references across codebase files")
			}
			stopLink := busy(cmd.OutOrStdout(), g, "Linking database queries and configuration keys")
			external, err := reg.ExternalReferences(ctx, run.ID)
			if err != nil {
				stopLink()
				return err
			}

			// Table accesses bind in the same pass, for the same reason
			// references do: the table a query names may be declared by a file
			// parsed long after the query was. Doing it here rather than in a
			// command of its own means a user who runs `resolve` gets a
			// complete graph, instead of a graph that is complete except for
			// the part nobody remembered to run.
			access, err := reg.BindTableAccesses(ctx, run.ID)
			if err != nil {
				stopLink()
				return err
			}
			cfgUse, err := reg.BindConfigUsages(ctx, run.ID)
			if err == nil {
				_, err = pipeline.BindDeclared(ctx, reg, run.ID, cfg.RepoRoot)
			}
			stopLink()
			if err != nil {
				return err
			}
			if !g.Quiet && !g.JSON && (access.Bound > 0 || cfgUse.Bound > 0) {
				ui.Success("Linked %d database queries and %d configuration keys", access.Bound, cfgUse.Bound)
			}

			// An index.scip in the project root or .graphlume/ is reported and
			// never imported: it came with the repository, and exact is for
			// what a compiler run of ours proved. Saying so matters, because
			// a silent skip reads as "no SCIP index was present".
			scipOut := scipAutoOutcome{}
			if !noSCIP {
				scipOut = findRepoSCIP(g, cfg.RepoRoot)
			}

			// The compiler pass for Go, built in: the standard library's own
			// type checker, no tool to install. `fast` skips it, and so does a
			// repository with no Go.
			mode := cfg.Accuracy
			if accuracy != "" {
				mode = config.AccuracyMode(accuracy)
			}
			var lspOut lsp.BridgeOutcome
			var goOut pipeline.GoTypesOutcome
			var ciOut pipeline.CompilerIndexOutcome
			// background: the compiler indexers are left to `graphlume
			// enrich`, started once this command has written its result.
			background := false
			if mode != config.AccuracyFast {
				if withLSP {
					stopLSP := busy(cmd.OutOrStdout(), g, "Querying language servers")
					defer stopLSP()
					lspOut = lsp.RunLSPBridge(ctx, reg, run.ID, lsp.BridgeOptions{
						Root:           cfg.RepoRoot,
						Logger:         g.Log(),
						AllowRepoBuild: allowBuild,
						Restrictions:   cfg.Restrictions,
						PassEnv:        cfg.IndexerPassEnv,
					})
				}
				stopGo := func() {}
				if !g.Quiet && !g.JSON && hasGoFiles(ctx, reg, run.ID) {
					stopGo = whileRunning(ui, "Type-checking Go packages")
				}
				endGo := phasetrace.Begin("resolve", "go/types")
				goOut = pipeline.CheckGoTypes(ctx, reg, run.ID, pipeline.GoTypesOptions{Root: cfg.RepoRoot, Workers: workers, GOOS: cfg.GoGOOS, Tags: cfg.GoBuildTags})
				endGo()
				stopGo()
				if ctx.Err() != nil {
					// Stopped mid-check: its figures describe a pass that
					// did not finish, so they are not reported as one.
					return &stoppedError{msg: "resolve stopped: " + ctx.Err().Error(),
						detail: "References bound so far are kept; graphlume resolve finishes the rest."}
				}
				if !g.Quiet && !g.JSON && goOut.Ran {
					ui.Success("go/types: %d package(s) checked (%d exact edges confirmed/added)", goOut.Check.Packages, goOut.Import.Edges.Upgraded+goOut.Import.Edges.Inserted)
				}
				// The same for every other language that has a compiler
				// indexer installed: run it, or reuse its last index when
				// nothing it reads has changed, and import what it left.
				ciCfg := cfg
				ciCfg.Accuracy = mode
				background = !g.noExternalCompilers && backgroundEnrichment(g, foreground)
				var progress *compilerProgress
				if !g.Quiet && !g.JSON {
					progress = newCompilerProgress(ui)
				}
				if !background && !g.noExternalCompilers {
					traced := newTraceSteps()
					ciStarted := time.Now()
					ranFailed := map[string]bool{}
					var letGo sync.Once
					ciOpts := pipeline.CompilerIndexOptions{
						Root: cfg.RepoRoot, Config: ciCfg, Logger: g.Log(), AllowRepoBuild: allowBuild,
						Timeout: resolveTimeout,
						OnStepStart: func(step indexer.Step, _, total int) {
							letGo.Do(func() { letGoForIndexers(ctx, g, reg, run.ID, hold) })
							traced.started(step)
							if progress != nil {
								progress.started(step, total)
							}
						},
						OnStepDone: func(step indexer.Step, _, total int, d time.Duration, cached bool, err error) {
							traced.finished(step)
							if err != nil && !cached {
								ranFailed[step.Project.Dir+"\x00"+string(step.Indexer)] = true
							}
							switch {
							case progress == nil:
							case cached:
								progress.reused(step)
							default:
								progress.finished(step, total, d, err)
							}
						},
						OnPhase: func(what string) {
							traced.nextPhase(what)
							if progress != nil {
								progress.phaseStarted(what)
							}
						},
					}
					if !hold.lent {
						ciOpts.BeforeImport = func(ctx context.Context) (int64, func(), error) {
							if err := hold.take(ctx); err != nil {
								return 0, nil, err
							}
							cur, err := reg.CurrentRun(ctx)
							if err != nil {
								hold.letGo()
								return 0, nil, err
							}
							return cur.ID, hold.letGo, nil
						}
						ciOpts.ShouldYield = func() bool {
							return indexLockWaiters(filepath.Join(filepath.Dir(dbPath), "reindex.lock"), cfg.Freshness.Fair())
						}
					}
					ciOut = pipeline.RunCompilerIndexers(ctx, reg, run.ID, ciOpts)
					traced.close()
					if progress != nil {
						progress.stop()
					}
					if ctx.Err() == nil {
						// The figures below are read and stored under the
						// lock, for the run there is now: a full index may
						// have replaced the one this command began with.
						if err := hold.take(ctx); err != nil {
							return err
						}
						if run, err = reg.CurrentRun(ctx); err != nil {
							return fmt.Errorf("read current index revision: %w", err)
						}
						if n := len(ciOut.Changed); n > 0 && !g.Quiet && !g.JSON {
							ui.Warn("%s changed while the indexers ran and got no compiler proof; graphlume resolve adds it", plural(n, "1 file", fmt.Sprintf("%d files", n)))
						}
						recordForegroundCompilers(g, run.ID, ciStarted, ciOut, ranFailed)
					}
					if err := ctx.Err(); err != nil {
						// Ctrl-C: the stopped runs are not failures, and
						// counting what is left would only fail next.
						return &stoppedError{msg: "resolve stopped: " + err.Error(),
							detail: "References bound so far are kept; graphlume resolve finishes the rest."}
					}
				}
			}

			// Counting and summing over every edge: on a repository with
			// millions of references this takes a while, and is the last
			// thing before the report.
			stopFinishing := func() {}
			if !g.Quiet && !g.JSON {
				stopFinishing = whileRunning(ui, "Counting edges and saving the graph's figures")
			}
			endCount := phasetrace.Begin("resolve", "count edges")
			stopFinishing = func(stop func()) func() { return func() { endCount(); stop() } }(stopFinishing)
			ciMode := cfg
			ciMode.Accuracy = mode
			sugg := withoutUnindexable(suggestedIndexers(ctx, reg, run.ID, ciMode), ciOut.Steps)
			unread := withoutCompilerPass(ctx, reg, run.ID, ciMode, ciOut.Planned)

			// Counted from the table, after every pass above has written to
			// it, so the edge figures describe the graph a query will now
			// read. See registry.ReferenceEdgeTiers for why they are not the
			// per-tier reference counts.
			edgeTiers, edgeTotal, err := reg.ReferenceEdgeTiers(ctx, run.ID)
			if err != nil {
				stopFinishing()
				return err
			}
			// The figure above counts call, construction, reference and type
			// edges. Every other kind (writes, reads, imports, routes) is in
			// the index too, and status counts it, so the difference is said.
			var edgesInIndex int64
			if counts, cerr := reg.Counts(ctx, run.ID); cerr == nil {
				edgesInIndex = counts.Edges
			}

			// Every pass above has written; store the figures every relationship
			// answer opens with, so a question does not recompute them.
			if err := reg.RefreshRunStats(ctx, run.ID); err != nil {
				stopFinishing()
				return err
			}
			// Resolution changed how references split by resolution and
			// how many edges each symbol has; the planner should know.
			_ = reg.Analyze(ctx)
			// The reference figures too are read after every pass: go/types
			// and the compiler imports add and bind references, and reading
			// them before those passes made the first resolve of an index
			// report one reference fewer than every later resolve of it.
			rs, err := reg.ResolutionStats(ctx, run.ID)
			if err != nil {
				stopFinishing()
				return err
			}
			// And the file rollups the Map reads, summed from the same edges.
			rollupStart := time.Now()
			if err := reg.RefreshFileRollup(ctx, run.ID); err != nil {
				stopFinishing()
				return err
			}
			g.Log().Debug("file rollup summed", "duration_ms", time.Since(rollupStart).Milliseconds())
			// Resolve can fold and add symbols (event topics, mounted
			// routes), so the vectors are brought up to date under the same
			// lock. Off unless the user consented; never fails the resolve.
			g.semanticRuntime().embed(ctx, reg, run.ID)
			// Rewriting references and edges frees pages; give them back
			// when there are enough to be worth it.
			reclaimed := g.compactPolicy().after(ctx, reg)
			stopFinishing()

			if g.JSON {
				doc := map[string]any{
					"project": cfg.ProjectName, "index_run": run.ID,
					"references": rs.Total, "resolved": rs.Resolved,
					"ambiguous": rs.Ambiguous, "unresolved": rs.Unresolved,
					// external is the part of unresolved that was shown to
					// leave the repository; instantiations the part of
					// resolved recorded as INSTANTIATES rather than CALLS.
					"external":       external,
					"instantiations": stats.Instantiations,
					"events_merged":  eventsMerged,
					// A8 — how much of `ambiguous` is "too common to weigh"
					// rather than "two candidates and no evidence". See
					// infer.Stats.
					"cap_exceeded": stats.CapExceeded,
					"cap_dropped":  stats.CapDropped,
					// Names with more definitions than are read for one name,
					// and the references whose first answer, made from the
					// cut list, was taken back (infer.Stats.CapTruncated).
					"cap_truncated_names": stats.TruncatedNames,
					"cap_truncated":       stats.CapTruncated,
					// binding_rate is the published coverage number, and the
					// only rate emitted here (capability.CoverageFloor says
					// why). ResolutionStats.Rate is deliberately absent: two
					// rates in one payload is how a consumer ends up quoting
					// the one this project does not stand behind.
					//
					// Two different things were published under "edges" and
					// "by_confidence": the edges this pass wrote, and the
					// REFERENCES this pass bound per tier. Both keys keep their
					// meaning, and the graph's own figures are added beside
					// them under names that say what they count.
					"edges":    stats.Edges,
					"bindable": rs.Bindable(), "binding_rate": rs.BindingRate(),
					"by_confidence":       stats.ByConfidence,
					"edges_total":         edgeTotal,
					"edges_by_confidence": edgeTiers,
					"table_accesses": map[string]any{
						"total": access.Total, "bound": access.Bound,
						"unbound": access.Unbound, "edges": access.Edges, "orm_models": access.Models, "orm_models_bound": access.ModelsBound,
						"unbound_tables": access.UnboundTables,
					},
					"config_usages": map[string]any{
						"total": cfgUse.Total, "bound": cfgUse.Bound,
						"unbound": cfgUse.Unbound, "edges": cfgUse.Edges,
					},
					"deployment_units": map[string]any{
						"units": infra.Units, "with_context": infra.WithContext,
						"endpoints": infra.Endpoints, "bound": infra.Bound,
						"ambiguous": infra.Ambiguous, "edges": infra.Edges,
					},
					"scip":               scipOut.json(),
					"lsp_bridge":         lspBridgeJSON(lspOut),
					"go_types":           goTypesJSON(mode, goOut),
					"compiler_indexers":  compilerIndexersJSON(mode, ciOut),
					"suggested_indexers": sugg,
					"no_compiler_pass":   unread,
					"reclaimed_bytes":    reclaimed,
					"duration_ms":        time.Since(start).Milliseconds(),
				}
				if reResolve {
					doc["heuristic_references_reset"] = refsReset
					doc["heuristic_edges_dropped"] = edgesDropped
				}
				if err := emitJSON(cmd.OutOrStdout(), doc); err != nil {
					return err
				}
				return indexerTimeoutExit(cmd, ciOut)
			}
			out := cmd.OutOrStdout()
			ui = NewUI(out)
			if ui.color {
				resolveSummary{
					Project: cfg.ProjectName, RunID: run.ID, Duration: time.Since(start),
					Refs: rs, Pass: stats, External: external,
					EdgeTotal: edgeTotal, EdgeTiers: edgeTiers,
					Access: access, Config: cfgUse, Infra: infra,
					Mode: mode, SCIP: scipOut, LSP: lspOut, GoTypes: goOut,
					Compilers: ciOut, ShowCompilers: !background,
					Unread: unread, Suggestions: sugg, Quiet: g.Quiet,
				}.render(out, ui)
			} else {
				fmt.Fprintf(out, "Resolved %s (revision %d)\n", cfg.ProjectName, run.ID)
				fmt.Fprintf(out, "  References:  %d\n", rs.Total)
				fmt.Fprintf(out, "  Resolved:    %d (%.1f%% of the %d that name something this index defines)\n",
					rs.Resolved, rs.BindingRate()*100, rs.Bindable())
				var boundNow int64
				for _, n := range stats.ByConfidence {
					boundNow += n
				}
				if boundNow > 0 {
					label := "by confidence:"
					if boundNow != rs.Resolved {
						label = fmt.Sprintf("%d bound in this pass, by confidence:", boundNow)
					}
					fmt.Fprintf(out, "    %s\n", label)
					for _, c := range []model.Confidence{model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow} {
						if n := stats.ByConfidence[c]; n > 0 {
							fmt.Fprintf(out, "      %-8s %d\n", string(c)+":", n)
						}
					}
				}
				fmt.Fprintf(out, "  Ambiguous:   %d\n", rs.Ambiguous)
				if stats.CapDropped > 0 {
					fmt.Fprintf(out, "    %d had more candidates than the cap allows and were left unbound", stats.CapDropped)
					if rescued := stats.CapExceeded - stats.CapDropped; rescued > 0 {
						fmt.Fprintf(out, " (%d more exceeded it and the receiver narrowed them to a binding)", rescued)
					}
					fmt.Fprintln(out)
				}
				if note := truncationNote(stats); note != "" {
					fmt.Fprintf(out, "    %s\n", note)
				}
				fmt.Fprintf(out, "  Unresolved:  %d  (no definition of that name is indexed: code outside this\n", rs.Unresolved)
				fmt.Fprintf(out, "               repository, or code in it that the index did not extract)\n")
				if external > 0 {
					fmt.Fprintf(out, "    %d shown to leave this repository (a standard-library or dependency call)\n", external)
				}
				if eventsMerged > 0 {
					fmt.Fprintf(out, "  Events:      %d duplicate event-topic symbol(s) merged into one node per topic (symbol count is now %d lower than `index` printed)\n",
						eventsMerged, eventsMerged)
				}
				if stats.Instantiations > 0 {
					fmt.Fprintf(out, "  Constructs:  %d of the resolved calls create a type (INSTANTIATES, not CALLS)\n", stats.Instantiations)
				}
				fmt.Fprintf(out, "  Edges:       %d", edgeTotal)
				switch {
				case edgeTotal > 0 && stats.Edges == edgeTotal:
					fmt.Fprintf(out, "  (one per caller and definition; references between the same pair share one)\n")
				case edgeTotal > 0 && stats.Edges > 0:
					fmt.Fprintf(out, "  (this pass wrote %d; the rest were already there)\n", stats.Edges)
				case edgeTotal > 0:
					fmt.Fprintf(out, "  (this pass found nothing new to bind)\n")
				default:
					fmt.Fprintln(out)
				}
				for _, c := range []model.Confidence{
					model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow,
				} {
					if n := edgeTiers[c]; n > 0 {
						fmt.Fprintf(out, "    %-8s %d\n", string(c)+":", n)
					}
				}
				if other := edgesInIndex - edgeTotal; other > 0 {
					fmt.Fprintf(out, "    and %d edge(s) of other kinds (writes, reads, imports, routes and the like): %d in the index in all\n",
						other, edgesInIndex)
				}
				if access.Total > 0 {
					fmt.Fprintf(out, "  Data access: %d statement(s), %d bound to a declared table, %d edges\n",
						access.Total, access.Bound, access.Edges)
					if access.Models > 0 {
						fmt.Fprintf(out, "    %d through an ORM model declared in another file, %d resolved to that model's table\n",
							access.Models, access.ModelsBound)
					}
					if access.Unbound > 0 {
						fmt.Fprintf(out, "    %d access(es) name tables no migration here declares", access.Unbound)
						if len(access.UnboundTables) > 0 {
							shown := access.UnboundTables
							if len(shown) > 6 {
								shown = shown[:6]
							}
							fmt.Fprintf(out, " (e.g. %s)", strings.Join(shown, ", "))
						}
						fmt.Fprintln(out)
					}
				}
				if cfgUse.Total > 0 {
					fmt.Fprintf(out, "  Config:      %d read(s), %d bound to a declared key, %d edges\n",
						cfgUse.Total, cfgUse.Bound, cfgUse.Edges)
					if cfgUse.Unbound > 0 {
						fmt.Fprintf(out, "    %d read(s) name keys no configuration file here declares "+
							"— see 'graphlume config'\n", cfgUse.Unbound)
					}
				}
				if infra.Units > 0 {
					fmt.Fprintf(out, "  Deployment:  %d unit(s), %d naming a build context, %d edges\n",
						infra.Units, infra.WithContext, infra.Edges)
					if unplaced := infra.WithContext - infra.Bound; unplaced > 0 {
						fmt.Fprintf(out, "    %d unit(s) name a build context that matched no endpoint\n", unplaced)
					}
					if infra.Ambiguous > 0 {
						fmt.Fprintf(out, "    %d endpoint(s) matched more than one unit and were left unbound "+
							"— see 'graphlume infra'\n", infra.Ambiguous)
					}
				}
			}
			if !ui.color {
				scipOut.render(out)
				renderLSPBridge(out, lspOut)
				renderGoTypes(out, mode, goOut)
				if !background {
					renderCompilerIndexers(out, mode, ciOut)
				}
				renderWithoutCompilerPass(out, g.Quiet, unread)
				renderSuggestedIndexers(out, g.Quiet, sugg)
				fmt.Fprintf(out, "  Duration:    %s\n", roundForPeople(time.Since(start)))
				writeReclaimed(out, "  ", reclaimed)
			}
			if background {
				startBackgroundEnrichment(g, ui, out, allowBuild, resolveTimeout)
			}
			return indexerTimeoutExit(cmd, ciOut)
		},
	}
	addMemoryFlags(cmd, &workers, &memLimit)
	cmd.Flags().Lookup("workers").Usage = "Go packages type-checked at once (default: GRAPHLUME_GOTYPES_WORKERS, else the CPUs; the memory budget may hold it lower)"
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "", "drop bindings weaker than: high|medium|low")
	cmd.Flags().StringVar(&accuracy, "accuracy", "",
		"override the accuracy mode for this run: fast|auto|exact (fast skips the Go type check)")
	cmd.Flags().BoolVar(&allowBuild, "allow-repo-build", false,
		"let the compiler pass run indexers that execute code the repository chooses: Java (Maven, Gradle, natively or in a container), C/C++ (the compilers named in compile_commands.json) and Rust (cargo build scripts and macros)")
	cmd.Flags().BoolVar(&noSCIP, "no-scip", false, "skip the check for an index.scip in the project root or .graphlume/ (one found there is reported, never imported)")
	cmd.Flags().BoolVar(&foreground, "foreground", false, "run the compiler indexers before returning, even at a terminal (they otherwise finish in the background; see graphlume enrich)")
	cmd.Flags().BoolVar(&withLSP, "lsp", false, "run configured language servers (LSP) to resolve ambiguous references")
	cmd.Flags().BoolVar(&reResolve, "re-resolve", false, "reset non-compiler bindings and re-resolve all references")
	cmd.Flags().DurationVar(&resolveTimeout, "timeout", 0, "bound on each indexer subprocess, over accuracy.indexers.timeout (default 10m; e.g. 15m)")
	return cmd
}

// scipUnverified is the reason resolve gives for not importing an index it
// found inside the repository.
const scipUnverified = "unverified"

// scipAutoOutcome records what resolve found when it looked for an index.scip
// in the repository, so both its text and JSON output can say so. Such an
// index is never imported: Reason says why.
type scipAutoOutcome struct {
	Path   string
	Reason string
}

func (o scipAutoOutcome) found() bool { return o.Path != "" }

func (o scipAutoOutcome) json() map[string]any {
	if !o.found() {
		return map[string]any{"found": false}
	}
	return map[string]any{
		"found":    true,
		"path":     o.Path,
		"imported": false,
		"reason":   o.Reason,
		"detail": "an index.scip inside the repository is not imported by resolve: nothing shows that a compiler " +
			"produced it from the source on disk. No edge was changed. 'graphlume scip import <file>' imports it on your say-so",
	}
}

func (o scipAutoOutcome) render(out io.Writer) {
	if !o.found() {
		return
	}
	fmt.Fprintf(out, "  SCIP:        %s found but NOT imported: %s\n", o.Path, o.Reason)
	fmt.Fprintf(out, "    it came with the repository, so nothing shows a compiler produced it from this source; no edge was changed.\n")
	fmt.Fprintf(out, "    If you built it yourself and trust it: graphlume scip import %s\n", o.Path)
}

// findRepoSCIP reports the first non-empty index.scip under repoRoot and
// imports nothing from it.
//
// A file in the repository is supplied by whoever wrote the repository. It
// says nothing about which tool wrote it or which source it describes, and a
// record placed beside it could be supplied the same way, so no check made on
// the repository's own contents can turn it into compiler proof. The indexes
// resolve does import are the ones its own indexer runs leave in the user
// cache directory (pipeline.RunCompilerIndexers), keyed by the source they
// read and checked against a recorded SHA-256. Importing a file the user
// names is 'graphlume scip import'.
func findRepoSCIP(g *Global, repoRoot string) scipAutoOutcome {
	for _, candidate := range []string{
		filepath.Join(repoRoot, "index.scip"),
		filepath.Join(repoRoot, IndexDir, "index.scip"),
	} {
		fi, err := os.Lstat(candidate)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			continue
		}
		g.Log().Warn("SCIP index found in the repository was not imported", "path", candidate, "reason", scipUnverified)
		return scipAutoOutcome{Path: candidate, Reason: scipUnverified}
	}
	return scipAutoOutcome{}
}

func renderLSPBridge(out io.Writer, outcome lsp.BridgeOutcome) {
	if len(outcome.Steps) == 0 {
		return
	}
	var ranSteps []lsp.BridgeStep
	for _, s := range outcome.Steps {
		if s.Ran {
			ranSteps = append(ranSteps, s)
		}
	}
	if len(ranSteps) == 0 {
		return
	}
	fmt.Fprintf(out, "  LSP Bridge:  %d server(s) active\n", len(ranSteps))
	for _, s := range ranSteps {
		if s.Err != nil {
			fmt.Fprintf(out, "    %-12s %s: failed: %v\n", s.Language+":", s.Server, s.Err)
		} else {
			fmt.Fprintf(out, "    %-12s %s: %d queried, %d resolved (%d upgraded to exact, %d new)\n",
				s.Language+":", s.Server, s.Queried, s.Resolved, s.EdgesUpgraded, s.EdgesInserted)
		}
	}
}

func lspBridgeJSON(outcome lsp.BridgeOutcome) any {
	steps := make([]map[string]any, len(outcome.Steps))
	for i, s := range outcome.Steps {
		steps[i] = map[string]any{
			"language":       s.Language,
			"server":         s.Server,
			"ran":            s.Ran,
			"queried":        s.Queried,
			"resolved":       s.Resolved,
			"edges_upgraded": s.EdgesUpgraded,
			"edges_inserted": s.EdgesInserted,
			"duration_ms":    s.Duration.Milliseconds(),
			"skipped_reason": s.SkippedReason,
		}
	}
	return map[string]any{
		"steps":          steps,
		"total_upgraded": outcome.TotalUpgraded(),
		"total_inserted": outcome.TotalInserted(),
		"note":           outcome.Note,
	}
}

// letGoForIndexers releases the index lock while compiler indexers run. The
// figures and file rollups are stored first, so what other commands read
// meanwhile describes the edges bound so far.
func letGoForIndexers(ctx context.Context, g *Global, reg *registry.Registry, runID int64, hold *indexHold) {
	if hold.lent {
		return
	}
	if err := reg.RefreshRunStats(ctx, runID); err != nil {
		g.Log().Warn("could not store the figures before the compiler indexers", "error", err)
	}
	if err := reg.RefreshFileRollup(ctx, runID); err != nil {
		g.Log().Warn("could not sum the file rollups before the compiler indexers", "error", err)
	}
	hold.letGo()
}

// recordForegroundCompilers writes how this resolve's compiler indexers ended
// where background enrichment writes it, so `status` and `enrich status` can
// name a run that failed instead of advising to install an indexer that is
// installed. It leaves the record alone while a background enrichment is
// running, and replaces an older one, so a later success clears a failure.
func recordForegroundCompilers(g *Global, runID int64, started time.Time, out pipeline.CompilerIndexOutcome, ranFailed map[string]bool) {
	if len(out.Steps) == 0 {
		return
	}
	dir := filepath.Dir(g.DBPath())
	if cur, ok := enrich.Load(dir); ok && cur.Running() {
		return
	}
	now := time.Now().Unix()
	s := enrich.State{
		PID: os.Getpid(), Executable: "resolve", BinaryVersion: Version,
		Started: started.Unix(), Heartbeat: now, Finished: now, BaseRun: runID,
		Phase: enrich.PhaseDone,
		// resolve has just printed how each run ended.
		Announced: true,
	}
	for _, cs := range out.Steps {
		st := enrich.Step{Project: cs.Dir, Indexer: cs.Indexer, Started: started.Unix(), Finished: now}
		switch {
		case cs.Reused:
			st.Status = "reused"
		case cs.Ran:
			st.Status = "done"
		case cs.Skipped != "" && ranFailed[cs.Dir+"\x00"+cs.Indexer]:
			st.Status, st.Code, st.Detail, st.Diagnostic = "failed", pipeline.StepCode(cs.Skipped), cs.Skipped, cs.Diagnostic
		case cs.Skipped != "":
			st.Status, st.Code, st.Detail = "skipped", pipeline.StepCode(cs.Skipped), cs.Skipped
		default:
			continue
		}
		s.Steps = append(s.Steps, st)
	}
	if err := enrich.Save(dir, s); err != nil {
		g.Log().Debug("could not record the compiler runs", "error", err)
	}
}

// indexerTimeoutExit is exit 3 for a resolve whose compiler indexer was
// stopped at its time limit: everything else was written and reported, but the
// proof the run was for is missing, and a script that saw exit 0 took it for
// there. A resolve another command runs as one of its steps (init, index,
// setup) has no parent command and does not fail that command.
func indexerTimeoutExit(cmd *cobra.Command, out pipeline.CompilerIndexOutcome) error {
	if !cmd.HasParent() {
		return nil
	}
	for _, s := range out.Steps {
		if s.TimedOut {
			return exitOperational(fmt.Errorf("resolve: %s on %s %s", s.Indexer, dirLabel(s.Dir), s.Skipped))
		}
	}
	return nil
}
