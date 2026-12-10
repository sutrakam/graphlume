package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Serving many repositories from one server: `serve --http --all`, or
// `serve --http --repos FILE`.
//
// Each served repository has the routes a one-project server has, under its
// id: /r/<id>/mcp and /r/<id>/api/v1. /repos lists the ids the caller may
// see. A repository's tool server is opened on its first request and kept in
// a multirepo.Pool, which closes the least recently used ones once their
// estimated size passes its budget and caps the calls one repository may
// hold at once, so a server of many repositories holds only the ones in use.
//
// Every tool takes `project`: a call on one repository's endpoint that names
// another is answered by that repository's tools (mcp.RouteRepos). The estate
// tool answers across every served repository, each a member named by its id.
//
// An id the caller may not see is answered exactly as one that does not
// exist, a 404, so the set of repositories cannot be probed.

const (
	// reposPath lists the served repositories.
	reposPath = "/repos"
	// repoPrefix starts every route of one served repository.
	repoPrefix = "/r/"
)

// servedRepo is one repository a server of many answers for.
type servedRepo struct {
	ID     string // the registry id; the route segment and the `project` value
	Root   string
	DBPath string
}

// repoRuntime is one served repository's open tool server, as the pool holds
// it.
type repoRuntime struct {
	mcp http.Handler
	api http.Handler
	inv *devmcp.Invoker
}

// repoServer serves the repositories of `serve --all`.
type repoServer struct {
	ctx       context.Context
	g         *Global
	opts      agentServerOptions
	stateless bool
	logger    *slog.Logger

	repos  []servedRepo // sorted by ID
	byID   map[string]servedRepo
	pool   *multirepo.Pool
	estate *multirepo.EstateService
}

// newRepoServer prepares repos for serving; nothing is opened until asked.
// ctx bounds every tool server it opens.
func newRepoServer(ctx context.Context, g *Global, opts agentServerOptions, repos []servedRepo, poolCfg multirepo.RuntimePoolConfig, stateless bool) (*repoServer, error) {
	if len(repos) == 0 {
		return nil, errors.New("no repositories to serve: register one with 'graphlume init' in it, or list them with --repos")
	}
	s := &repoServer{
		ctx: ctx, g: g, opts: opts, stateless: stateless, logger: g.Log(),
		byID: make(map[string]servedRepo, len(repos)),
	}
	members := make([]multirepo.EstateMember, 0, len(repos))
	for _, r := range repos {
		if err := checkServedID(r.ID); err != nil {
			return nil, err
		}
		if _, dup := s.byID[r.ID]; dup {
			return nil, fmt.Errorf("two repositories have the id %q", r.ID)
		}
		s.byID[r.ID] = r
		s.repos = append(s.repos, r)
		members = append(members, multirepo.EstateMember{Name: r.ID, Index: r.DBPath})
	}
	sort.Slice(s.repos, func(i, j int) bool { return s.repos[i].ID < s.repos[j].ID })
	members, err := normalizeMembers(members)
	if err != nil {
		return nil, err
	}
	s.estate = multirepo.NewEstateService(members, memberStoreOpener, Version)
	s.pool = multirepo.NewPool(poolCfg, s.build)
	return s, nil
}

// checkServedID keeps an id usable as one path segment.
func checkServedID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\?#%") {
		return fmt.Errorf("repository id %q cannot be served: it must be one URL path segment", id)
	}
	return nil
}

// Close closes every open tool server and the estate.
func (s *repoServer) Close() {
	s.pool.Close()
	_ = s.estate.Close()
}

// visibleIDs are the ids the caller may see, sorted. The one bearer token of
// this server sees every served repository.
func (s *repoServer) visibleIDs(context.Context) []string {
	ids := make([]string, len(s.repos))
	for i, r := range s.repos {
		ids[i] = r.ID
	}
	return ids
}

func (s *repoServer) canSee(ctx context.Context, id string) bool {
	if _, ok := s.byID[id]; !ok {
		return false
	}
	return slices.Contains(s.visibleIDs(ctx), id)
}

// rootInfos is what the estate tool's 'roots' lists for the server of self:
// each repository by id and endpoint, never by its path on this machine.
func (s *repoServer) rootInfos(self string) []devmcp.RootInfo {
	var out []devmcp.RootInfo
	for _, id := range s.visibleIDs(s.ctx) {
		_, err := os.Stat(s.byID[id].DBPath)
		out = append(out, devmcp.RootInfo{Path: repoPrefix + id + mcpPath, Name: id, Indexed: err == nil, Current: id == self})
	}
	return out
}

// build opens one repository's tool server, for the pool.
func (s *repoServer) build(_ context.Context, id string) (*multirepo.Runtime, error) {
	repo, ok := s.byID[id]
	if !ok {
		return nil, fmt.Errorf("repository %q is not served", id)
	}
	cfg, err := config.Load(repo.Root)
	if err != nil {
		return nil, err
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = id
	}
	g := s.g.cloneForBackground(0, false)
	g.background = false
	g.Project, g.cfg, g.dbOverride = repo.Root, cfg, repo.DBPath

	opts := s.opts
	view := &rootsView{}
	view.set(func() []devmcp.RootInfo { return s.rootInfos(id) })
	opts.RootsView, opts.SharedEstate = view, s.estate
	// The server's own context, not the request's: the tool server outlives
	// the request that opened it.
	// Taken before the open, so a swap during it is noticed at the next call.
	gen := store.CurrentGeneration(repo.DBPath)
	srv, stop, err := openAgentServer(s.ctx, g, opts)
	if err != nil {
		return nil, err
	}
	srv.RouteRepos(devmcp.RepoRouter{Self: id, Visible: s.visibleIDs, Call: s.call})
	inv, err := srv.NewInvoker(s.ctx, "rest")
	if err != nil {
		stop()
		return nil, err
	}
	profile := cfg.MCPProfile
	if opts.Profile != "" {
		profile = opts.Profile
	}
	rt := &repoRuntime{
		inv: inv,
		api: restapi.Handler(inv, restapi.Info{Project: id, Version: Version, Profile: string(profile), Log: s.logger}),
		mcp: sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv.SDK() }, &sdk.StreamableHTTPOptions{
			Logger:                       s.logger,
			Stateless:                    s.stateless,
			SessionTimeout:               30 * time.Minute,
			PropagateRequestCancellation: true,
			// newHTTPHandler checked Host and Origin before this runs.
			DisableLocalhostProtection: true,
		}),
	}
	return &multirepo.Runtime{
		Value: rt,
		Bytes: multirepo.EstimateIndexBytes(repo.DBPath),
		// A new index swapped in (store.SwapStaging) makes this runtime a
		// past generation: calls holding it finish on it, later ones get a
		// runtime over the new file.
		Stale: gen.Replaced,
		Close: func() {
			_ = inv.Close()
			stop()
		},
	}, nil
}

// call answers a tool call routed by `project` with repository id's tools.
// It holds id's runtime without taking one of id's call slots: the call
// already holds a slot of the repository it came in on, and waiting for a
// second one while holding the first lets calls routed both ways between
// two busy repositories wait on each other.
func (s *repoServer) call(ctx context.Context, id, tool string, args json.RawMessage) (devmcp.CallResult, error) {
	rt, release, err := s.pool.Hold(ctx, id)
	if err != nil {
		return devmcp.CallResult{}, err
	}
	defer release()
	return rt.Value.(*repoRuntime).inv.Call(ctx, tool, args)
}

// ServeHTTP answers /repos and /r/<id>/...; newHTTPHandler has already
// checked the Host, the Origin and the token.
func (s *repoServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == reposPath {
		s.serveList(w, r)
		return
	}
	id, sub, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, repoPrefix), "/")
	sub = "/" + sub
	isMCP := sub == mcpPath
	isAPI := sub == restapi.BasePath || strings.HasPrefix(sub, restapi.BasePath+"/")
	if !s.canSee(r.Context(), id) || (!isMCP && !isAPI) {
		http.NotFound(w, r)
		return
	}
	// Only tool work takes one of the repository's call slots. A protocol
	// session keeps a stream open for as long as it lasts, so a slot held by
	// every request would let a few connected clients use up the
	// repository's slots; those requests only hold the runtime, which also
	// keeps it from being closed while the stream is open.
	acquire := s.pool.Hold
	if isAPI {
		acquire = s.pool.Acquire
	} else if r.Method == http.MethodPost {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, restapi.MaxBodyBytes))
		if err != nil {
			http.Error(w, "request body too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if callsTool(body) {
			acquire = s.pool.Acquire
		}
	}
	rt, release, err := acquire(r.Context(), id)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.logger.Warn("a served repository could not be opened", "repo", id, "error", err)
		http.Error(w, "repository "+id+" cannot be opened; see the server's log", http.StatusServiceUnavailable)
		return
	}
	defer release()
	run := rt.Value.(*repoRuntime)
	next := run.api
	if isMCP {
		next = run.mcp
	}
	http.StripPrefix(repoPrefix+id, next).ServeHTTP(w, r)
}

// callsTool reports whether a protocol message body (one message or a batch)
// calls a tool.
func callsTool(body []byte) bool {
	type message struct {
		Method string `json:"method"`
	}
	var batch []message
	if err := json.Unmarshal(body, &batch); err != nil {
		var one message
		if json.Unmarshal(body, &one) != nil {
			return false
		}
		batch = []message{one}
	}
	return slices.ContainsFunc(batch, func(m message) bool { return m.Method == "tools/call" })
}

// servedRepoInfo is one entry of /repos.
type servedRepoInfo struct {
	ID      string `json:"id"`
	MCP     string `json:"mcp"`
	API     string `json:"api"`
	Indexed bool   `json:"indexed"`
}

func (s *repoServer) serveList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list := []servedRepoInfo{}
	for _, id := range s.visibleIDs(r.Context()) {
		_, err := os.Stat(s.byID[id].DBPath)
		list = append(list, servedRepoInfo{
			ID: id, MCP: repoPrefix + id + mcpPath, API: repoPrefix + id + restapi.BasePath, Indexed: err == nil,
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"repos": list})
}

// registryRepos are the repositories of the global registry.
func registryRepos(home string) ([]servedRepo, error) {
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return nil, err
	}
	out := make([]servedRepo, 0, len(reg.Projects))
	for _, p := range reg.Projects {
		out = append(out, servedRepoOf(p))
	}
	return out, nil
}

func servedRepoOf(p multirepo.ProjectEntry) servedRepo {
	db := p.DBPath
	if db == "" {
		db = projectIndexPath(p.RootPath)
	}
	return servedRepo{ID: p.ID, Root: p.RootPath, DBPath: db}
}

// reposFromFile reads --repos: one repository per line, a registry id or a
// repository root (relative to the file). Blank lines and lines starting
// with # are skipped. A root the registry does not know is served under its
// folder name.
func reposFromFile(home, path string) ([]servedRepo, error) {
	f, err := os.Open(path) //nolint:gosec // the operator's own --repos file
	if err != nil {
		return nil, fmt.Errorf("--repos: %w", err)
	}
	defer func() { _ = f.Close() }()
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil {
		return nil, err
	}
	var out []servedRepo
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if p, ok := multirepo.FindProjectByID(reg, line); ok {
			out = append(out, servedRepoOf(*p))
			continue
		}
		root := line
		if !filepath.IsAbs(root) {
			root = filepath.Join(filepath.Dir(path), root)
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("--repos %s:%d: %q is neither a registered id nor a directory", path, n, line)
		}
		if p, ok := multirepo.FindProjectByPath(reg, root); ok {
			out = append(out, servedRepoOf(*p))
			continue
		}
		abs, _ := filepath.Abs(root)
		out = append(out, servedRepo{ID: filepath.Base(abs), Root: abs, DBPath: projectIndexPath(abs)})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("--repos: %w", err)
	}
	return out, nil
}

// serveAll is `serve --http --all` and `serve --http --repos FILE`.
func serveAll(ctx context.Context, g *Global, opts agentServerOptions, httpOpts httpServeOptions, reposFile string, reuseToken, syncRepos bool, out io.Writer) error {
	if err := checkListenAddr(httpOpts.Addr, httpOpts.AllowRemote); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var repos []servedRepo
	if reposFile != "" {
		repos, err = reposFromFile(home, reposFile)
	} else {
		repos, err = registryRepos(home)
	}
	if err != nil {
		return err
	}
	rs, err := newRepoServer(ctx, g, opts, repos, multirepo.DefaultRuntimePoolConfig(), httpOpts.Stateless)
	if err != nil {
		return err
	}
	defer rs.Close()

	dir := filepath.Join(home, multirepo.GlobalRegistryDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tokenPath := filepath.Join(dir, "serve-all-token")
	token, generated, reused, err := resolveTokenOrReuse(tokenPath, reuseToken)
	if err != nil {
		return err
	}
	tokenFrom := "from " + mcpTokenEnv
	if reused {
		tokenFrom = "reused from " + tokenPath
	} else if generated {
		if err := writeTokenFile(tokenPath, token); err != nil {
			return err
		}
		tokenFrom = "new for this run, in " + tokenPath + " (set " + mcpTokenEnv + " to keep one)"
	}
	httpOpts.Token, httpOpts.Repos = token, rs
	if syncRepos {
		interval := g.Config().SyncIntervalDuration()
		if interval == 0 && os.Getenv(syncSecretEnv) == "" {
			return errors.New("--sync with sync.interval 0 syncs only on a push, and no push webhook runs without " + syncSecretEnv)
		}
		hook, err := rs.startSync(ctx, interval)
		if err != nil {
			return err
		}
		httpOpts.SyncHook = hook
		every := "only on a push"
		if interval > 0 {
			every = "every " + interval.String() + " and on a push"
		}
		if hook == nil {
			every = "every " + interval.String() + "; no push webhook (set " + syncSecretEnv + " to receive pushes)"
		}
		_, _ = fmt.Fprintf(out, "Sync: %s\n", every)
	}
	g.Log().Info("serving MCP over HTTP for several repositories", "repositories", len(repos))
	return serveHTTP(ctx, nil, nil, httpOpts, g.Log(), out, tokenFrom)
}

// checkServeAllFlags refuses what a server of several repositories does not
// do.
func checkServeAllFlags(httpAddr string, all bool, reposFile, tokensFile, estateFile string, pathTokenRemote, watch, listTools bool) error {
	switch {
	case all && reposFile != "":
		return errors.New("--all and --repos both choose the repositories; give one")
	case httpAddr == "":
		return errors.New("--all and --repos apply only with --http")
	case tokensFile != "":
		return errors.New("--tokens-file cannot be used with --all or --repos: its tokens are scoped by tool, not by repository, so each would reach every repository")
	case estateFile != "":
		return errors.New("--estate cannot be used with --all or --repos: the estate is the served repositories")
	case pathTokenRemote:
		return errors.New("--allow-path-token-remote cannot be used with --all or --repos: the token is read from the Authorization header only")
	case watch:
		return errors.New("--watch cannot be used with --all or --repos; run 'graphlume watch --all' beside the server")
	case listTools:
		return errors.New("--list-tools describes one project; run it without --all or --repos")
	}
	return nil
}
