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

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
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
	// ListAllProjects is set for a local stdio server only; see
	// mcp.Deps.ListAllProjects.
	ListAllProjects bool
	// Estate is the estate file from serve --estate. Empty falls back to
	// estate: in user config, then in .graphlume.yml; see serve_estate.go.
	Estate string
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

	dbPath := g.DBPath()
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("no index at %s — run 'graphlume init' and 'graphlume index' first", dbPath)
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
		Registry:  registry.New(db),
		Graph:     graph.New(db, graph.WithCSR()),
		Config:    cfg,
		Judgeable: bindsReferences,
		MetaDir:   filepath.Dir(dbPath),

		ListAllProjects: opts.ListAllProjects,
	}
	// Semantic search, when the user consented and the model is cached. The
	// server only reads it: no tool can enable it or fetch a model.
	deps.Semantic = g.semanticRuntime().searcher(deps.Registry)
	deps.PackSemantic = g.packSemantic(deps.Registry, false)
	deps.Dependencies = depsService(cfg, deps.Registry, opts.FillDeps)
	closers = append(closers, deps.Dependencies.Close)
	if opts.CheckEdits {
		r := newEditRefresher(g, dbPath)
		deps.Refresher = r
		closers = append(closers, r.Close)
	}
	estate, err := openServeEstate(cfg, opts.Estate)
	if err != nil {
		cleanup()
		return nil, nil, err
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
		f, err := openAuditFile(auditPath)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		w := &reopeningFile{path: auditPath, f: f, checkEvery: time.Second}
		closers = append(closers, func() { _ = w.Close() })
		deps.Audit = devmcp.NewAuditLog(w)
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

// reopeningFile appends to the file at path and follows a rename-style
// rotation: at most once per checkEvery, a write checks that path still
// names the open file, and when it does not (logrotate renamed or removed
// it) the path is opened anew. Without it the server kept writing to the
// rotated file for the rest of its life; copytruncate was the only rotation
// that worked.
type reopeningFile struct {
	mu         sync.Mutex
	path       string
	f          *os.File
	checkEvery time.Duration
	checked    time.Time
}

func (r *reopeningFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := time.Now(); now.Sub(r.checked) >= r.checkEvery {
		r.checked = now
		if !r.stillNamed() {
			if nf, err := openAuditFile(r.path); err == nil {
				_ = r.f.Close()
				r.f = nf
			}
		}
	}
	return r.f.Write(p)
}

// stillNamed reports whether path names the file being written.
func (r *reopeningFile) stillNamed() bool {
	open, err := r.f.Stat()
	if err != nil {
		return false
	}
	named, err := os.Stat(r.path) //nolint:gosec // G703: the path is the user's own flag or environment value
	return err == nil && os.SameFile(open, named)
}

func (r *reopeningFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f.Close()
}

// openAuditFile opens the audit log for appending, readable only by the user:
// it records which symbols and tasks an agent asked about, which is a map of
// what someone is working on.
func openAuditFile(path string) (*os.File, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil { //nolint:gosec // G703: the path is the user's own flag or environment value
			return nil, fmt.Errorf("create audit log directory: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: the path is the user's own flag or environment value
	if err != nil {
		return nil, fmt.Errorf("open audit log %s: %w", path, err)
	}
	return f, nil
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
