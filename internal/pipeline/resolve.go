package pipeline

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/phasetrace"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ResolveOptions configures a resolution pass.
type ResolveOptions struct {
	// MinConfidence drops bindings weaker than this. Defaults to low.
	MinConfidence model.Confidence

	// BatchSize bounds how many edges are buffered before writing.
	BatchSize int

	// CandidateBudget bounds how many candidate rows resolution keeps
	// resident. Zero uses registry.DefaultCandidateBudget. This is the knob
	// that decides resolution's memory ceiling; it is exposed so a test can
	// make eviction happen at a size a test can afford.
	CandidateBudget int

	// OnProgress reports files completed, if set.
	OnProgress func(done int64)

	// OnFlush reports the size of each batch as it is written, if set.
	//
	// The buffers are what bound this pass's memory, and they are the part of it
	// a caller cannot otherwise see: the table contents are identical whether
	// resolution flushed a thousand times or once at the end, which is how an
	// unbounded outcome buffer survived every correctness test the package had.
	OnFlush func(edges, outcomes int)

	// OnClientCalls reports the outcome of binding staged outbound HTTP calls,
	// if set.
	//
	// A callback rather than a field on the returned stats because the return
	// type belongs to internal/resolve/infer, which knows about references and
	// nothing else. Widening it to carry an unrelated pass's counters would put
	// API analysis inside the reference resolver.
	OnClientCalls func(registry.CallBindStats)

	// OnInfraUnits reports the outcome of joining deployment units to the code
	// they run, if set.
	//
	// A callback for the same reason OnClientCalls is one: infer.Stats is about
	// references, and widening it to carry a deployment pass's counters would
	// put manifest analysis inside the reference resolver.
	OnInfraUnits func(InfraBindSummary)

	// OnHandlers reports the outcome of binding endpoint handlers across files,
	// if set. A callback for the same reason OnClientCalls is one.
	OnHandlers func(registry.HandlerBindStats)

	// OnRouteMounts reports the Python router-mount pass: routes renamed to
	// the prefix another file mounts them under.
	OnRouteMounts func(RouteMountStats)

	// OnEventsMerged reports how many duplicate event-topic symbols were
	// folded into one node each. `index` counts them one per declaring file;
	// the merge is why the symbol count can be lower after `resolve`.
	OnEventsMerged func(removed int)

	// SkipGoMounts leaves the Go router-mount pass out. Set by an incremental
	// pass in which no Go file and no go.mod changed: the pass parses every Go
	// file that builds a router (about 2 s on this repository) and recomputes
	// every route name from its own path, so with the Go files as they were it
	// can only write what is already there.
	SkipGoMounts bool

	// SkipRouteMounts leaves the router-mount passes of every language but Go
	// out. Set by an incremental pass in which no changed file declares,
	// creates or mounts a route (see routeMountTouched): the passes re-read
	// every route of the repository, 5 s on a 17,700-file index, to write what
	// is already there.
	SkipRouteMounts bool

	// RouteLangs limits those passes to the languages whose routes changed: a
	// Python edit cannot move an Express route, and working the Express mounts
	// out again took 43 s on a 32,000-file index. Zero is every language.
	RouteLangs registry.RouteLangs

	// SkipRunWide leaves out the passes that read the whole run (route and
	// Go mounts, endpoint handlers, client calls, deployment units, the event
	// merge). An incremental pass sets it on every step and round and runs
	// RunWideBinders once when its queue is empty: their cost is O(rows in
	// the run), and a pass of many steps paid it once per step and round.
	SkipRunWide bool

	// ClientCallsScoped binds the client calls of ClientCallFiles only. Set by
	// an incremental pass under engine v2 in which no endpoint declaration
	// moved and no router mount ran: the calls of the other files are bound as
	// they were. Unset binds every call of the run.
	ClientCallsScoped bool
	ClientCallFiles   []int64

	// RepoRoot is the repository's directory. When set, the tsconfig and
	// workspace files of the run are read for the import aliases they define
	// (paths, workspace package names), which the resolver traces TypeScript
	// and JavaScript specifiers through. Empty leaves aliases to the
	// spelling-based rules.
	RepoRoot string

	// Serial keeps the whole pass on the calling goroutine: nothing is parsed
	// ahead and every batch is written before the next file is resolved. The
	// pass builds the same graph either way (resolve_concurrent.go); this is
	// for the test that says so, and for a caller that must not start
	// goroutines.
	Serial bool

	// Files, when non-nil, limits the reference loop to these files: only
	// their pending references are bound. An incremental step that took some
	// of the selected files sets it, so the files it left (and their pending
	// references) wait for the step that takes them. Nil is every file
	// holding a pending reference, which is what a full resolve does.
	Files []int64
}

// DefaultResolveBatch is how many edges accumulate before a write.
const DefaultResolveBatch = 2000

// outcomeBatchFactor bounds the outcome buffer relative to the edge buffer.
//
// Most references produce no edge — they are unresolved calls into the standard
// library or a third-party package — so outcomes accumulate several times
// faster than edges. Four keeps the two buffers filling at roughly the same
// rate on a repository that resolves well, and caps the outcome buffer on one
// that resolves badly, where it would otherwise be the run's entire reference table.
const outcomeBatchFactor = 4

// Resolve binds a run's references to symbol definitions and writes the
// resulting edges.
//
// Memory behaviour is the design constraint. A 10,920-file tree holds ~94,000
// symbols and ~531,000 references; materialising both plus their edges would be
// gigabytes, and this project has already been bitten once by unbounded
// accumulation. So:
//
//   - The symbol index is loaded ONCE (~10 MB per 100k symbols) because every
//     reference consults it, and per-reference SQL would be half a million
//     queries.
//   - References stream file by file and are never all resident.
//   - Edges are flushed in batches rather than collected.
func Resolve(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts ResolveOptions,
) (infer.Stats, error) {
	var stats infer.Stats
	defer reg.MarkMutated(ctx, runID)

	batch := opts.BatchSize
	if batch <= 0 {
		batch = DefaultResolveBatch
	}

	// Code outside every definition (a test file's describe/it callbacks, a
	// module's top level) gets a synthetic caller of its own before anything is
	// bound, so that a call written there has a source for its edge. Only files
	// that still hold a reference to bind get one, and the ones that end up with
	// no edge are removed again below.
	if _, err := reg.EnsureFileCallers(ctx, runID); err != nil {
		return stats, fmt.Errorf("create file callers: %w", err)
	}

	concurrent := concurrentResolve(ctx, reg, opts)
	flow := callableFlow(opts.RepoRoot)
	var ahead *flowAhead
	if concurrent {
		if ahead = newFlowAhead(flow); ahead != nil {
			flow = ahead.sites
		}
	}

	// The files each resolved file's imports point at, as the resolver itself
	// computed them; written once the loop ends (registry.FileImportTargets).
	var targetRows []registry.FileImportTargets
	resolver, cands, err := newRunResolver(ctx, reg, runID, opts, flow, func(row registry.FileImportTargets) {
		targetRows = append(targetRows, row)
	})
	if err != nil {
		return stats, err
	}

	var (
		pending  = make([]model.Edge, 0, batch)
		outcomes = make([]registry.RefOutcome, 0, batch*outcomeBatchFactor)
		files    int64
		// written counts edges that reached the table, which is NOT the number
		// the resolver built: two references on different lines can produce the
		// same edge, and INSERT OR IGNORE drops the repeat. Reporting the built
		// count made `resolve` claim more relationships than `status` could
		// find, and two commands disagreeing about one number is worse than
		// either number being slightly off.
		written int
		// held is pass one's outcomes for the references parked for the
		// inherited-member pass: they stay pending in the index until that
		// pass has decided them, so a crash leaves them for the next run.
		held []registry.RefOutcome
	)

	// writer, while the file loop runs, takes each full batch and writes it on
	// its own goroutine so the loop goes on resolving. It is closed, and every
	// batch is in the table, before anything reads what the loop wrote.
	var writer *resolveWriter
	if concurrent {
		writer = startResolveWriter(ctx, reg, runID)
		defer func() {
			if writer != nil {
				_, _ = writer.close()
			}
		}()
	}

	flush := func() error {
		if len(pending) == 0 && len(outcomes) == 0 {
			return nil
		}
		if opts.OnFlush != nil {
			opts.OnFlush(len(pending), len(outcomes))
		}
		if writer != nil {
			// The writer owns the batch from here; the loop fills new buffers.
			err := writer.submit(resolveBatch{edges: pending, outcomes: outcomes})
			pending = make([]model.Edge, 0, batch)
			outcomes = make([]registry.RefOutcome, 0, batch*outcomeBatchFactor)
			return err
		}
		n, err := writeResolveBatch(ctx, reg, runID, resolveBatch{edges: pending, outcomes: outcomes})
		written += n
		if err != nil {
			return err
		}
		pending = pending[:0]
		outcomes = outcomes[:0]
		return nil
	}

	each := reg.EachFilePageWithRefs
	if opts.Files != nil {
		only := opts.Files
		each = func(ctx context.Context, runID int64, fn func([]registry.FileRefs) error) error {
			return reg.EachFilePageWithRefsAmong(ctx, runID, only, fn)
		}
	}
	err = each(ctx, runID, func(page []registry.FileRefs) error {
		// Warm the cache for the whole page before resolving any of it.
		//
		// Resolution asks for candidates per file, which on its own costs one
		// round trip per file — 50,000 of them on a 50,000-file tree, which
		// measured 31% slower than a preloaded index. Asking
		// once per page amortises the trip across ~500 files while keeping the
		// working set bounded by the page, not by the repository.
		if ahead != nil {
			// Before the warm-up below, so the first files' sites are ready
			// by the time the loop reaches them.
			defer ahead.start(page)()
		}
		if names := pageNames(resolver, page); len(names) > 0 {
			if _, err := cands.Candidates(ctx, names); err != nil {
				return fmt.Errorf("prefetch candidates: %w", err)
			}
		}
		for _, fr := range page {
			if err := resolveOne(ctx, resolver, fr, &stats, &pending, &outcomes, &held, flush, opts, &files); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return stats, err
	}
	if err := flush(); err != nil {
		return stats, err
	}
	if writer != nil {
		// The inherited-dispatch pass below reads the EXTENDS and IMPLEMENTS
		// edges of the loop from the table: every batch must be there first.
		n, werr := writer.close()
		writer = nil
		written += n
		if werr != nil {
			return stats, werr
		}
	}
	if err := reg.SetImportTargets(ctx, runID, targetRows); err != nil {
		return stats, err
	}

	// A21 — the second pass for inherited method dispatch, and the ordering
	// here IS the feature.
	//
	// `payment.settle()` where Payment extends BasePayment and only BasePayment
	// declares settle cannot be bound while the loop above is running: the
	// EXTENDS edge that proves Payment IS a BasePayment is itself produced by
	// that loop, from an inheritance reference in some other file, and a tier
	// consulting a hierarchy that is still growing would answer differently
	// depending on which file was resolved first. Those references were parked
	// instead.
	//
	// So this runs at the only honest moment: AFTER the last page (the
	// hierarchy has stopped moving) and AFTER the flush above (the EXTENDS and
	// IMPLEMENTS edges are in the table, which is where runAncestry reads
	// them). Draining before that flush would ask the registry about edges
	// still sitting in the buffer and find none — an inert pass that looked
	// wired up.
	//
	// It is still inside Resolve, and therefore before any caller commits: the
	// two-phase swap must publish a run whose graph includes these edges, not a
	// run that has to be resolved a second time to get them.
	deferredEdges, deferredOutcomes, err := resolver.ResolveDeferred(ctx, &stats)
	if err != nil {
		return stats, fmt.Errorf("resolve inherited dispatch: %w", err)
	}
	// A parked reference the pass decided takes that answer; the rest take
	// pass one's.
	decided := make(map[int64]bool, len(deferredOutcomes))
	for _, o := range deferredOutcomes {
		decided[o.RefID] = true
	}
	for _, o := range held {
		if !decided[o.RefID] {
			deferredOutcomes = append(deferredOutcomes, o)
		}
	}
	// Written in the same bounded batches the main loop uses. The parked queue
	// is capped (infer.MaxDeferred) but that cap is 200,000, so appending its
	// whole yield to one buffer would be the unbounded accumulation the
	// buffers exist to prevent. Every edge goes before any outcome: an outcome
	// written ahead of its edge would leave, after a crash, a reference that no
	// longer looks pending and has no edge.
	for len(deferredEdges) > 0 {
		n := min(len(deferredEdges), batch)
		pending = append(pending, deferredEdges[:n]...)
		deferredEdges = deferredEdges[n:]
		if err := flush(); err != nil {
			return stats, err
		}
	}
	for len(deferredOutcomes) > 0 {
		n := min(len(deferredOutcomes), batch*outcomeBatchFactor)
		outcomes = append(outcomes, deferredOutcomes[:n]...)
		deferredOutcomes = deferredOutcomes[n:]
		if err := flush(); err != nil {
			return stats, err
		}
	}

	if _, err := reg.PruneFileCallers(ctx, runID); err != nil {
		return stats, fmt.Errorf("prune file callers: %w", err)
	}
	if _, err := reg.PruneImpossibleEdges(ctx, runID); err != nil {
		return stats, fmt.Errorf("prune impossible edges: %w", err)
	}
	// An explicit interface implementation is indexed as `I.M`, so it shares
	// no name with the member it implements; the method-level IMPLEMENTS edge
	// that says so needs the type-level edges the loop above wrote.
	if _, err := reg.LinkExplicitImplementations(ctx, runID); err != nil {
		return stats, fmt.Errorf("link explicit implementations: %w", err)
	}

	// The resolver counted edges it BUILT; report edges that landed. Set after
	// the deferred drain so the total covers both passes.
	stats.Edges = int64(written)
	if st := cands.Stats(); st.Truncated > 0 {
		// Said where the pass's other figures are, not only in a debug log: a
		// name cut at the window is a name whose references the index could
		// not weigh in full (infer.Stats.CapTruncated).
		stats.TruncatedNames = int64(st.Truncated)
		slog.Debug("candidate cache truncated names", "candidate_names_truncated", st.Truncated,
			"references_refused", stats.CapTruncated)
	}

	if !opts.SkipRunWide {
		if err := RunWideBinders(ctx, reg, runID, opts); err != nil {
			return stats, err
		}
	}
	if err := applyCalibration(ctx, reg, runID); err != nil {
		return stats, err
	}
	return stats, nil
}

// newRunResolver builds the resolver of one run: what the run knows of the
// repository as a whole, and a candidate cache. flow is the callable-flow
// lookup, nil for the one opts.RepoRoot gives; onTargets is told what each
// resolved file's imports point at.
func newRunResolver(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts ResolveOptions,
	flow func(registry.FileRefs) []infer.CallableSite,
	onTargets func(registry.FileImportTargets),
) (*infer.Resolver, *registry.CandidateCache, error) {
	// Candidates are read per file rather than preloaded for the whole run.
	//
	// LoadSymbolIndex pulled every symbol into one map before resolving
	// anything, so peak memory tracked repository size: 725,000 entries on a
	// 25,000-file tree, of which 69% had a name no reference in the run ever
	// mentioned. A bounded cache answers the same questions with a working set
	// that does not grow with the repository.
	// Candidate cache reading up to DefaultPerNameLimit (1,000) candidates per name.
	// We cannot cap at MaxCandidates+1 because narrowByReceiver (and inherited dispatch)
	// rescues over-subscribed names (e.g. build() with 250 definitions) by filtering
	// candidates on receiver class/file identity. Truncating candidates to MaxCandidates+1
	// at the SQL level starves narrowByReceiver and drops valid calls as ambiguous.
	// What the run knows about the repository as a whole: its directories and
	// its declared dependencies. Read once, so that a call qualified by a
	// package outside the repository can be recorded as external without a
	// query per reference.
	paths, dependencies, err := reg.RunLayout(ctx, runID)
	if err != nil {
		return nil, nil, fmt.Errorf("read layout: %w", err)
	}

	layout := infer.NewLayout(paths, dependencies)
	// The packages the repository declares for itself, so `pkg::f()` in its own
	// code is told from a call into somebody else's package.
	own, err := reg.OwnPackages(ctx, runID)
	if err != nil {
		return nil, nil, fmt.Errorf("read own packages: %w", err)
	}
	layout.SetOwnPackages(own)
	manifests, err := reg.RunDependencyManifests(ctx, runID)
	if err != nil {
		return nil, nil, fmt.Errorf("read dependency manifests: %w", err)
	}
	layout.SetDependencyManifests(manifests)
	if opts.RepoRoot != "" {
		var aliases []infer.ScriptAlias
		for _, a := range indexer.ScriptAliases(opts.RepoRoot, paths) {
			aliases = append(aliases, infer.ScriptAlias(a))
		}
		layout.SetScriptAliases(aliases)
		var psr4 []infer.PSR4Mapping
		for _, m := range indexer.PSR4Mappings(opts.RepoRoot, paths) {
			psr4 = append(psr4, infer.PSR4Mapping(m))
		}
		layout.SetPSR4(psr4)
	}

	if flow == nil {
		flow = callableFlow(opts.RepoRoot)
	}

	cands := registry.NewCandidateCache(reg, runID, opts.CandidateBudget, registry.DefaultPerNameLimit)
	resolver := infer.NewStreaming(cands, infer.Options{
		MinConfidence:    opts.MinConfidence,
		Layout:           layout,
		NativeBridge:     nativeBridge(opts.RepoRoot, paths),
		CallableFlow:     flow,
		ReturnedFunction: returnedFunction(opts.RepoRoot),
		OnImportTargets: func(fileID int64, targets []int64, wide bool) {
			onTargets(registry.FileImportTargets{FileID: fileID, Targets: targets, Wide: wide})
		},
		// A21 — supply the Ancestry port and the deferred inherited-dispatch
		// pass switches on. Without it the resolver parks nothing and
		// ResolveDeferred is a no-op, which is how this pass sat inert.
		Ancestry: runAncestry{reg: reg, runID: runID},
	})
	return resolver, cands, nil
}

// runWideHook, when set by a test, is called each time RunWideBinders runs.
var runWideHook func()

// routeMountPasses are the passes that give a route the prefix another file of
// its language serves it under, in the order they run.
var routeMountPasses = []struct {
	name string
	lang registry.RouteLangs
	run  func(context.Context, *registry.Registry, int64) (RouteMountStats, error)
}{
	{"python", registry.RoutePython, MountPythonRouters},
	{"express", registry.RouteJS, MountExpressRouters},
	{"asp.net", registry.RouteCSharp, MountASPNetConventions},
	// Laravel and Symfony routes loaded by another file under a prefix.
	{"php", registry.RoutePHP, MountPHPRoutes},
	{"rust", registry.RouteRust, MountRustRouters},
	{"ktor", registry.RouteJVM, MountKtorRouters},
	{"vapor", registry.RouteSwift, MountVaporRouters},
	{"java", registry.RouteJVM, ReadJavaRouteConstants},
}

// RunWideBinders is the part of Resolve that reads the whole run: the router
// mounts (each unless opts skips it), endpoint handlers, client calls,
// deployment units and the event merge. Resolve runs it unless
// opts.SkipRunWide; an incremental pass runs it once, after its last step.
func RunWideBinders(ctx context.Context, reg *registry.Registry, runID int64, opts ResolveOptions) error {
	if runWideHook != nil {
		runWideHook()
	}
	step := phasetrace.Steps("binders")
	defer step("")
	// Client calls bind in the same pass, for exactly the reason references and
	// table accesses do: the endpoint a call targets may be declared by a file
	// parsed long after the call was, so the earliest honest moment to bind is
	// once the whole run has been seen. Doing it here rather than in a command
	// of its own means a user who resolves gets a complete graph instead of one
	// that is complete except for the part nobody remembered to run.
	//
	// A binding failure fails the pass. The rows are staged and idempotent, so
	// the alternative — swallowing the error — would leave CONSUMES silently
	// absent, which is the failure mode this whole feature exists to end.
	// Endpoint handlers declared in another file bind here for the same reason.
	// Without this pass the route is reported with no handler at all, and a
	// blindspot gate counts every such route as an unmapped endpoint.
	// Routes mounted from another file take their prefix first, so client
	// calls below bind against the URL the service actually answers.
	var mounts RouteMountStats
	if !opts.SkipRouteMounts {
		langs := opts.RouteLangs
		if langs == 0 {
			langs = registry.RouteLangsAll
		}
		for _, m := range routeMountPasses {
			if !langs.Has(m.lang) {
				continue
			}
			step(m.name + " route mounts")
			st, err := m.run(ctx, reg, runID)
			if err != nil {
				return fmt.Errorf("mount %s routes: %w", m.name, err)
			}
			mounts.Mounts += st.Mounts
			mounts.Renamed += st.Renamed
			mounts.Ambiguous += st.Ambiguous
		}
	}
	if !opts.SkipGoMounts {
		step("go router mounts")
		goMounts, err := MountGoRouters(ctx, reg, runID)
		if err != nil {
			return fmt.Errorf("mount go routers: %w", err)
		}
		mounts.Mounts += goMounts.Mounts
		mounts.Renamed += goMounts.Renamed
		mounts.Ambiguous += goMounts.Ambiguous
	}
	if opts.OnRouteMounts != nil {
		opts.OnRouteMounts(mounts)
	}

	step("node grpc services")
	if _, err := BindNodeGRPCServices(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind node grpc services: %w", err)
	}
	step("imported js handlers")
	if _, err := BindJSImportedHandlers(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind imported js handlers: %w", err)
	}
	step("endpoint handlers")
	handlers, err := reg.BindEndpointHandlers(ctx, runID)
	if err != nil {
		return fmt.Errorf("bind endpoint handlers: %w", err)
	}
	if opts.OnHandlers != nil {
		opts.OnHandlers(handlers)
	}
	step("ui routes")
	if _, err := BindUIRoutes(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind ui routes: %w", err)
	}

	// FastAPI dependencies have no call site: the routes and functions they
	// run for are linked here, where a router's dependencies can be seen from
	// the routes another file declares on it.
	step("python dependencies")
	if _, err := LinkPythonDependencies(ctx, reg, runID); err != nil {
		return fmt.Errorf("link python dependencies: %w", err)
	}

	// Middleware, guards, filters, hooks and interceptors are linked to the
	// routes they run before once handlers are bound: a controller's
	// before_action reaches a route through the handler the pass above found.
	step("route guards")
	if _, err := LinkRouteGuards(ctx, reg, runID); err != nil {
		return fmt.Errorf("link route guards: %w", err)
	}

	// OpenAPI operations and ADRs link to the code once handlers are bound:
	// an operation is linked through the route that serves it to that
	// route's handler, which the pass above may only now have found.
	step("specs and decisions")
	if _, err := LinkSpecsAndDecisions(ctx, reg, runID); err != nil {
		return fmt.Errorf("link specs and decisions: %w", err)
	}

	step("client calls")
	var calls registry.CallBindStats
	if opts.ClientCallsScoped {
		calls, err = reg.BindClientCallsIn(ctx, runID, opts.ClientCallFiles)
	} else {
		calls, err = reg.BindClientCalls(ctx, runID)
	}
	if err != nil {
		return fmt.Errorf("bind client calls: %w", err)
	}
	if opts.OnClientCalls != nil {
		opts.OnClientCalls(calls)
	}

	// Deployment units bind last, and only after everything above.
	//
	// The join is "which endpoints are built from this unit's context", so it
	// needs the endpoints to exist — they are written during indexing, so they
	// do — and it needs the whole run to have been seen, because a build
	// context is a directory and a directory is only complete once the walk is.
	// Running it here rather than in a command of its own is the same argument
	// the two passes above make: a user who resolves gets a graph that includes
	// what their code runs as, instead of one that is complete except for the
	// part nobody remembered to run.
	//
	// A failure fails the pass. The rows are staged and the pass is idempotent,
	// so swallowing the error would leave a repository silently unable to
	// answer "which service does this code run in" — which is the single
	// question this whole feature exists for.
	step("deployment units")
	unitsBound, err := bindInfra(ctx, reg, runID)
	if err != nil {
		return err
	}
	if opts.OnInfraUnits != nil {
		opts.OnInfraUnits(unitsBound)
	}
	// The deploy chain (compose service -> Dockerfile stage -> entry file, CI
	// job -> script) is cross-file for the same reason, and reads the
	// manifests the run indexed.
	step("deploy chain")
	if _, err := bindDeployChain(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind deploy chain: %w", err)
	}
	// Angular templates call their component's members and render other
	// components by selector, from a file the class's parser never read.
	step("angular templates")
	if _, err := bindAngularTemplates(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind angular templates: %w", err)
	}
	// A Vue component registered globally (app.component) is rendered by
	// templates that never import it.
	step("vue global components")
	if _, err := bindVueGlobalComponents(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind vue global components: %w", err)
	}
	// A GraphQL schema field is implemented by the resolver of its
	// Type.field.
	step("graphql fields")
	if _, err := bindGraphQLFields(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind graphql fields: %w", err)
	}
	// An RTK Query hook runs the endpoint it is named after.
	step("rtk hooks")
	if _, err := bindRTKHooks(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind rtk hooks: %w", err)
	}
	// An AndroidManifest instantiates the classes it declares.
	step("android manifests")
	if _, err := bindAndroidManifests(ctx, reg, runID); err != nil {
		return fmt.Errorf("bind android manifests: %w", err)
	}

	step("event symbols")
	merged, err := reg.UnifyEventSymbols(ctx, runID)
	if err != nil {
		return fmt.Errorf("unify event symbols: %w", err)
	}
	if opts.OnEventsMerged != nil {
		opts.OnEventsMerged(merged)
	}
	return nil
}

// runAncestry binds the registry's supertype read to one run, which is what
// makes it satisfy infer.Ancestry.
//
// The adapter lives here rather than in the registry because the run id is
// wiring, not a fact about the query: registry.Supertypes takes the run
// explicitly like every other read in that file, and the port takes only the
// names. Two lines here are cheaper than a second run-scoped type in the
// adapter, and they keep the dependency pointing the way the layering rules require
// — the consumer declares the interface, the pipeline supplies something that
// fits it, and internal/resolve/infer never learns that a registry exists.
type runAncestry struct {
	reg   *registry.Registry
	runID int64
}

// Supertypes answers the deferred pass's one question, run-scoped.
func (a runAncestry) Supertypes(ctx context.Context, types []string) (map[string][]string, error) {
	// Heuristic only: see Registry.HeuristicSupertypes. An incremental update
	// must bind what a full index binds, and a full index has no compiler edge
	// yet when it resolves.
	return a.reg.HeuristicSupertypes(ctx, a.runID, types)
}

// Compile-time proof the adapter still satisfies the port. Cheap, and it fails
// at build time rather than as a silently inert pass — which is exactly how
// this pass spent its first life.
var _ infer.Ancestry = runAncestry{}

// pageNames collects the distinct names resolving a page of files will ask for.
//
// The resolver is asked rather than the references read directly, because what
// a file needs is the resolver's decision: where a language's qualified names
// state ownership it also looks up each receiver, and a warm-up that left
// those out would hand every such file a round trip of its own.
func pageNames(resolver *infer.Resolver, page []registry.FileRefs) []string {
	seen := make(map[string]struct{}, 512)
	var out []string
	for _, fr := range page {
		out = resolver.AppendNames(out, seen, fr)
	}
	return out
}

// resolveOne binds one file and buffers what it produced.
func resolveOne(
	ctx context.Context,
	resolver *infer.Resolver,
	fr registry.FileRefs,
	stats *infer.Stats,
	pending *[]model.Edge,
	outcomes *[]registry.RefOutcome,
	held *[]registry.RefOutcome,
	flush func() error,
	opts ResolveOptions,
	files *int64,
) error {
	{
		edges, outs, err := resolver.ResolveFile(ctx, fr, stats)
		if err != nil {
			return err
		}

		*pending = append(*pending, edges...)
		for _, o := range outs {
			if resolver.Parked(o.RefID) {
				*held = append(*held, o)
			} else {
				*outcomes = append(*outcomes, o)
			}
		}

		*files++
		if opts.OnProgress != nil {
			opts.OnProgress(*files)
		}

		// Either buffer full is enough. Keying the flush on edges alone let the
		// outcome buffer grow without bound on a repository that resolves
		// poorly: a tree whose references are nearly all third-party produces
		// almost no edges, so the edge buffer never filled and every one of the
		// run's outcomes stayed resident until the final flush.
		if len(*pending) >= resolveBatchOf(opts) || len(*outcomes) >= resolveBatchOf(opts)*outcomeBatchFactor {
			return flush()
		}
		return nil
	}
}

// resolveBatchOf is the effective edge-buffer bound for these options.
func resolveBatchOf(opts ResolveOptions) int {
	if opts.BatchSize > 0 {
		return opts.BatchSize
	}
	return DefaultResolveBatch
}
