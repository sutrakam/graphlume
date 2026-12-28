package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/autorun"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/capability/ownership"
	"github.com/sutrakam/graphlume/internal/config"
	devctx "github.com/sutrakam/graphlume/internal/context"
	depsdb "github.com/sutrakam/graphlume/internal/deps"
	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/estate"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/indexhealth"
	"github.com/sutrakam/graphlume/internal/proofcache"
	"github.com/sutrakam/graphlume/internal/proofsource"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/revision"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/verify"
	"github.com/sutrakam/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version is the MCP surface version.
//
// Separate from the binary version because MCP tool schemas are CONTRACTS.
// An agent's behaviour depends on argument names and result shapes, so a
// breaking change needs a new tool name (tool.v2), not a silent edit.
const Version = "1.0.0"

// Deps are what the server needs to answer questions.
//
// An interface rather than a concrete registry so the tool layer can be tested
// without a database, and so a future backend can be swapped in without
// touching tool definitions.
type Deps struct {
	Registry *registry.Registry

	// Graph enables context. Optional: without it the server still
	// starts and answers symbol and search queries, which is the right
	// behaviour on an index whose references have never been resolved.
	Graph *graph.Graph

	Config config.Config
	Limits Limits

	// HandoffGitBudget, when positive, bounds handoff's git reads in place
	// of defaultHandoffGitBudget. A caller whose own deadline already bounds the
	// whole call sets it to that deadline, so git is not cut shorter than
	// the call: the session-start capsule does.
	HandoffGitBudget time.Duration

	// WaitForDisk makes every tool wait for the comparison of the files on
	// disk with the index, those that otherwise answer with what is known at
	// once (answersBeforeRefresh) included. For a command that asks one
	// question and promises the same answer for the same tree.
	WaitForDisk bool

	// History supplies recent commits for hotspots. Optional: without it
	// the tool answers that no history is available rather than failing, which
	// is also the truth for a directory that is not a git repository.
	History hotspots.History

	// Owners supplies recent commits with their authors for owners and
	// busfactor. Optional, like History, and for the same reason.
	Owners ownership.History

	// Judgeable reports whether the index binds cross-file references for a
	// language, so deadcode can leave out languages where "no caller"
	// is the parser's limit and not a finding. Nil judges every language.
	Judgeable func(language string) bool

	// Audit, when set, receives one record per tool call. See audit.go.
	Audit *AuditLog

	// AllowTools, when not empty, narrows the profile to these tool names: a
	// tool is registered only if the profile exposes it AND it is listed here.
	// It can only remove tools, never add one the profile lacks. This is how a
	// shared server gives one token fewer tools than another; see scope.go.
	AllowTools []string

	// MetaDir is the directory holding the index (.graphlume). The record of
	// the last automatic re-index is read from it into every answer's
	// provenance; empty leaves that field out.
	MetaDir string

	declareArgs bool // when set, addTool records the declared argument names

	// Refresher, when set, brings the index up to date with the working tree
	// before every tool call (see refresh.go). `serve` sets it; the portal,
	// which promises never to cause a write, does not.
	// ListAllProjects lets the projects action list every project in the
	// machine's registry. Only a local stdio server sets it: over HTTP the
	// clients are other people, and the paths of this machine's other
	// repositories are not theirs to see. Off, the action reports the
	// current project only.
	ListAllProjects bool

	// KeepOutputs lets an answer too long to send whole be kept under
	// .graphlume/tee, and what is kept there, the logs of the user's own
	// commands included, be read with sandbox_query. Only a server for the
	// person at this machine sets it.
	KeepOutputs bool

	// WriteNotes runs fn with a registry that may write the notes people and
	// agents keep in the index. A server's own Registry is opened read-only, so
	// that no answer can change what it answers from; the note and annotate
	// actions write through this and nothing else does. Nil writes through
	// Registry, for a server whose store is writable.
	WriteNotes func(ctx context.Context, fn func(*registry.Registry) error) error

	// Spared is told the size of an answer that stands for something larger,
	// for the local savings ledger ('graphlume gain'). Nil keeps no count.
	Spared func(ctx context.Context, a SparedAnswer)

	// CallerOf names the helper agent that made the tool call with this id, ""
	// for the main conversation, and gives the mark its conversation has from
	// its last compaction, "" for none. Claude Code's helper agents share their
	// parent's connection, a compacted conversation keeps its own, and nothing
	// in a call says so; its hooks do (graphlume hook caller). Nil takes every
	// call for the main conversation's, with all it was sent.
	CallerOf func(callID string) (agent, forgot string)

	// RepoID is the id this repository is served under on a server of
	// several (serve --all: /r/<id>, the `project` argument). Audit lines and
	// metrics name the repository by it; empty, they use the base name of
	// the root.
	RepoID string

	// PathScope, when not empty, narrows every answer to the files these
	// '/'-separated globs match: a shared server's token scoped by paths.
	// See pathscope.go.
	PathScope []string

	// OpenRevision opens an index of the repository at another revision for
	// a call that passes at. Optional: without it only the indexes the
	// shared store keeps are used (see at.go).
	OpenRevision func(ctx context.Context, rev string) (*revision.Index, error)

	// EditRole names the caller's role when that role, and not the server's
	// configuration, is why edits are refused (a viewer token on a shared
	// server started with --allow-edits). Empty otherwise. Only the refusal
	// message reads it, so the person asking learns which of the two to fix.
	EditRole string

	Refresher Refresher

	// Disk, when set, compares the files on disk with the index before every
	// tool call, after the Refresher's check, so an answer says "current"
	// only when they match and otherwise names the files that differ (see
	// diskstate.go). Without it the freshness compares commits only.
	Disk DiskComparer

	// Indexer re-indexes the project for the front door's 'index' action.
	// Nil means this server cannot write the index (see jobs.go).
	Indexer IndexRunner

	// HookPreTool, when set, answers the hook_pre_tool tool: the PreToolUse
	// decision computed in this process, so an mcp_tool hook avoids a
	// process start per tool call. Set by serve when the project's Claude
	// settings hold the mcp form of the hook (`init --claude --hook=mcp`).
	HookPreTool func(ctx context.Context, in hookrouter.Input) []byte

	// Estate answers the estate tool: the members of a multi-repository
	// estate, opened read-only. Nil means no estate is configured, and the
	// tool is not registered. The CLI builds it from a trusted source only
	// (serve --estate, estate: in user config, or an estate: in .graphlume.yml
	// that resolves inside the repository).
	Estate EstateService

	// Changesets records the local branches and patches an estate rename
	// writes. Nil means estate renames can be previewed but not written.
	Changesets *estate.Changesets

	// Roots lists the project roots this server answers for when the client
	// named several (see estate's action 'roots'). Nil means it serves one
	// project and has nothing to list. Set by serve for a stdio server.
	Roots func() []RootInfo

	// RootRouter, when set, gives every tool the optional `root` argument:
	// a call naming a linked worktree of this repository, or a registered
	// checkout inside it, is answered from that checkout's index; with
	// RootRouter.AllowAny, any registered checkout (root.go). Nil keeps the
	// server answering for its own project only.
	RootRouter *RootRouter

	// Reports runs the read-only reports behind policy, arch, deps, licenses,
	// vulns, sbom, tour, adr and lessons: the CLI's own commands, in this
	// process. Nil means none is available, and those tools are not
	// registered. See reports.go.
	Reports ReportRunner

	// MaxStructuredBytes caps the structured result of a report or of
	// structure. Zero means DefaultMaxStructuredBytes. A report over it is
	// answered without its structured copy and says so; the text is bounded
	// separately.
	MaxStructuredBytes int

	// Semantic answers semantic queries over the index's stored vectors with
	// the model the user consented to, loaded by the CLI. Nil means semantic
	// search is off: search defaults to lexical. No tool can set it, enable
	// semantic search or fetch a model.
	Semantic devctx.SemanticSearcher

	// SessionMode is how protocol clients reach this server: stdio, stateful
	// HTTP or stateless HTTP. It decides what a session is for the audit
	// log, the usage counters and dedup; see identity.go. The zero value
	// takes the transport's session as it is.
	SessionMode SessionMode

	// StdioSession is the session id of the stdio conversation this server
	// continues: `serve` started before the project had an index hands the
	// placeholder server's id to the one it opens when an index appears, so
	// the audit log names one session and not two. Empty starts a session.
	StdioSession string

	// PackSemantic is the searcher context packs and prompt grounding seed
	// from. It is nil, and they are lexical, unless the user config opts in
	// (semantic.experimental_context): the §8 recall gate passed for the
	// search tool only, and failed for the context pack on every model, so
	// that surface stays experimental.
	PackSemantic devctx.SemanticSearcher

	// Observed returns the observed-profile hotness of the run's symbols
	// (graphlume traces import), which context packs rank by, as the CLI's
	// context does; nil, or a nil map, ranks without it.
	Observed func(ctx context.Context, runID int64) map[int64]float64

	// Dependencies answers the dependency tool and the dependency
	// signatures context attaches, from .graphlume/deps.db. `serve` supplies
	// one that fills deps.db lazily, in the background and outside the
	// request; nil gets a read-only one over Config.RepoRoot's deps.db.
	Dependencies *depsdb.Service
}

// Server wraps the SDK server with GraphLume's tool set.
type Server struct {
	sdk *sdk.Server

	// indexFileSeen is set once an answer found the index file on disk;
	// indexGoneClause speaks only after that, so a server whose index is
	// kept elsewhere is never told it was deleted.
	indexFileSeen atomic.Bool

	// jobs holds the async index jobs; see jobs.go.
	jobs *jobTable

	// chain is the receiving handler with every middleware applied; see
	// CallDirect. directOnce opens the session direct calls are attributed to.
	chain      sdk.MethodHandler
	directOnce sync.Once
	directInv  *Invoker
	directErr  error

	// renameGrants holds the rename previews that may be applied; see renameapply.go.
	grantsOnce      sync.Once
	renameGrants    *renameGrants
	renameGrantsErr error
	deps            Deps
	tools           []string
	prompts         []string
	limits          Limits

	// Bounds a server starts with from the package defaults. A test shortens
	// them on its own server rather than on the package, so it can run in
	// parallel with the others.
	lexicalBudget     time.Duration    // defaultLexicalBudget
	lexical           lexicalCache     // files the lexical scan read, see lexical_cache.go
	indexed           indexedPathCache // the index's file list per index state, see callers_lexical.go
	proseNames        proseNameCache   // indexed paths that hold a blank, see prosenames.go
	blindspots        blindspotMemo    // the last blindspot report, see capabilities.go
	lexicalMaxMatches int              // defaultLexicalMaxMatches
	lexicalKnownEdges int              // lexicalKnownEdges; lower in tests
	handoffGitBudget  time.Duration    // defaultHandoffGitBudget; Deps.HandoffGitBudget replaces it
	toolTimeout       time.Duration    // defaultToolTimeout

	// exploreEdgePageHook is a test seam for injecting EdgePage errors in explore.
	exploreEdgePageHook func(ctx context.Context, runID, symID int64, incoming bool, limit, offset int, filter registry.EdgeFilter) ([]registry.EdgeHit, int, error)

	// assembler owns the context engine's catalogue cache for this server's
	// lifetime. This is the one place the cache genuinely pays: an agent asks
	// several questions of one index in a session, and rebuilding the catalogue
	// per request cost 1.34s at 94,000 symbols. It is a field rather than a
	// package-level var because docs/development.md §4.2 forbids the latter, and because
	// "which index is this cache serving?" should be answerable from the type.
	assembler *devctx.Assembler

	// ledgers records, per live MCP session, which source ranges have already
	// been delivered to that conversation, so the next call can point back at
	// them instead of sending them again. See dedup.go; the state is
	// per-session and dies with the session, never persisted.
	ledgers *ledgerBook

	// capDeps carries the capability layer's memoised symbol index, built once
	// for the server's lifetime.
	//
	// It was being constructed PER REQUEST, which allocated a fresh empty cache
	// each time and re-ran LoadSymbolIndex — an unbounded scan of the whole
	// symbol table — on every impact and tests call. The
	// capability package's own doc says "long-lived callers, the MCP server
	// especially, should use NewDeps"; the server was the one caller ignoring
	// it.
	capDeps capability.Deps

	// runMeta memoises each committed run's GitRevision and StartedUnix by run
	// ID, so reply() can build Provenance WITHOUT a second registry read: the
	// row was already fetched once by currentRun() earlier in the very same
	// request. Keyed by ID (not a single cached value) so a reindex that
	// commits mid-session is reflected correctly instead of pinning the
	// server to whichever run happened to be current at startup.
	//
	// Bounded to the current run plus the one before it (runMetaOrder tracks
	// insertion order): this is an insert-only map on a long-lived server, and
	// docs/development.md §4.4 requires bounded buffers. Two entries are enough — a
	// response only ever needs the run current at the moment it was built —
	// and keeping one extra tolerates a reindex racing an in-flight request.
	// at is the revision this server answers at, on the server a call with
	// at builds over that revision's index; nil on every other. See at.go.
	at *revision.Index

	runMetaMu    sync.RWMutex
	runMeta      map[int64]runMeta
	runMetaOrder []int64

	// runStamp is the stamp of the index state the last currentRun read: it
	// changes with every write to the run, so a result computed from the
	// whole index can be reused while it holds (see taint.go).
	runStamp atomic.Value // string

	// onRunRead, when set, runs each time currentRun reads the committed run
	// from the store. A test seam: it counts the reads one tool call makes.
	// Set before the server runs and never changed after.
	onRunRead func()

	// facts memoises the store reads of the provenance and notes block per
	// (run stamp, data_version); see provmemo.go.
	facts factsMemo
	// communities is the last file-community report.
	communities communitiesMemo

	// taint serialises taint analyses and keeps the last one.
	taint taintCache
	// workingChanges lists the working tree's changed files, which scope a
	// taint call that names none (acquiregit.ChangedFiles; a test replaces
	// it).
	workingChanges func(ctx context.Context, root string) ([]string, error)

	// headRepo is a git handle opened once for the server's lifetime, used to
	// read HEAD fresh on every request via HeadSHA.
	//
	// Info() on this package does a full worktree status scan (~15ms on a
	// synthetic 200-file repo per its own benchmarks) to compute Dirty, a
	// field Provenance never uses. HeadSHA skips that scan entirely — it
	// costs one ref read, not a tree walk — so there is no need to cache its
	// result: go-git re-reads refs from disk on every call, so calling it
	// per request means a `git checkout` made mid-session is reflected on
	// the very next tool call, not just after a restart. Open itself
	// (~1ms) is what is cached, since the repository path never changes for
	// a running server.
	headRepo *acquiregit.Repo

	// worktree is the changed files prompt grounding lists, read beside its
	// lookup; see groundingTree. Shared with scoped views.
	worktree *groundingTree

	// prechecker serves precheck. One for the server's lifetime, shared with
	// scoped views, so its breaker sees every call rather than one each.
	prechecker *verify.PreWriteChecker

	// depsSvc answers the dependency tool; see dependencyService.
	depsSvc *depsdb.Service

	// diffs remembers recent range analyses for changes; see diffCache.
	diffs diffCache
	// packs remembers recent context packs; see packCache.
	packs packCache
	// workingDiffs remembers the last working-tree diff mapping; see
	// workingDiffCache.
	workingDiffs workingDiffCache

	// stable remembers the repository-wide do_not_read files per index
	// state; see stableCache.
	stable stableCache

	// hotspots runs and keeps the hotspot rankings the advisories read;
	// see hotspotCache.
	hotspots *hotspotCache

	// frontEnds names the in-process sessions opened by NewInvoker, keyed by
	// *sdk.ServerSession. Membership means two things: the audit log records
	// the front end's name instead of "mcp", and reply() skips session dedup,
	// because a REST call or a CLI invocation is not a conversation. See
	// invoke.go.
	frontEnds sync.Map

	// usage counts, per live session, what each tool was asked and how large
	// its answers were, for stats. Bounded; see usage.go.
	usage *usageBook

	// stdioSession is this process's session on stdio, stdio-<pid>-<start>;
	// see identity.go. Shared with scoped views, which are the same process.
	stdioSession string

	// now is the clock the call measurements read. A field so a test can
	// make durations deterministic.
	now func() time.Time

	// cursors signs the next_cursor of every paged answer. Made per server,
	// scoped views included, since a scope can answer the same question with
	// other rows; see cursor.go.
	cursors cursorKey

	// siblingEdits reads what sibling worktrees of the repository have
	// uncommitted edits to, for the advisory on context, handoff and prompt
	// (see siblings.go). A field so a test can supply the sibling state.
	siblingEdits func(ctx context.Context, root string) acquiregit.SiblingEdits

	// escalations remembers the last calls answered, for the escalation
	// advisory on context and handoff (see escalation.go). indexPosition
	// reads the committed run and its mutation sequence for it; a field so
	// a test can make the read slow.
	escalations   *escalationRing
	indexPosition func(ctx context.Context) (runID, mutationSeq int64, err error)

	// definitionCost memoises the schema cost of the exposed tools, which is
	// fixed once the server is built. See toolDefinitionCost.
	// declared maps every tool addTool saw to its argument names, when
	// deps.declareArgs is set; nil otherwise. See auditvocab.go.
	declared map[string][]string
	// toolArgs maps every registered tool to its argument names, for the
	// name/symbol alias and the schema-error rewrite. See argsMiddleware.
	toolArgs map[string][]string
	// ownersWarming is set while a background read of the commit history is
	// running for structure; see warmOwners.
	ownersWarming atomic.Bool

	definitionMu   sync.Mutex
	definitionCost *ToolDefinitionCost
}

// runMeta is the slice of a committed run's data Provenance needs.
type runMeta struct {
	gitRevision  string
	startedUnix  int64
	finishedUnix int64
	exactShare   float64
}

// New builds an MCP server exposing the tools allowed by the configured
// profile.
func New(deps Deps) (*Server, error) {
	return newServer(deps, nil)
}

// newServer builds a server. share, when set, is a server over the same index
// whose caches the new one reuses instead of building its own; see Scoped.
func newServer(deps Deps, share *Server) (*Server, error) {
	if deps.Registry == nil {
		return nil, fmt.Errorf("mcp: registry is required")
	}
	limits := deps.Limits
	if limits.MaxItems == 0 {
		limits = DefaultLimits()
	}
	// A caller that set a cap of its own and said nothing about paging keeps
	// its cap: `limit` may ask for fewer rows than MaxItems, never more.
	if limits.MaxPageItems < limits.MaxItems {
		limits.MaxPageItems = limits.MaxItems
	}

	impl := &sdk.Implementation{
		Name:    "graphlume",
		Version: Version,
		Title:   "GraphLume code intelligence",
	}

	// Opened once, here, rather than per request: Open is ~1ms and the
	// repository path never changes for the life of the server. A genuine
	// open failure (unreadable path, corrupt repository) is not fatal to the
	// server — it just means HEAD reads as unknown, same as a non-repository
	// — so the error is deliberately not propagated.
	//
	// A scoped view of another server (see Scoped) shares that server's handle
	// and caches. They are safe for concurrent use and keyed by run, so three
	// scopes over one index cost one symbol table in memory and not three.
	var (
		headRepo   *acquiregit.Repo
		assembler  *devctx.Assembler
		capDeps    capability.Deps
		prechecker *verify.PreWriteChecker
		rankings   *hotspotCache
		worktree   *groundingTree
		depsSvc    *depsdb.Service
	)
	stdioSession := ""
	if share != nil {
		headRepo, assembler, capDeps, prechecker, rankings, depsSvc = share.headRepo, share.assembler, share.capDeps, share.prechecker, share.hotspots, share.depsSvc
		stdioSession = share.stdioSession
		worktree = share.worktree
	} else {
		if deps.SessionMode == SessionModeStdio {
			stdioSession = deps.StdioSession
			if stdioSession == "" {
				stdioSession = newStdioSessionID(time.Now())
			}
		}
		headRepo, _ = acquiregit.Open(deps.Config.RepoRoot)
		assembler = devctx.NewAssembler()
		capDeps = capability.NewDeps(deps.Registry, deps.Graph)
		prechecker = verify.NewPreWriteChecker()
		rankings = newHotspotCache()
		worktree = newGroundingTree(deps.Config.RepoRoot)
		depsSvc = deps.Dependencies
		if depsSvc == nil && deps.Config.RepoRoot != "" {
			depsSvc = depsdb.NewService(depsdb.ServiceOptions{RepoRoot: deps.Config.RepoRoot})
		}
	}

	cursors, err := newCursorKey()
	if err != nil {
		return nil, err
	}

	allowed := toolFilter(deps.Config.MCPProfile, deps.AllowTools)
	var s *Server
	opts := serverOptions(allowed)
	opts.CompletionHandler = func(ctx context.Context, req *sdk.CompleteRequest) (*sdk.CompleteResult, error) {
		return s.completeArgument(ctx, req)
	}
	s = &Server{
		sdk:               sdk.NewServer(impl, opts),
		deps:              deps,
		jobs:              newJobTable(),
		limits:            limits,
		lexicalBudget:     defaultLexicalBudget,
		lexicalMaxMatches: defaultLexicalMaxMatches,
		lexicalKnownEdges: lexicalKnownEdges,
		handoffGitBudget:  defaultHandoffGitBudget,
		toolTimeout:       defaultToolTimeout,
		assembler:         assembler,
		ledgers:           newLedgerBook(),
		capDeps:           capDeps,
		runMeta:           make(map[int64]runMeta),
		headRepo:          headRepo,
		worktree:          worktree,
		prechecker:        prechecker,
		depsSvc:           depsSvc,
		hotspots:          rankings,
		usage:             newUsageBook(),
		now:               time.Now,
		cursors:           cursors,
		declared:          make(map[string][]string),
		toolArgs:          make(map[string][]string),
		stdioSession:      stdioSession,
		siblingEdits:      acquiregit.SiblingWorktreeEdits,
		escalations:       newEscalationRing(),
		indexPosition:     deps.Registry.IndexPosition,
		workingChanges:    acquiregit.ChangedFiles,
	}
	if share != nil {
		s.siblingEdits = share.siblingEdits
	}

	if err := s.registerTools(); err != nil {
		return nil, err
	}
	s.registerHookTool()
	s.registerTaskContext(allowed)
	s.registerPrompt(allowed)
	s.registerHandoff(allowed)
	s.registerTaint(allowed)
	s.registerSkeleton(allowed)
	s.registerPrecheck(allowed)
	s.registerDependency(allowed)
	s.registerTaskScope(allowed)
	s.registerStackTrace(allowed)
	s.registerCapabilities(allowed)
	s.registerStructure(allowed)
	s.registerFolders(allowed)
	s.registerChange(allowed)
	s.registerOwners(allowed)
	s.registerKnowledge(allowed)
	s.registerCommunities(allowed)
	s.registerSessionStats(allowed)
	s.registerSearchGraph(allowed)
	s.registerEstate(allowed)
	s.registerReports(allowed)
	s.registerPrompts()
	s.registerResources()
	s.registerFrontdoor(allowed)

	// usageMiddleware wraps argsMiddleware so it measures the rewritten result.
	s.sdk.AddReceivingMiddleware(s.usageMiddleware, s.argsMiddleware)
	if s.deps.RootRouter != nil {
		// Outside the argument checks, so `root` is read and dropped before
		// any schema sees it.
		s.sdk.AddReceivingMiddleware(s.rootMiddleware)
	}
	// Added last, so outermost: it sees the whole chain and keeps it, which is
	// how CallDirect reaches the tools through the same middleware as a
	// protocol call without a transport between.
	s.sdk.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		s.chain = next
		return next
	})
	// Outside the chain, so only a protocol session is answered in text alone;
	// an in-process caller still gets the structured answer it decodes.
	if s.textOnly() {
		s.sdk.AddReceivingMiddleware(textOnlyMiddleware)
	}
	return s, nil
}

// serverOptions are the SDK options every GraphLume server is built with.
//
// Capabilities is set, and empty, on purpose. Left nil the SDK advertises
// logging, which GraphLume never sends: its diagnostics go to stderr and the
// audit log, not to the client. Logging and sampling are deprecated from MCP
// 2026-07-28 (SEP-2577), so a server should not claim either. The SDK still
// adds tools and prompts, because they are registered.
func serverOptions(allowed map[string]bool) *sdk.ServerOptions {
	return &sdk.ServerOptions{
		Instructions: instructionsFor(allowed),
		Capabilities: &sdk.ServerCapabilities{},
		// Subscriptions are tracked by the SDK; the handlers accept all.
		SubscribeHandler:   func(context.Context, *sdk.SubscribeRequest) error { return nil },
		UnsubscribeHandler: func(context.Context, *sdk.UnsubscribeRequest) error { return nil },
		SetCacheable:       cacheLists,
	}
}

// listTTLMs is how long a client may keep the tools, prompts and resources a
// server lists. They follow from the build and the profile, both read when the
// server starts, so a client that reconnects needs no second copy; the bound
// is for the restart that changes one of them.
const listTTLMs = 5 * 60 * 1000

// cacheLists lets a client keep the lists. Only its own user may: a scoped
// token's server lists what that token may use.
func cacheLists(_ context.Context, req sdk.Request, c *sdk.Cacheable) {
	switch req.(type) {
	case *sdk.ListToolsRequest, *sdk.ListPromptsRequest, *sdk.ListResourcesRequest, *sdk.ListResourceTemplatesRequest:
		c.TTLMs, c.CacheScope = listTTLMs, "private"
	}
}

// Audit is the server's audit log, nil when none is kept.
func (s *Server) Audit() *AuditLog { return s.deps.Audit }

// StdioSession is this server's session id on stdio, "" on any other
// transport.
func (s *Server) StdioSession() string { return s.stdioSession }

// Tools lists the registered tool names. For `graphlume serve --list-tools` and
// for tests asserting a profile's surface.
func (s *Server) Tools() []string { return append([]string(nil), s.tools...) }

// Run serves until the context is cancelled or the transport closes.
func (s *Server) Run(ctx context.Context, t sdk.Transport) error {
	return s.sdk.Run(ctx, t)
}

// AddReceivingMiddleware adds middleware to the server and to the chain
// in-process calls (Invoker.Call, CallDirect) run through. Middleware added
// straight on SDK() after New is seen by protocol sessions only; a caller that
// answers or reroutes calls must add it here so in-process callers see it too.
// Call it before the server serves: the chain is not guarded.
func (s *Server) AddReceivingMiddleware(mw ...sdk.Middleware) {
	if s.textOnly() {
		// Middleware added here sits outside the one New added, and may build
		// a result of its own (the answer of another repository's server, the
		// no-index answer). Each is wrapped, so whichever is outermost a
		// protocol session still gets text alone.
		wrapped := make([]sdk.Middleware, len(mw))
		for i, m := range mw {
			wrapped[i] = func(next sdk.MethodHandler) sdk.MethodHandler { return textOnlyMiddleware(m(next)) }
		}
		s.sdk.AddReceivingMiddleware(wrapped...)
	} else {
		s.sdk.AddReceivingMiddleware(mw...)
	}
	for i := len(mw) - 1; i >= 0; i-- {
		s.chain = mw[i](s.chain)
	}
}

// SDK exposes the underlying server, for tests using in-memory transports.
func (s *Server) SDK() *sdk.Server { return s.sdk }

// profileLists returns, in order, the tools the minimal and standard profiles
// expose. Kept apart from profileTools so the portal's agent screen can list
// the same tools; ProfileTools is the exported view.
func profileLists() (minimal, standard []string) {
	minimal = []string{
		// First in the list because it is the tool an agent should reach for
		// before editing: one call instead of a dozen exploratory ones.
		"context",
		"overview",
		"search",
		"symbol",
		"definition",
		"references",
		"callers",
		// One call for "understand this symbol": definition, callers, callees,
		// covering tests and routes, each bounded. Without it an agent on the
		// default profile chains symbol, callers and tests.
		"explore",
	}
	// `callees` is not listed here although it is registered; it lives in
	// fullOnlyTools, because the argument above says the standard surface should
	// stay small. A name listed with no registered tool would be inert, so the
	// profile would promise a surface it does not have.
	//
	// TestProfilesOnlyNameRegisteredTools fails the build on a repeat.
	standard = append(append([]string{}, minimal...),
		"tests",
		"impact",
		// Kept out of `minimal` because overview already states the
		// figure once, and minimal's whole argument is that seven schemas is
		// the budget. It joins `standard` with impact because that is
		// the profile where an agent starts reading relationship results, and a
		// short result it cannot re-check against the index's own coverage is
		// the one an agent over-reads.
		"coverage",
		"rename",
		"endpoints",
		"tables",
		"config",
		"outline",
		"compress_diff",
		"plan",
		"blindspots",
		// What a branch or an uncommitted edit puts at risk, and a type's
		// hierarchy: the two questions an agent asked of the full profile most
		// often, so they no longer need a profile change.
		"changes",
		"implementations",
	)

	return minimal, standard
}

// ProfileTools returns copies of the minimal and standard tool lists, in order.
func ProfileTools() (minimal, standard []string) {
	m, st := profileLists()
	return append([]string(nil), m...), append([]string(nil), st...)
}

// DefaultProfileTools names the profile used when nothing chooses one, and the
// tools it exposes.
func DefaultProfileTools() (name string, tools []string) {
	minimal, standard := ProfileTools()
	if config.DefaultProfile == config.MCPStandard {
		return string(config.DefaultProfile), standard
	}
	return string(config.DefaultProfile), minimal
}

// ProfileToolCount is how many tools the profile exposes: the figure a client
// with a tool limit is compared against. `full` counts every tool that can be
// registered, the conditional ones included, so it is the most the client will
// be offered.
func ProfileToolCount(p config.MCPProfile) int {
	minimal, standard := profileLists()
	switch p {
	case config.MCPCompact, config.MCPFrontdoor:
		return 1
	case config.MCPStandard:
		return len(standard)
	case config.MCPFull:
		return len(standard) + len(fullOnlyTools()) + len(conditionalTools())
	default:
		return len(minimal)
	}
}

// fullOnlyTools are exposed by the `full` profile alone.
//
// These are whole-repository and navigation questions an agent asks rarely
// compared with "who calls this": worth having, not worth five more schemas in
// every request of a session that never uses them. `standard` therefore stays
// at the size its users chose it for, and a team that wants these opts in with
// `mcp: { profile: full }`. The REST endpoint and `graphlume tool` follow the same
// profile, so the choice is made once.
func fullOnlyTools() []string {
	return []string{
		// The old name of compress_diff, kept for one release.
		"diff",
		"patch",
		"preview_edit",
		"owners",
		"busfactor",
		"callees",
		"trace",
		"deadcode",
		"deprecated",
		"hotspots",
		"communities",
		"graph",
		// The folder view the web portal reads; see folders.go.
		"structure",
		// Full-only on purpose: a tool that reports what a session cost must
		// not add its own definition to every session that never asks. See
		// registerSessionStats.
		"stats",
		"prompt",
		"handoff",
		"taint",
		"skeleton",
		"precheck",
		"scope",
		"stacktrace",
		"dependency",
	}
}

// FullOnlyTools returns a copy of the tools only the `full` profile exposes.
func FullOnlyTools() []string { return fullOnlyTools() }

// conditionalTools are `full`-profile tools registered only when what they
// read is configured: estate needs an estate, and the report tools (policy,
// arch, deps, licenses, vulns, sbom, tour, adr, lessons) need the report runner
// the CLI supplies. They are named by ToolsOf, so a
// token's allow-list may name them, and are absent from a server built
// without their dependency, like every tool whose dependency is missing.
func conditionalTools() []string {
	return append([]string{"estate"}, reportTools()...)
}

// ConditionalTools returns a copy of the full-profile tools that register only
// when their dependency is configured.
func ConditionalTools() []string { return conditionalTools() }

// profileTools maps a profile to the tools it exposes.
//
// THE TOOL COUNT IS A PERFORMANCE CONSTRAINT, NOT A PREFERENCE.
//
// Every exposed tool's schema is injected into the agent's context on EVERY
// request, and a long tool list measurably degrades tool selection. A server
// exposing forty tools would spend context on descriptions the agent never
// uses — which is precisely the waste GraphLume exists to eliminate. Shipping a
// small default is therefore part of the product, not a limitation of it.
func profileTools(p config.MCPProfile) map[string]bool {
	minimal, standard := profileLists()

	set := func(names []string) map[string]bool {
		m := make(map[string]bool, len(names))
		for _, n := range names {
			m[n] = true
		}
		return m
	}

	switch p {
	case config.MCPCompact, config.MCPFrontdoor:
		// graphlume_edit is named here but registers only under --allow-edits.
		return map[string]bool{"graphlume": true, "graphlume_edit": true}
	case config.MCPStandard:
		return set(standard)
	case config.MCPFull:
		return nil // nil means "no filter"
	default:
		return set(minimal)
	}
}

// projectArgDescription and rootArgDescription describe the two arguments
// every tool takes. They are repeated per tool in tools/list, so they are one
// sentence each (TestSharedArgDescriptionsStayShort).
const (
	projectArgDescription = "Repository id or opened folder. Omit for the default."
	rootArgDescription    = "Path of another registered checkout or worktree. Omit for this one."
	// rootArgConfinedDescription is `root` without the opt-in: confined to
	// this server's project.
	rootArgConfinedDescription = "Path of a worktree or checkout in this project. Omit for this one."
)

// compactOutputSchema is the output schema every tool advertises.
//
// Every tool returns the same envelope (Response). Left to itself the SDK
// derives a full schema of that type for EACH tool, field descriptions
// included: about 2.7 KB repeated per tool, which was three quarters of the
// tools/list payload (62 KB of 84 KB on the full profile) and, for a client
// that forwards output schemas to its model, three quarters of the context the
// tool list costs. The envelope is documented once, in the docs and in each
// answer's own text; here it is named, not described. The structured result is
// unchanged and still validates against this. Trust is named so a client sees
// that answers mark their untrusted fields. Items name the six fields an
// agent reads, each optional and the object open, so a field not named (fqn,
// excerpt, relevance) and a strict validator both keep working.
func compactOutputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` +
		`"summary":{"type":"string"},"items":{"type":"array","items":{"type":"object","properties":{` +
		`"kind":{"type":"string"},"name":{"type":"string"},"path":{"type":"string"},"line":{"type":"integer"},` +
		`"confidence":{"type":"string"},"why":{"type":"string"}}}},"notes":{"type":"array"},` +
		`"truncated":{"type":"boolean"},"next_cursor":{"type":"string"},"index_revision":{"type":"integer"},` +
		`"trust":{"type":"object"}},"required":["summary"]}`)
}

// addTool registers a tool if the active profile allows it.
func addTool[In, Out any](s *Server, allowed map[string]bool, t *sdk.Tool, h sdk.ToolHandlerFor[In, Out]) {
	derived := t.InputSchema == nil
	if s.deps.Roots != nil {
		addProjectArg[In](t)
	}
	if s.deps.RootRouter != nil && derived {
		addRootArg[In](t, s.deps.RootRouter.argDescription())
	}
	for arg, d := range ownArgDescriptions[t.Name] {
		describeArg[In](t, arg, d)
	}
	if s.deps.declareArgs {
		names := inputArgNames[In]()
		if sc, ok := t.InputSchema.(*jsonschema.Schema); ok && sc != nil {
			for _, extra := range []string{projectArg, rootArg} {
				if _, has := sc.Properties[extra]; has && !slices.Contains(names, extra) {
					names = append(names, extra)
					sort.Strings(names)
				}
			}
		}
		s.declared[t.Name] = names
	}
	if allowed != nil && !allowed[t.Name] {
		return
	}
	if len(s.deps.PathScope) > 0 && wholeRepositoryTool(t.Name) {
		return
	}
	registered := inputArgNames[In]()
	if s.deps.Roots != nil && !slices.Contains(registered, projectArg) {
		registered = append(registered, projectArg)
		sort.Strings(registered)
	}
	if s.deps.RootRouter != nil && !slices.Contains(registered, rootArg) {
		registered = append(registered, rootArg)
		sort.Strings(registered)
	}
	s.toolArgs[t.Name] = registered
	if t.Annotations == nil {
		t.Annotations = annotationsFor(t.Name)
	}
	if t.OutputSchema == nil {
		t.OutputSchema = compactOutputSchema()
	}
	s.annotate(t)
	read := h
	h = func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
		// One call reads one state of the index: every read it makes goes
		// through a single read transaction, so a commit that lands midway
		// is not seen by half the answer. A store that cannot hold one
		// answers as before. This wrapper is inside the edit check's, so
		// the state it pins is the one the check just wrote.
		if s.deps.Registry != nil {
			if sctx, release, err := s.deps.Registry.WithSnapshot(ctx); err == nil {
				defer release()
				ctx = sctx
			}
		}
		return read(withRunMemo(ctx), req, in)
	}
	// Then the files on disk are compared with the index the check left, so
	// the answer can say whether it matches them. The tools that answer
	// before the edit check do not wait for a walk either, unless told to.
	if s.deps.Disk != nil {
		inner := h
		walk := s.deps.WaitForDisk || !answersBeforeRefresh(t.Name)
		h = func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
			return inner(withDisk(ctx, s.deps.Disk.DiskState(ctx, walk)), req, in)
		}
	}
	// Every tool answers from an index that has caught up with the agent's
	// edits, when the server is set up to check them. Done here so no tool
	// can forget it, and outside the snapshot wrapper so the snapshot and
	// the CSR generation advanceSnapshots builds both see what it wrote;
	// what the check found travels in the context to reply(), which writes
	// it into the provenance block. The exceptions, handoff and prompt, are
	// answersBeforeRefresh's.
	if s.deps.Refresher != nil && !answersBeforeRefresh(t.Name) {
		inner := h
		h = func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
			o := s.deps.Refresher.Refresh(ctx)
			s.advanceSnapshots(ctx, o)
			res, out, err := inner(withRefresh(ctx, o), req, in)
			// After the answer, not before: a notification written while the
			// call is still in flight can be overtaken by its reply.
			s.notifyRefreshed(ctx, o.Refreshed)
			return res, out, err
		}
	}
	sdk.AddTool(s.sdk, t, h)
	s.tools = append(s.tools, t.Name)
}

// advanceSnapshots hands the run this call's refresh just wrote to the
// in-memory snapshots built from it: the CSR graph's next generation is
// patched from the current one with the files the run's change log names,
// and swapped in before this call reads it. Other calls meanwhile answer
// from the current generation. A refresh that wrote nothing has nothing to
// hand on, and a failed build leaves the next reader to build it.
func (s *Server) advanceSnapshots(ctx context.Context, o RefreshOutcome) {
	if len(o.Refreshed) == 0 || s.deps.Graph == nil {
		return
	}
	_ = s.deps.Graph.Advance(ctx)
}

// ------------------------------------------------------------- isError policy
//
// AN isError RESULT IS A STATEMENT ABOUT THE TOOL, NOT ABOUT THE ANSWER.
//
// The host surfaces isError to the model as "this call failed". A model that
// sees a tool fail early concludes the toolset is broken and STOPS CALLING IT
// FOR THE REST OF THE SESSION — measured repeatedly, and the cost is not the
// one bad answer, it is every answer GraphLume would have given afterwards. A
// server that flags "you have not indexed yet" as a failure has therefore
// disabled itself over a condition the user fixes with one command.
//
// So isError is reserved for exactly two things:
//
//   - SECURITY REFUSALS — GraphLume declined to do what was asked.
//   - GENUINE MALFUNCTION — storage failed, a traversal errored, or the call
//     was malformed. Something is wrong that the agent cannot fix by asking a
//     better question, and pretending otherwise would hand it a plausible
//     empty answer built on a broken read.
//
// Everything else is a RECOVERABLE STATE OF THE WORLD: no index yet, an empty
// index, a symbol that simply is not present. The tool worked perfectly; the
// answer is "nothing, and here is what to do next". Those return through
// guide(), which produces an ordinary SUCCESSFUL result whose text carries the
// next step. The next step is the load-bearing part — an agent that reads "no
// index — run 'graphlume index'" acts on it, whereas one that reads a failure
// gives up on the server.

// errNotIndexed marks the recoverable "nothing has been indexed yet" state.
//
// It exists so callers can tell that condition apart from a storage failure.
// Both arrive from CurrentRun as an error; only one of them is GraphLume
// malfunctioning, and they must not be answered the same way.
var errNotIndexed = errors.New("no committed index for this project")

// errIndexing marks the first index being built: nothing is committed yet, but
// something is on its way. Distinct from errNotIndexed so the guidance differs.
var errIndexing = errors.New("the first index for this project is still being built")

// currentRun resolves the committed index revision: once per tool call when
// the call's context carries a memo (every tool call's does, see addTool),
// otherwise from the store each time (background work such as PrewarmIndex).
func (s *Server) currentRun(ctx context.Context) (int64, string, error) {
	m, ok := ctx.Value(runMemoKey{}).(*runMemo)
	if !ok {
		return s.readCurrentRun(ctx)
	}
	m.once.Do(func() { m.id, m.status, m.err = s.readCurrentRun(ctx) })
	return m.id, m.status, m.err
}

// readCurrentRun resolves the committed index revision from the store.
//
// The two failure modes are kept DISTINCT on purpose. "Nothing is indexed" is
// recoverable and gets guidance; a read that failed for any other reason is a
// malfunction and must not be dressed up as "you have not indexed yet" —
// that advice would send the user to re-run an index against a broken store.
func (s *Server) readCurrentRun(ctx context.Context) (int64, string, error) {
	if s.onRunRead != nil {
		s.onRunRead()
	}
	run, err := s.deps.Registry.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, registry.ErrNoCommittedRun) {
			staging, serr := s.deps.Registry.StagingRun(ctx)
			if serr != nil {
				return 0, "absent", fmt.Errorf("read the staging index: %w", serr)
			}
			if staging != nil {
				return 0, string(model.StatusIndexing), errIndexing
			}
			return 0, "absent", errNotIndexed
		}
		return 0, "absent", fmt.Errorf("read the committed index: %w", err)
	}
	var exactShare float64
	stamp := fmt.Sprintf("%d/%d/%d", run.ID, run.SymbolsFound, run.EdgesFound)
	// The run's times stand in for its write position only when that
	// cannot be read. Every pass that finishes stamps them, one that found
	// nothing to change included (the watcher, a hook, the edit check), and
	// such a pass leaves the mutation sequence alone so that nothing is
	// loaded again; with the times in the stamp it dropped the symbol index
	// all the same.
	positioned := false
	if s.deps.Registry != nil {
		if rs, err := s.deps.Registry.ResolutionStats(ctx, run.ID); err == nil {
			if rs.Resolved > 0 {
				exactShare = float64(rs.ByCompiler) / float64(rs.Resolved)
			}
			stamp += fmt.Sprintf("/%d/%d/%d", rs.Total, rs.Resolved, rs.ByCompiler)
		}
		// The run's mutation sequence and content fingerprint: its write
		// count moves with every write to its symbols and files, so a writer
		// that forgot MarkMutated (and left the run's counts alone) still
		// moves the stamp and the symbol index is read again. The vector
		// write count is left out: the symbol index reads no vectors, and
		// the background embedder writes them in steps of thousands, which
		// would otherwise drop the index on every step.
		if fp, err := s.deps.Registry.CatalogueFingerprint(ctx, run.ID); err == nil {
			stamp += fmt.Sprintf("/%d/%d/%d/%d/%d/%d", fp.MutationSeq, fp.Writes, fp.Files, fp.Symbols, fp.MaxFileID, fp.MaxSymbolID)
			positioned = true
		}
	}
	if !positioned {
		stamp += fmt.Sprintf("/t%d/%d", run.StartedUnix, run.FinishedUnix)
	}
	// An incremental update (watch, a git hook's index pass, resolve)
	// rewrites this run in place under the same ID. The capability cache is
	// keyed by ID, so without this a session kept answering from the symbol
	// index it loaded first, however the code changed underneath it.
	s.capDeps.Freshen(stamp)
	s.runStamp.Store(stamp)
	s.rememberRunMeta(run.ID, run.GitRevision, run.StartedUnix, run.FinishedUnix, exactShare)
	return run.ID, string(run.Status), nil
}

// rememberRunMeta caches a committed run's git revision, start time, and exact share,
// keyed by run ID, for reply() to build Provenance from without a second
// registry read.
//
// Bounded to the current run plus the previous one: a long-lived server
// across many reindexes must not grow this map without bound (docs/development.md
// §4.4), and nothing past the current run is ever looked up again.
func (s *Server) rememberRunMeta(runID int64, gitRevision string, startedUnix, finishedUnix int64, exactShare float64) {
	s.runMetaMu.Lock()
	defer s.runMetaMu.Unlock()
	if _, exists := s.runMeta[runID]; !exists {
		s.runMetaOrder = append(s.runMetaOrder, runID)
	}
	s.runMeta[runID] = runMeta{gitRevision: gitRevision, startedUnix: startedUnix, finishedUnix: finishedUnix, exactShare: exactShare}
	for len(s.runMetaOrder) > 2 {
		oldest := s.runMetaOrder[0]
		s.runMetaOrder = s.runMetaOrder[1:]
		delete(s.runMeta, oldest)
	}
}

// noRun turns a currentRun failure into the result it deserves.
//
// Every tool starts by resolving the run, so this is the single most frequently
// hit branch in the server — and, before the policy above, the single most
// likely place for a first-call isError to teach an agent that GraphLume is
// broken.
func (s *Server) noRun(ctx context.Context, req *sdk.CallToolRequest, err error) (*sdk.CallToolResult, *Response, error) {
	if errors.Is(err, errIndexing) {
		return s.guide(ctx, req, 0, string(model.StatusIndexing),
			"The first index for this project is still being built, so there is nothing to answer from yet.",
			"Wait for 'graphlume index' to finish, then ask again. Do not start a second index. "+
				"If no index is running, a previous one was interrupted: run 'graphlume index' again.")
	}
	if errors.Is(err, errNotIndexed) {
		return s.guide(ctx, req, 0, "absent",
			"UNKNOWN — No index has been built for this project yet, so there is nothing to answer from.",
			"Run 'graphlume index' in the project root, then ask again. This is not a tool "+
				"failure: GraphLume is working and the index is simply absent.")
	}
	return failFrom(err, "%v", err)
}

// guide returns a SUCCESS-shaped result describing a recoverable condition.
//
// Shaped exactly like a real answer — same framing, same revision line — with
// zero items and notes that say what happened and what to do about it. The
// agent reads a working tool that found nothing, which is the truth.
func (s *Server) guide(ctx context.Context, req *sdk.CallToolRequest, runID int64, status, summary string, notes ...string) (*sdk.CallToolResult, *Response, error) {
	return s.reply(ctx, req, &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary:       summary,
		Notes:         notes,
	})
}

// missingSymbol is the recoverable "that name is not in the index" answer.
//
// Shared by every tool that takes a symbol name, because the guidance is the
// same one and because a tool that grew its own wording would eventually grow
// its own isError with it.
func (s *Server) missingSymbol(ctx context.Context, req *sdk.CallToolRequest, runID int64, status, name string) (*sdk.CallToolResult, *Response, error) {
	notes := []string{
		"The index has no definition under that exact name. Try search for a partial " +
			"match, check the spelling, or confirm the file is indexed — generated, oversized " +
			"and excluded files are not. Absence here is not proof the symbol does not exist.",
	}
	summary := fmt.Sprintf("No symbol named %q in the index.", name)
	if lead, note := s.unparsedNaming(ctx, runID, name); lead != "" {
		summary = lead
		notes = append(notes, note)
	}
	return s.guide(ctx, req, runID, status, summary,
		append(notes, s.nearNameNote(ctx, runID, name))...)
}

// unparsedNaming is the first line and note of a miss whose name occurs in a
// file no definition is read from (a text-only language, or a file over the
// size limit): the definition may well be there, so the miss is UNKNOWN, not
// an absence. Empty when no such file holds the name.
func (s *Server) unparsedNaming(ctx context.Context, runID int64, name string) (lead, note string) {
	where := s.unparsedWhere(ctx, runID, name)
	if where == "" {
		return "", ""
	}
	lead = fmt.Sprintf("UNKNOWN — no definition named %q is in the index, but the name occurs in %s, "+
		"which the index holds as text only and reads no definitions from.", name, where)
	note = "Files in a language without a definition query, and files over the size limit, are searchable " +
		"by text but yield no symbols and no relationships: read the file named above, or use search."
	return lead, note
}

// unparsedWhere names up to three files that hold name and that no definition
// is read from, with their languages. Empty when there is none.
func (s *Server) unparsedWhere(ctx context.Context, runID int64, name string) string {
	if s.deps.Registry == nil || runID == 0 {
		return ""
	}
	files, err := s.deps.Registry.UnparsedFilesNaming(ctx, runID, name, 3)
	if err != nil {
		return ""
	}
	where := make([]string, 0, len(files))
	for _, f := range files {
		where = append(where, fmt.Sprintf("%s (%s)", f.Path, f.Detail))
	}
	return strings.Join(where, ", ")
}

// nearNameBudget bounds the look for near names: the answer is already a miss,
// and a slow guess must not make it slower.
//
// A var only so TestMain can raise it before any test runs: under the race
// detector on a loaded machine 100 ms is not enough for a two-name lookup.
var nearNameBudget = 100 * time.Millisecond

// nearNameNote lists up to five indexed names spelled like name, ready to pass
// back as name, and says they are spelling matches. Silence is also said: no
// near name is no proof the symbol is absent, and a lookup that ran out of time
// says its list may be short.
func (s *Server) nearNameNote(ctx context.Context, runID int64, name string) string {
	if s.deps.Registry == nil {
		return "Near names were not looked up."
	}
	near, complete, err := s.deps.Registry.NearNames(ctx, runID, name, 5, nearNameBudget)
	if err != nil {
		return "Near names could not be looked up: " + err.Error()
	}
	if len(near) == 0 {
		if !complete {
			return "No near name was found before the lookup ran out of time. Absence of a suggestion is not proof the symbol does not exist."
		}
		return "No indexed name is spelled like that. Absence of a suggestion is not proof the symbol does not exist."
	}
	out := "Near names, matched by spelling only (not evidence one is what you meant), each ready to pass as name: " +
		strings.Join(near, ", ") + "."
	if !complete {
		out += " The lookup ran out of time, so this list may be short."
	}
	return out
}

// reply packages a Response as an MCP result, bounded and framed.
//
// Every tool returns through here. Centralising it means bounding and untrusted
// framing cannot be forgotten by a tool author, which is the only way a rule
// like this survives contact with a growing tool set.
//
// It is also the ONE place Provenance is attached. Every tool already sets
// IndexRevision/IndexStatus on its own Response literal, and every one of
// those literals passes through here before it reaches the agent — so this is
// the single site where forgetting is impossible, rather than one more thing
// each tool author must remember to do.
func (s *Server) reply(ctx context.Context, req *sdk.CallToolRequest, r *Response) (*sdk.CallToolResult, *Response, error) {
	return s.respond(ctx, req, r, false, freshArg{})
}

// replyDeduped is reply for a tool that takes fresh (freshArg): an excerpt
// this session was already sent, and that is provably unchanged, is replaced
// by a pointer to the earlier copy unless the caller asked for fresh. Dedup
// runs AFTER Bound on purpose: the ledger must record what the agent actually
// received, never what a tool proposed before the bounds trimmed it. See
// dedup.go.
func (s *Server) replyDeduped(ctx context.Context, req *sdk.CallToolRequest, r *Response, fresh freshArg) (*sdk.CallToolResult, *Response, error) {
	return s.respond(ctx, req, r, true, fresh)
}

// respond is reply and replyDeduped.
func (s *Server) respond(ctx context.Context, req *sdk.CallToolRequest, r *Response, dedup bool, fresh freshArg) (*sdk.CallToolResult, *Response, error) {
	// First, before any note is written from the answer's files and before
	// anything is counted, bounded or graded: what the caller may not see
	// must not shape the answer it gets.
	r.narrowToPaths(s.deps.PathScope)
	if instead := s.unmatchedFilter(ctx, r); instead != nil {
		r = instead
	}
	if s.at != nil {
		r.Summary = s.at.Label() + " " + r.Summary
		r.Notes = append(r.Notes, s.at.Notes()...)
	}
	if r.IndexRevision > 0 {
		if note := s.stagingNote(ctx, r.IndexRevision); note != "" {
			r.Notes = append(r.Notes, note)
		}
		if note := s.enrichmentNote(); note != "" {
			r.Notes = append(r.Notes, note)
		}
		if note, clause, progress := s.pendingNote(ctx, r.IndexRevision, r.Items); note != "" {
			r.Notes = append(r.Notes, note)
			r.pendingClause = clause
			r.IndexUpdating = progress
		}
		if s.at == nil {
			// The working tree is not the revision an at answer describes.
			s.fileStateNotes(ctx, r)
		}
		if note, clause := s.captureNote(ctx, r.IndexRevision, r.captureReads); note != "" {
			r.Notes = append(r.Notes, note)
			r.captureClause = clause
		}
	}
	s.rebuildingClause(r)
	s.indexGoneClause(r)
	if r.IndexRevision > 0 && r.indexVersion == "" {
		r.indexVersion = s.indexVersion(ctx, r.IndexRevision)
	}
	// Before Bound, so the note is charged against the output cap.
	if note := s.changedSinceSent(ctx, req, r.IndexRevision, r.indexVersion); note != "" {
		r.Notes = append(r.Notes, note)
	}
	if r.Provenance == nil {
		r.Provenance = s.provenanceFor(ctx, r.IndexRevision)
	}
	r.unseenClause = s.unseenClause(ctx, r)
	r.proseNames = s.proseNamesOf(ctx, r.IndexRevision)
	s.stampContentHashes(ctx, r)
	target := takeTarget(ctx, r, s.deps.PathScope)
	s.attachInvariants(ctx, r, target)
	s.attachMemoryHint(ctx, r, target)
	// The tool's own summary, kept so the lead can be recomputed in front of
	// it. What the lead says depends on what Bound cuts, and what Bound cuts
	// depends on how long the summary is.
	base := clipEchoed(r.Summary)
	r.Summary = base
	for i := range r.Notes {
		r.Notes[i] = clipEchoed(r.Notes[i])
	}
	// A cursor is checked before anything is bounded or graded: rows read at
	// a position the index no longer has are not an answer to send.
	if p := r.Page; p != nil && p.takesCursor {
		if err := s.checkCursor(req, p); err != nil {
			// A cursor whose row is gone is recoverable (read from the first
			// page), so it is an answer with guidance, not an error. The
			// guide carries no Page, so it does not come back through here.
			var ce *cursorError
			if errors.As(err, &ce) && ce.code == codeAnchorGone {
				return s.guide(ctx, req, r.IndexRevision, r.IndexStatus,
					"anchor_gone: the row this cursor continues after is no longer in the answer, so there are no rows on this page.",
					ce.hint())
			}
			return pageFailure(err)
		}
		p.mint = s.cursorMinter(req)
	}
	r.attachWeakConfidenceNote()
	whole := r.wholeText()
	r.Bound(s.limits)
	s.keepCutText(r, whole)
	if r.wasCut() {
		base = r.cutSummary
		r.Summary = base
	}

	// Grade AFTER bounding, then re-bound, because each depends on the other:
	// a verdict computed before Bound describes results the agent never
	// receives, and a verdict rendered into the text adds bytes Bound has to
	// charge for. The loop settles that in practice after one pass — it runs
	// again only if charging the verdict cost an item, in which case the
	// histogram is stale and has to be recomputed against what survived. It
	// terminates because Items only ever shrinks.
	for {
		before := len(r.Items)
		r.gradeSelf()
		r.reconcileEpistemic()
		r.attachWeakConfidenceNote()
		// THE FIRST LINE. An answer the index cannot stand behind says so
		// before it says anything else; see Response.lead.
		lead := r.lead()
		r.Summary = lead + base
		r.Bound(s.limits)
		if len(r.Items) == before && r.lead() == lead {
			break
		}
	}

	// Strip unrequested item fields before budget cutting so more projected
	// rows fit inside the caller's token budget, while preserving full
	// provenance for the epistemic grading loop above.
	r.applyFields(fieldsFrom(ctx))

	// After grading and before the dedup ledger: the caller's own budget cuts
	// rows from the tail, and only what is kept may count as sent.
	if r.settleWholes() {
		r.Bound(s.limits)
	}
	limit := r.limit
	if n := budgetFrom(ctx); n > 0 && (!limit.given || n < limit.tokens) {
		limit.tokens, limit.arg, limit.given = n, "budget", true
	}
	r.fitBudget(limit, func(r *Response) {
		r.gradeSelf()
		r.reconcileEpistemic()
		r.attachWeakConfidenceNote()
		if r.wasCut() {
			base = r.cutSummary
		}
		r.settleWholes()
		r.Summary = r.lead() + base
	})

	if dedup {
		noteReplaced(ctx, replacedPointer, int64(s.dedup(req, r, fresh)))
	}
	if n := s.conversationLedger(req).deliverStanding(s.deps.Config.ProjectName, r, !fresh.Fresh); n > 0 {
		noteReplaced(ctx, replacedPointer, int64(n))
	}
	// Last, so it counts the files named by the answer as sent.
	s.noteCitations(ctx, req, r)
	if r.TestPlan != nil && wireTransport(s.transportOf(req)) {
		short := r.TestPlan.WithNames(maxPlanNames)
		r.TestPlan = &short
	}
	return &sdk.CallToolResult{
		Content: []sdk.Content{&sdk.TextContent{Text: r.RenderText()}},
	}, r, nil
}

// stampContentHashes sets ContentHash on every item that carries an excerpt
// of a file the index holds at r's revision and has none yet. One lookup per
// distinct path; a path the index does not hold, or a failed lookup, leaves
// the item unstamped rather than failing the answer.
func (s *Server) stampContentHashes(ctx context.Context, r *Response) {
	if s.deps.Registry == nil || r.IndexRevision == 0 {
		return
	}
	known := map[string]string{}
	for i := range r.Items {
		it := &r.Items[i]
		if it.Excerpt == "" || it.Path == "" || it.ContentHash != "" {
			continue
		}
		h, ok := known[it.Path]
		if !ok {
			if f, err := s.deps.Registry.FileByPath(ctx, r.IndexRevision, it.Path); err == nil && f != nil {
				h = f.ContentHash
			}
			known[it.Path] = h
		}
		it.ContentHash = h
	}
}

// dedup withholds what this session already holds, or records what a fresh
// answer served.
//
// Only a conversation has a ledger. A front-end session (REST, CLI) is a
// series of unrelated questions, so nothing it was sent earlier may be elided
// now. Nor does a stateless HTTP server have a conversation to remember: each
// request is a session of its own, and calls are grouped by client at best,
// which may be several conversations at once. Withholding source from one of
// them because another was sent it is the failure dedup.go exists to avoid, so
// there dedup is off.
//
// It returns the rendered bytes the answer lost to pointers, for the usage
// report; zero when nothing was withheld.
func (s *Server) dedup(req *sdk.CallToolRequest, r *Response, fresh freshArg) int {
	l := s.conversationLedger(req)
	if l == nil {
		return 0
	}
	if fresh.Fresh {
		l.servedFresh(s.deps.Config.ProjectName, r)
		l.deliverStable(s.deps.Config.ProjectName, r, false)
		return 0
	}
	return l.apply(s.deps.Config.ProjectName, r) + l.deliverStable(s.deps.Config.ProjectName, r, true)
}

// conversationLedger is the ledger of the conversation req belongs to, or nil
// when it has none: no session, a stateless server, or a front-end session.
func (s *Server) conversationLedger(req *sdk.CallToolRequest) *sessionLedger {
	ss := sessionOf(req)
	if ss == nil || s.deps.SessionMode == SessionModeStateless {
		return nil
	}
	if _, frontEnd := s.frontEnds.Load(ss); frontEnd {
		return nil
	}
	agent, forgot := s.callerOf(req)
	l := s.ledgers.forCaller(ss, agent)
	l.forget(forgot)
	return l
}

// callIDMeta is where Claude Code gives a call's id, the tool_use_id its hooks
// are given.
const callIDMeta = "claudecode/toolUseId"

// callerOf is Deps.CallerOf for the call req, empty when the call has no id.
func (s *Server) callerOf(req *sdk.CallToolRequest) (agent, forgot string) {
	if s.deps.CallerOf == nil || req.Params == nil {
		return "", ""
	}
	id, _ := req.Params.Meta[callIDMeta].(string)
	if id == "" {
		return "", ""
	}
	return s.deps.CallerOf(id)
}

// provenanceFor builds the Provenance envelope for a response reporting
// runID.
//
// builtAtSHA comes from runMeta, cached by currentRun() moments earlier in
// this same request — no second registry read. headSHA comes from
// headSHA, read fresh on every call — see the field comment on headRepo for
// why that is cheap enough to not need caching.
func (s *Server) provenanceFor(ctx context.Context, runID int64) *Provenance {
	var builtAtSHA string
	var ageSeconds int64
	var resolvedAt string
	var exactShare float64
	if runID != 0 {
		s.runMetaMu.RLock()
		meta, ok := s.runMeta[runID]
		s.runMetaMu.RUnlock()
		if ok {
			builtAtSHA = meta.gitRevision
			if meta.startedUnix > 0 {
				ageSeconds = time.Now().Unix() - meta.startedUnix
				if ageSeconds < 0 {
					ageSeconds = 0
				}
			}
			// References are resolved at the END of a pass (a full index's
			// resolve, or the resolve inside an incremental refresh), and
			// every pass re-stamps finished_unix. The start time named the
			// moment the pass began, which is earlier than any resolve in it.
			if meta.finishedUnix > 0 {
				resolvedAt = time.Unix(meta.finishedUnix, 0).UTC().Format(time.RFC3339)
			}
			exactShare = meta.exactShare
		}
	}
	p := ProvenanceFor(builtAtSHA, s.headSHA(ctx), ageSeconds)
	s.classifyDivergence(ctx, p)
	p.LastResolvedAt = resolvedAt
	p.ExactShare = exactShare
	if s.deps.MetaDir != "" {
		p.LastAutoIndex = autorun.Read(s.deps.MetaDir)
		var q indexhealth.Queue
		if runID != 0 && s.deps.Registry != nil {
			f := s.factsFor(ctx, runID)
			q = f.queue
			if f.pendingErr == nil {
				q.Pending = int64(f.pendingN)
			}
		}
		if h := indexhealth.Read(s.deps.MetaDir, filepath.Join(s.deps.MetaDir, "index.db"), runID != 0, q, time.Now()); h.State != indexhealth.StateReady {
			p.IndexHealth = &h
		}
		if rec, ok := proofsource.Load(s.deps.MetaDir); ok {
			p.ProofSource = rec.Label()
		}
	}
	d, compared := diskFrom(ctx)
	if s.at != nil {
		// An answer at another revision does not describe the working tree.
		compared = false
	}
	if o, ok := refreshFrom(ctx); ok {
		// A comparison after the check that found the files still matching
		// the index moves "edits saved up to" forward to it.
		if compared && d.Compared && len(d.Changed) == 0 && d.At.After(o.LastCheck) && !o.LastCheck.IsZero() {
			o.LastCheck = d.At
		}
		applyRefresh(p, o)
	}
	if compared {
		applyDisk(p, d)
	}
	return p
}

// classifyDivergence refines a "behind" freshness: when the build commit is
// not an ancestor of HEAD the index describes another line of history, so it
// is "diverged". A commit that cannot be read leaves the answer "unknown".
func (s *Server) classifyDivergence(ctx context.Context, p *Provenance) {
	if p.Freshness != FreshnessBehind || s.headRepo == nil {
		return
	}
	ok, err := s.headRepo.IsAncestor(ctx, p.BuiltAtSHA, p.HeadSHA)
	switch {
	case err != nil:
		p.Freshness = FreshnessUnknown
	case !ok:
		p.Freshness = FreshnessDiverged
	}
}

// headSHA returns the repository's current HEAD, read fresh via go-git
// (never a `git` subprocess — see internal/acquire/git's package doc) on
// every call. Returns "" when the project is not a git repository, when
// HEAD could not be resolved (including a cancelled ctx), or when git
// support is unavailable; ProvenanceFor treats an empty HEAD as unknown,
// never as a match.
func (s *Server) headSHA(ctx context.Context) string {
	if s.headRepo == nil {
		return ""
	}
	sha, err := s.headRepo.HeadSHA(ctx)
	if err != nil {
		return ""
	}
	return sha
}

// stagingNote says when an answer from the committed run may be stale because
// a newer run is being built. Empty when there is nothing to say.
//
// A failed check is reported rather than swallowed: "could not check" and
// "nothing to check" must not render the same.
func (s *Server) stagingNote(ctx context.Context, committedID int64) string {
	f := s.factsFor(ctx, committedID)
	if f.stagingErr != nil {
		return fmt.Sprintf("Could not check whether a newer index is being built: %v.", f.stagingErr)
	}
	if f.stagingID == 0 || f.stagingID <= committedID {
		return ""
	}
	return fmt.Sprintf("A newer index (run %d) is being built. This answer is from run %d and may "+
		"not reflect recent edits; ask again when indexing finishes. If no index is running, "+
		"a previous one was interrupted.", f.stagingID, committedID)
}

// enrichmentNote says, while compiler enrichment runs in the background,
// that this answer can still gain proof, and where: the projects whose
// compiler indexer has not finished keep heuristic edges until it does.
func (s *Server) enrichmentNote() string {
	if s.deps.Config.RepoRoot == "" {
		return ""
	}
	st, ok := enrich.Load(filepath.Join(s.deps.Config.RepoRoot, ".graphlume"))
	if !ok || !st.Running() {
		return ""
	}
	done, total := st.Done()
	pending := st.Pending()
	where := ""
	if len(pending) > 0 {
		shown := pending
		if len(shown) > 4 {
			shown = shown[:4]
		}
		where = " Edges in " + strings.Join(shown, ", ")
		if len(pending) > len(shown) {
			where += fmt.Sprintf(" and %d more", len(pending)-len(shown))
		}
		where += " are heuristic until their indexer finishes."
	}
	return fmt.Sprintf("Compiler proof is still being added in the background (%d of %d indexers done): "+
		"an edge below exact here may become exact, or be withdrawn, soon.%s", done, total, where)
}

// pendingNote says, while an incremental pass is part way, that the index mixes updated files with files not applied yet, (clause) names this answer's files among the latter, and progress is the "index updating: N of M files" header.
func (s *Server) pendingNote(ctx context.Context, runID int64, items []Item) (note, clause, progress string) {
	f := s.factsFor(ctx, runID)
	n := f.pendingN
	if f.pendingErr != nil || n == 0 {
		return "", "", ""
	}
	note = fmt.Sprintf("An update of the index is part way through: %d changed file(s) are not applied yet, "+
		"so files already updated sit beside files that still describe their earlier text. Ask again when it finishes.", n)
	if p, err := s.deps.Registry.PendingProgress(ctx, runID); err == nil && p.String() != "" {
		progress = p.String()
		note = progress + ". " + note
	}
	seen := map[string]bool{}
	var paths []string
	for _, it := range items {
		if it.Path != "" && !seen[it.Path] {
			seen[it.Path] = true
			paths = append(paths, it.Path)
		}
	}
	if len(paths) == 0 {
		return note, "", progress
	}
	pending, err := s.deps.Registry.PendingAmong(ctx, runID, paths)
	if err != nil || len(pending) == 0 {
		return note, "", progress
	}
	shown := pending
	if len(shown) > 3 {
		shown = shown[:3]
	}
	clause = strings.Join(shown, ", ")
	if rest := len(pending) - len(shown); rest > 0 {
		clause += fmt.Sprintf(" and %d more", rest)
	}
	if len(pending) == 1 {
		clause += " is part of an update not yet applied, so what is shown for it may describe its earlier text"
	} else {
		clause += " are part of an update not yet applied, so what is shown for them may describe their earlier text"
	}
	return note, clause, progress
}

// fileStateNotes is the one place an answer says that a file it rests on has
// changed since what the answer shows was built from it. There are two such
// states, each said once per file and in its own words:
//
//   - changed on disk since it was indexed, while the edit check could not
//     catch up (answerFreshNote): the answer opens UNRELIABLE and names it;
//   - indexed, but changed since the compiler index was built
//     (proofPendingNote): a note says its relations below exact are not
//     re-proven yet.
//
// A file in the first state is not also named in the second: what the
// answer shows of it is older than either proof.
func (s *Server) fileStateNotes(ctx context.Context, r *Response) {
	root := s.deps.Config.RepoRoot
	if root == "" || len(r.Items) == 0 || s.deps.Registry == nil {
		return
	}
	seen := map[string]bool{}
	var paths []string
	for _, it := range r.Items {
		if it.Path != "" && !seen[it.Path] {
			seen[it.Path] = true
			paths = append(paths, it.Path)
		}
	}
	stale := s.answerFreshNote(ctx, r, root, paths)
	if len(stale) > 0 {
		kept := paths[:0:0]
		for _, p := range paths {
			if !stale[p] {
				kept = append(kept, p)
			}
		}
		paths = kept
	}
	s.proofPendingNote(ctx, r, root, paths)
}

// indexMayBeBehind reports whether this call's edit check left files the
// agent may have changed unindexed: another process held the index, part of
// the change is still being applied, the check failed, or a git operation
// deferred it. A check that caught up needs no comparison of its own.
func indexMayBeBehind(o RefreshOutcome) bool {
	return o.Busy || o.Pending > 0 || o.Err != nil || o.HeldOp != ""
}

// answerFreshNote compares the answer's files with the working tree when the
// edit check may not have caught up (checkAnswerFreshness), puts the files
// that differ in the first line and returns them.
func (s *Server) answerFreshNote(ctx context.Context, r *Response, root string, paths []string) map[string]bool {
	// The call's comparison with the files on disk already names the files
	// that differ: nothing to hash.
	if stale := diskStaleAmong(ctx, paths); len(stale) > 0 {
		fr := answerFreshness{Stale: stale, Checked: len(paths)}
		sort.Strings(fr.Stale)
		r.staleClause = fr.Clause()
		out := make(map[string]bool, len(stale))
		for _, p := range stale {
			out[p] = true
		}
		return out
	}
	if d, ok := diskFrom(ctx); ok && d.Compared && s.at == nil {
		// Compared, and none of the answer's files differs.
		return nil
	}
	o, ok := refreshFrom(ctx)
	if !ok || !indexMayBeBehind(o) {
		return nil
	}
	stamps, err := s.deps.Registry.FileStampsAmong(ctx, r.IndexRevision, paths)
	if err != nil {
		return nil
	}
	files := make([]answerFile, 0, len(stamps))
	for _, p := range paths {
		if st, ok := stamps[p]; ok && st.ContentHash != "" {
			files = append(files, answerFile{Path: p, Hash: st.ContentHash})
		}
	}
	fr := checkAnswerFreshness(ctx, root, files, answerFreshLimits{})
	r.staleClause = fr.Clause()
	if note := fr.Note(); note != "" {
		r.Notes = append(r.Notes, note)
	}
	if len(fr.Stale) == 0 {
		return nil
	}
	out := make(map[string]bool, len(fr.Stale))
	for _, p := range fr.Stale {
		out[p] = true
	}
	return out
}

// proofPendingNote marks the files among paths whose compiler proof is
// outdated (proofcache.Pending) and says so in a note.
func (s *Server) proofPendingNote(ctx context.Context, r *Response, root string, paths []string) {
	if len(paths) == 0 {
		return
	}
	pending, err := proofcache.Pending(ctx, s.deps.Registry, r.IndexRevision, root, paths)
	if err != nil || len(pending) == 0 {
		return
	}
	r.ProofPending = pending
	shown := pending
	if len(shown) > 3 {
		shown = shown[:3]
	}
	list := strings.Join(shown, ", ")
	if rest := len(pending) - len(shown); rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	r.Notes = append(r.Notes, "The compiler proof of "+list+" is outdated (the file changed since the compiler index was built): "+
		"relations of these files below exact are not re-proven until the next resolve.")
}

// projectArg is the optional argument every tool takes to name which of the
// roots a client opened it should answer for.
const projectArg = "project"

// addProjectArg adds the optional `project` argument to t's input schema,
// derived as the SDK would derive it; only a server that lists roots has it,
// so the schema of every other server costs nothing extra. A tool that already has one, or whose
// schema is written by hand, is left alone. This server answers for one
// project: the argument is read by the layer in front of it that serves
// several (internal/cli serve), and ignored here.
func addProjectArg[In any](t *sdk.Tool) {
	if t.InputSchema != nil {
		return
	}
	rt := reflect.TypeFor[In]()
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return
	}
	schema, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
	if err != nil || schema == nil || schema.Type != "object" {
		return
	}
	if _, has := schema.Properties[projectArg]; has {
		return
	}
	if schema.Properties == nil {
		schema.Properties = map[string]*jsonschema.Schema{}
	}
	schema.Properties[projectArg] = &jsonschema.Schema{
		Type: "string",
		// Every tool carries this argument, so its description is paid once
		// per tool in tools/list: the long form was 2.9 KB of the default
		// profile's 25 KB.
		Description: projectArgDescription,
	}
	t.InputSchema = schema
}

// ownArgDescriptions is what an argument says on a tool where the shared
// text would be wrong. The page arguments are one type for every list tool:
// callers and references page at siteListDefaultRows, not the server's
// default, and on context limit is another name for max_files, whose
// description already gives the default.
var ownArgDescriptions = map[string]map[string]string{
	"callers":    {"limit": "Most rows to return. Default 25, maximum 200."},
	"references": {"limit": "Most rows to return. Default 25, maximum 200."},
	"context":    {"limit": "Alias of max_files."},
}

// describeArg replaces the description of one argument in a tool's input
// schema, deriving the schema from In first when the tool has none yet (the
// same derivation the SDK would do, as addProjectArg does it).
func describeArg[In any](t *sdk.Tool, arg, description string) {
	sc, _ := t.InputSchema.(*jsonschema.Schema)
	if t.InputSchema == nil {
		rt := reflect.TypeFor[In]()
		if rt.Kind() == reflect.Pointer {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct {
			return
		}
		derived, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
		if err != nil || derived == nil || derived.Type != "object" {
			return
		}
		sc = derived
	}
	if sc == nil {
		return
	}
	if p, ok := sc.Properties[arg]; ok && p != nil {
		p.Description = description
		t.InputSchema = sc
	}
}

// writingTools are the tools that change the repository. Every other tool
// reads the index and answers the same way twice.
var writingTools = map[string]bool{"graphlume_edit": true}

// annotationsFor is the hint block a tool advertises: whether it only reads,
// whether it can destroy, whether repeating it is harmless, and a title.
// Clients use these to decide what to auto-approve, so a tool that writes is
// the one that must not claim readOnlyHint.
func annotationsFor(name string) *sdk.ToolAnnotations {
	title := "GraphLume " + strings.ReplaceAll(strings.TrimPrefix(name, "graphlume_"), "_", " ")
	if name == "graphlume" {
		title = "GraphLume code intelligence"
	}
	closed := false
	if writingTools[name] {
		destructive := true
		return &sdk.ToolAnnotations{Title: title, DestructiveHint: &destructive, OpenWorldHint: &closed}
	}
	destructive := false
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &closed}
}

// indexGoneClause makes the answer open UNRELIABLE while the index file is
// gone from disk. The server still reads the file it opened, which nothing
// updates any more, and answered "status: ready, freshness: current" from it
// (E2E D8). Once another process writes a new index the server follows it,
// and the file is there again.
func (s *Server) indexGoneClause(r *Response) {
	if s.deps.MetaDir == "" || r.IndexRevision == 0 {
		return
	}
	_, err := os.Stat(filepath.Join(s.deps.MetaDir, "index.db"))
	if err == nil {
		s.indexFileSeen.Store(true)
	}
	if !errors.Is(err, fs.ErrNotExist) || !s.indexFileSeen.Load() {
		return
	}
	clause := "the index file was deleted from disk while this server was running, so this answer is from the copy it " +
		"still holds open, which no edit or index run updates; run `graphlume index` to build a new one"
	if r.staleClause != "" {
		clause += "; " + r.staleClause
	}
	r.staleClause = clause
}

// rebuildingClause makes the answer open UNRELIABLE while the index is being
// built again after a damaged one was set aside (store.CheckIndexFile): what
// the index holds is a part-built replacement.
func (s *Server) rebuildingClause(r *Response) {
	if s.deps.MetaDir == "" || store.ReadRebuilding(s.deps.MetaDir) == nil {
		return
	}
	clause := store.RebuildingLead + " (the index file was damaged and was set aside; a new one is being built, so this answer may be missing code that is indexed once it finishes)"
	if r.staleClause != "" {
		clause += "; " + r.staleClause
	}
	r.staleClause = clause
}
