package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/hashcache"
	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// auditLogEnv names the environment variable that turns the audit log on for
// every `graphlume serve` and `graphlume tool call` on a machine, without a flag in
// each agent's configuration.
const auditLogEnv = "GRAPHLUME_AUDIT_LOG"

// agentServerOptions configures the tool server behind `serve` and `tool`.
type agentServerOptions struct {
	// Profile overrides mcp.profile from .graphlume.yml when set.
	Profile config.MCPProfile
	// AuditPath is where tool calls are recorded. Empty falls back to
	// GRAPHLUME_AUDIT_LOG; empty there too means no log.
	AuditPath string
	// CheckEdits re-indexes files changed in the working tree before every
	// tool call (editRefresher). `serve` sets it; the portal and
	// `graphlume tool` do not, the portal because it promises never to
	// cause a write.
	CheckEdits bool
	// FillDeps lets a dependency lookup that finds a package deps.db does
	// not hold queue a fill of it, which runs in the background after the
	// answer. `serve` sets it; the portal and `graphlume tool` only read
	// deps.db.
	FillDeps bool
	// AllowEdits permits write modifications to source files on disk.
	AllowEdits bool
	// AuditGate receives the audit log's readiness check when the server
	// opens it under audit.compliance; `serve` hands it to the HTTP handler.
	AuditGate *auditGate
	// ToolProfile narrows the tools to a subagent set (scout or analysis);
	// see mcp.ToolProfileNames. Empty keeps the profile's tools.
	ToolProfile string
	// ReadOnly drops the write actions (serve --read-only); it wins over
	// AllowEdits.
	ReadOnly bool
	// ListAllProjects is set for a local stdio server only; see
	// mcp.Deps.ListAllProjects.
	ListAllProjects bool
	// RootsView, when set, makes the server list the project roots its client
	// opened and take a `project` argument on every tool; see serve_roots.go.
	RootsView *rootsView
	// Estate is the estate file from serve --estate. Empty falls back to
	// estate: in user config, then in .graphlume.yml; see serve_estate.go.
	Estate string
	// EstateOptional serves without the estate tool when the estate file
	// cannot be read, instead of failing. The portal sets it: one broken
	// estate.yml must not turn every page of the project into an error, and
	// the Estate page reads the reason through upkeep. serve leaves it unset,
	// so a server started with --estate fails loudly on a bad file.
	EstateOptional bool
	// SessionMode is how `serve` reaches its clients (stdio, stateful or
	// stateless HTTP); see mcp.Deps.SessionMode. Empty for the front ends
	// that are not a protocol server.
	SessionMode devmcp.SessionMode
	// Limits overrides the tool limits; the zero value keeps the defaults.
	// Only the line a CLI command prints above its own table sets it.
	Limits devmcp.Limits
	// SharedEstate, when set, is the estate tool's estate in place of an
	// estate file: serve --all gives every repository's server the one
	// estate of all served repositories. The caller closes it.
	SharedEstate *multirepo.EstateService
	// noReopen is set on the server indexReopener opens for a replaced
	// index, which must not watch for replacements itself.
	noReopen bool
}

// openAgentServer opens the committed index read-only and builds the tool
// server over it. The returned function releases everything it opened.
//
// `graphlume serve`, the REST endpoint and `graphlume tool` all come through here, so
// the three front ends cannot be wired differently: same index handle, same
// history source, same language table, same audit log.
//
// The audit log is a flag and an environment variable and deliberately NOT a
// key in .graphlume.yml. That file is repository content, and a repository must
// not be able to switch off the record of what an agent read from it.
func openAgentServer(ctx context.Context, g *Global, opts agentServerOptions) (*devmcp.Server, func(), error) {
	cfg := g.Config()
	if opts.Profile != "" {
		if !opts.Profile.Valid() {
			return nil, nil, fmt.Errorf("--profile %q: want minimal, standard, full, compact or frontdoor", opts.Profile)
		}
		cfg.MCPProfile = opts.Profile
	}
	if opts.AllowEdits {
		cfg.AllowEdits = true
	}
	var allowTools []string
	if opts.ToolProfile != "" {
		names, ok := devmcp.ToolProfileNames(opts.ToolProfile)
		if !ok {
			return nil, nil, fmt.Errorf("--tool-profile %q: want scout or analysis", opts.ToolProfile)
		}
		// The sets name tools of several profiles; the allow-list can only
		// narrow, so start from the one that has them all.
		allowTools, cfg.MCPProfile = names, config.MCPFull
	}
	if opts.ReadOnly {
		cfg.ReadOnly, cfg.AllowEdits = true, false
	}

	dbPath := g.DBPath()
	openedInfo, statErr := os.Stat(dbPath)
	if errors.Is(statErr, os.ErrNotExist) {
		return nil, nil, errNoIndex(dbPath)
	}

	// Read-only: an agent session must never be able to mutate the index it
	// is querying.
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	closers := []func(){func() { _ = db.Close() }}
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}

	deps := devmcp.Deps{
		Registry:   registry.New(db),
		Graph:      graph.New(db, graph.WithCSR()),
		Config:     cfg,
		AllowTools: allowTools,
		Judgeable:  bindsReferences,
		MetaDir:    filepath.Dir(dbPath),

		ListAllProjects: opts.ListAllProjects,
		SessionMode:     opts.SessionMode,
		Limits:          opts.Limits,
		Roots:           opts.RootsView.depsFunc(),
		Indexer:         serveIndexer(opts, cfg.RepoRoot),
	}
	// Semantic search, when the user consented and the model is cached. The
	// server only reads it: no tool can enable it or fetch a model.
	deps.Semantic = g.semanticRuntime().searcher(deps.Registry)
	deps.PackSemantic = g.packSemantic(deps.Registry, false)
	deps.Dependencies = depsService(cfg, deps.Registry, opts.FillDeps)
	closers = append(closers, deps.Dependencies.Close)
	if opts.CheckEdits {
		r := newEditRefresher(g, dbPath)
		if useWriterLease(filepath.Dir(dbPath), cfg.Freshness.Lease()) {
			r.stopLease = r.startLease()
		}
		deps.Refresher = r
		closers = append(closers, r.Close)
		// Only when the project's Claude settings ask for it (init --claude
		// --hook=mcp): the tool is not offered to anyone else.
		if residentHookInstalled(cfg.RepoRoot) {
			hashes := hashcache.New(4096)
			deps.HookPreTool = func(ctx context.Context, in hookrouter.Input) []byte {
				return decidePreTool(ctx, g, in, hashes, cfg.RepoRoot)
			}
		}
	}
	var estate *multirepo.EstateService
	if opts.SharedEstate != nil {
		// serve --all: one estate over every served repository, which the
		// caller owns and closes.
		deps.Estate = opts.SharedEstate
	} else {
		estate, err = openServeEstate(cfg, opts.Estate)
	}
	if err != nil {
		if !opts.EstateOptional {
			cleanup()
			return nil, nil, err
		}
		g.Log().Warn("the estate file cannot be read; this project is served without the estate tool", "error", err)
		estate = nil
	}
	if estate != nil {
		deps.Estate = estate
		closers = append(closers, func() { _ = estate.Close() })
	}
	if h := openHistory(g); h.repo != nil {
		deps.History = hotspotHistory{h}
		deps.Owners = h
	}

	// The read-only reports (policy, arch, deps, vulns, sbom, tour, adr and
	// lessons) are the commands of those names, run in this process.
	deps.Reports = newReportRunner(cfg.RepoRoot)

	auditPath := opts.AuditPath
	if auditPath == "" {
		auditPath = strings.TrimSpace(os.Getenv(auditLogEnv))
	}
	if auditPath != "" && !filepath.IsAbs(auditPath) && cfg.RepoRoot != "" {
		// A relative path is the project's: a committed .mcp.json names
		// .graphlume/audit.jsonl, whatever directory the agent starts in.
		auditPath = filepath.Join(cfg.RepoRoot, auditPath)
	}
	if auditPath != "" {
		aopts := auditOptions(cfg)
		if key, err := auditChainKey(); err == nil {
			aopts.ChainKey = key
		} else {
			g.Log().Warn("audit log: the seals of rotated files will not be signed", "error", err)
		}
		if (cfg.AuditSyslog != "" || cfg.AuditOTLPEndpoint != "") && download.Offline() {
			cleanup()
			return nil, nil, errors.New("audit.syslog and audit.otlp_endpoint send audit lines over the network, which " + download.OfflineEnv + " forbids; unset one or the other")
		}
		for _, mk := range []func() (auditfile.Sink, error){
			func() (auditfile.Sink, error) {
				if cfg.AuditSyslog == "" {
					return nil, nil
				}
				return auditfile.NewSyslogSink(cfg.AuditSyslog, "graphlume")
			},
			func() (auditfile.Sink, error) {
				if cfg.AuditOTLPEndpoint == "" {
					return nil, nil
				}
				return auditfile.NewOTLPSink(cfg.AuditOTLPEndpoint, "graphlume")
			},
		} {
			sink, err := mk()
			if err != nil {
				cleanup()
				return nil, nil, fmt.Errorf("audit: %w", err)
			}
			if sink != nil {
				aopts.Sinks = append(aopts.Sinks, sink)
				closers = append(closers, func() { _ = sink.Close() })
			}
		}
		w, err := auditfile.Open(auditPath, aopts)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		if cfg.AuditCompliance && opts.AuditGate != nil {
			opts.AuditGate.set(w.Ready)
		}
		// Lines go through one writer goroutine that takes the lock once per
		// burst; closing it writes what is queued and records the drops.
		bw := auditfile.NewBatcher(w)
		closers = append(closers, func() {
			_ = bw.Close()
			if n := w.Dropped(); n > 0 {
				g.Log().Warn("audit log: lines dropped because another process held the log's lock for longer than the wait",
					"path", auditPath, "dropped", n, "wait", auditfile.DefaultLockWait)
			}
		})
		deps.Audit = devmcp.NewAuditLog(bw)
		// The argument hash is salted per user and the salt persists, so a
		// user's logs compare across restarts. Without it the log still
		// records no arguments; only the hashes stop matching across runs.
		if salt, err := loadAuditSalt(); err == nil {
			deps.Audit.SetSalt(salt)
		} else {
			g.Log().Warn("audit log: the argument hash salt could not be kept; hashes will not compare across restarts", "error", err)
		}
	}

	srv, err := devmcp.New(deps)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	if !opts.noReopen {
		ro := &indexReopener{ctx: ctx, g: g, opts: opts, dbPath: dbPath, opened: openedInfo}
		srv.AddReceivingMiddleware(ro.middleware)
		closers = append(closers, ro.close)
	}
	return srv, cleanup, nil
}

// loadAuditSalt is the user's audit salt, kept beside the user configuration
// (GRAPHLUME_CONFIG_HOME when set), never in the repository.
func loadAuditSalt() ([]byte, error) {
	p, err := config.UserConfigPath()
	if err != nil {
		return nil, err
	}
	return devmcp.LoadOrCreateAuditSalt(filepath.Dir(p))
}

// auditOptions are the audit: block of the user's config as the writer's
// limits.
func auditOptions(cfg config.Config) auditfile.Options {
	return auditfile.Options{
		MaxBytes:   int64(cfg.AuditMaxMB) << 20,
		MaxBackups: cfg.AuditMaxBackups,
		MaxAge:     time.Duration(cfg.AuditRetentionDays) * 24 * time.Hour,
		Chain:      true,
		Compliance: cfg.AuditCompliance,
	}
}

// auditGate carries the audit writer's readiness check from the place that
// opens the log to the HTTP handler, which exists later. Until the log is
// opened under audit.compliance, Ready is nil.
type auditGate struct {
	mu    sync.Mutex
	ready func() error
}

func (g *auditGate) set(f func() error) {
	g.mu.Lock()
	g.ready = f
	g.mu.Unlock()
}

// Ready is nil when no compliance log is open or the log can be written.
func (g *auditGate) Ready() error {
	g.mu.Lock()
	f := g.ready
	g.mu.Unlock()
	if f == nil {
		return nil
	}
	return f()
}

// bindsReferences reports whether the index binds cross-file references for a
// language. In the parsed tier it records definitions only, so every one of
// them has no caller by construction; see internal/parse/tiers.go.
func bindsReferences(language string) bool {
	return parse.TierFor(language) != parse.TierParsed
}

// hotspotHistory adapts the CLI's git history reader to hotspots.History.
//
// The reader already rebases commit paths from the worktree root onto the
// project root (see gitHistory), which is the translation hotspots.Commit
// requires and the reason it is a distinct type.
type hotspotHistory struct{ h *gitHistory }

func (a hotspotHistory) Commits(ctx context.Context, limit int) ([]hotspots.Commit, error) {
	cs, err := a.h.Commits(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]hotspots.Commit, 0, len(cs))
	for _, c := range cs {
		out = append(out, hotspots.Commit{
			SHA: c.SHA, When: c.When, Paths: c.Paths, ShallowBoundary: c.ShallowBoundary, Truncated: c.Truncated, Merge: c.Merge,
		})
	}
	return out, nil
}
