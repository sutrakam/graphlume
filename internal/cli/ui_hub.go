package cli

import (
	"bufio"
	stdctx "context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/answercache"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/procreg"
	"github.com/sutrakam/graphlume/internal/restapi"
	"github.com/sutrakam/graphlume/internal/safefile"
	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/internal/uihub"

	"github.com/spf13/cobra"
)

// The CLI side of the portal hub: how `ui` finds, starts and joins it, how the
// hub builds one project's API, and the projects/attach/detach commands. The
// hub itself (routing, the runtime cache, hub.json) is internal/uihub.

func hubHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home: %w", err)
	}
	return home, nil
}

func hubCatalog(home string) uihub.Catalog {
	return uihub.Catalog{Home: home, IndexPath: projectIndexPath, Cache: uihub.NewStatCache(uihub.DefaultStatCacheTTL)}
}

// findByRoot is the registered project whose root is root.
func findByRoot(ps []uihub.Project, root string) (uihub.Project, bool) {
	want := multirepo.CanonicalPath(root)
	for _, p := range ps {
		if p.Path != "" && multirepo.CanonicalPath(p.Path) == want {
			return p, true
		}
	}
	return uihub.Project{}, false
}

// hubProject is what --print-url says about this repository.
type hubProject struct {
	ID         string
	Registered bool // the registry has this root
	Indexed    bool // the root has an index
	Attached   bool // the hub serves it
}

// hubProjectFor is this repository's registry ID, or the ID registration
// would give it when the registry does not have it yet. It only reads.
func hubProjectFor(g *Global) hubProject {
	root := g.Config().RepoRoot
	out := hubProject{ID: filepath.Base(multirepo.CanonicalPath(root))}
	dbPath := g.DBPath()
	markIndexed := func() {
		if _, err := os.Stat(dbPath); err == nil {
			out.Indexed = true
		}
	}
	home, err := hubHome()
	if err != nil {
		markIndexed()
		return out
	}
	if ps, err := hubCatalog(home).Load(); err == nil {
		if p, ok := findByRoot(ps, root); ok {
			dbPath = hubCatalog(home).IndexFor(p)
			markIndexed()
			out.ID, out.Registered, out.Attached = p.ID, true, p.Attached
			return out
		}
	}
	markIndexed()
	if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
		out.ID = registrationID(reg.Projects, root)
	}
	return out
}

// registrationID is the ID multirepo.RegisterProject gives root: its base
// name, or the base name and a short hash of the canonical root when another
// registered project whose directory still exists uses that name (entries
// whose directory is gone are dropped by the registration). A test holds it
// to the registry's own answer.
func registrationID(existing []multirepo.ProjectEntry, root string) string {
	canon := multirepo.CanonicalPath(root)
	id := filepath.Base(canon)
	for _, p := range existing {
		if multirepo.CanonicalPath(p.RootPath) == canon {
			continue
		}
		if _, err := os.Stat(p.RootPath); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if p.ID == id {
			sum := sha256.Sum256([]byte(canon))
			return id + "-" + hex.EncodeToString(sum[:])[:8]
		}
	}
	return id
}

// The hub's token is written to a file in the process registry's directory,
// which only this user can read, so that a `ui` joining the hub can print a
// URL carrying it. No route of the hub returns it.

func hubTokenPath(pid int) (string, error) {
	dir, err := procreg.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, strconv.Itoa(pid)+".hub-token"), nil
}

func writeHubToken(pid int, token string) error {
	path, err := hubTokenPath(pid)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hub-token-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(token)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// readHubToken is the token of the hub with this pid, or "" when there is
// none to read.
func readHubToken(pid int) string {
	path, err := hubTokenPath(pid)
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file named by a pid in the user's own registry directory
	if err != nil || len(b) > 256 {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// hubTokenFor is the token to give the hub that answered at info.Address, or
// "" when that hub cannot be shown to be ours. The pid comes from the hub's
// unauthenticated answer, so a program squatting on the port could name a
// real hub's pid and be handed its token. The token is read only when this
// user's process registry lists that pid as a hub listening at the address
// that answered. The match is exact: localhost:7000 may reach a listener on
// ::1 that is not the hub bound to 127.0.0.1:7000, so it gets no token.
func hubTokenFor(info hubInfo) string {
	if info.PID <= 0 || info.Address == "" {
		return ""
	}
	entries, _ := procreg.List()
	for _, e := range entries {
		if e.PID == info.PID && e.Command == "ui" && e.Addr == info.Address {
			return readHubToken(info.PID)
		}
	}
	return ""
}

func removeHubToken(pid int) {
	if path, err := hubTokenPath(pid); err == nil {
		_ = os.Remove(path)
	}
}

// hubOpenURL is the address `ui --open` hands the browser for page: the
// hub's /login with a one-time code written to dir (uihub.LoginDir), which the
// hub trades for its session cookie before sending the browser on to page.
// The hub token itself never reaches the browser's arguments, where any
// process on the machine could read it. When no code can be written it is
// page, which opens without a session.
func hubOpenURL(dir, page string) string {
	u, err := url.Parse(page)
	if err != nil || u.Host == "" {
		return page
	}
	code, err := uihub.WriteLoginCode(dir)
	if err != nil {
		return page
	}
	next := u.EscapedPath()
	if next == "" {
		next = "/"
	}
	return u.Scheme + "://" + u.Host + "/login?code=" + code + "&next=" + url.QueryEscape(next)
}

// loginURL is page with the hub token in its query, the URL `ui` prints for
// copying: the hub trades the token for an HttpOnly session cookie and sends
// the browser on to page without it. Without a token it is page.
func loginURL(page, token string) string {
	if token == "" {
		return page
	}
	return page + "?hub_token=" + url.QueryEscape(token)
}

// ensureAttached checks this repository has an index, registers it when the
// registry lacks it (an index built before the registry existed), attaches it
// to the hub and returns it.
func ensureAttached(ctx stdctx.Context, g *Global, home string) (uihub.Project, error) {
	root := g.Config().RepoRoot
	cat := hubCatalog(home)
	ps, err := cat.Load()
	if err != nil {
		return uihub.Project{}, err
	}
	p, ok := findByRoot(ps, root)
	// A registered project's index is where the registry recorded it.
	dbPath := g.DBPath()
	if ok {
		dbPath = cat.IndexFor(p)
	}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return uihub.Project{}, fmt.Errorf("no index at %s — run 'graphlume init --index' first", dbPath)
	}
	if !ok {
		// The same repository, moved: offer to keep its ID and attachment
		// rather than register a second project.
		if c := rebindCandidate(ctx, home, root); c != nil {
			if stdinIsTerminal() {
				_ = offerRebind(ctx, home, root, c, os.Stdin, os.Stderr)
			} else {
				_, _ = fmt.Fprintf(os.Stderr, "This repository looks like project %s, whose directory %s is gone: 'graphlume ui relocate %s %s' keeps its ID.\n",
					c.ID, c.RootPath, uihub.ShellQuote(c.ID), uihub.ShellQuote(root))
			}
			if ps, err = cat.Load(); err != nil {
				return uihub.Project{}, err
			}
			p, ok = findByRoot(ps, root)
		}
	}
	if !ok {
		origin, rc := repoIdentity(ctx, root)
		if err := multirepo.RegisterProject(ctx, home, multirepo.ProjectEntry{
			Name:       g.Config().ProjectName,
			RootPath:   root,
			DBPath:     dbPath,
			LockPath:   filepath.Join(filepath.Dir(dbPath), "reindex.lock"),
			Mode:       "single_repo",
			Origin:     origin,
			RootCommit: rc,
		}); err != nil {
			return uihub.Project{}, fmt.Errorf("register %s: %w", root, err)
		}
		if ps, err = cat.Load(); err != nil {
			return uihub.Project{}, err
		}
		if p, ok = findByRoot(ps, root); !ok {
			return uihub.Project{}, fmt.Errorf("register %s: not in the registry after registering", root)
		}
	}
	if err := multirepo.MutateHubState(ctx, home, func(s *multirepo.HubState) error {
		s.Attach(p.ID)
		return nil
	}); err != nil {
		return uihub.Project{}, err
	}
	p.Attached = true
	return p, nil
}

// projectGlobal is a Global for another project root, as --project would make
// it. The semantic model is shared with parent when consent and restrictions
// are the same, so several open projects never load several copies of it.
func projectGlobal(parent *Global, root string) (*Global, error) {
	return projectGlobalDB(parent, root, "")
}

// projectGlobalDB is projectGlobal reading the index at dbPath (the registry's
// recorded DBPath) when that is not the default location; "" means default.
func projectGlobalDB(parent *Global, root, dbPath string) (*Global, error) {
	if multirepo.CanonicalPath(root) == multirepo.CanonicalPath(parent.cfg.RepoRoot) &&
		(dbPath == "" || dbPath == parent.DBPath()) {
		return parent, nil
	}
	if dbPath == projectIndexPath(root) {
		dbPath = ""
	}
	pg := &Global{
		dbOverride: dbPath,
		JSON:       parent.JSON, Verbose: parent.Verbose, Quiet: parent.Quiet, Project: root,
		log: parent.log, osPolicy: parent.osPolicy, watchWorkers: parent.watchWorkers,
	}
	cfg, err := config.LoadWith(root, config.LoadOptions{OSPolicy: pg.loadOSPolicy()})
	if err != nil {
		return nil, fmt.Errorf("read the configuration of %s: %w", root, err)
	}
	for _, w := range cfg.Warnings {
		pg.Log().Warn(w, "project", root)
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(root)
	}
	pg.cfg = cfg
	if reflect.DeepEqual(cfg.Semantic, parent.cfg.Semantic) && reflect.DeepEqual(cfg.Restrictions, parent.cfg.Restrictions) {
		sem := parent.semanticRuntime()
		pg.semOnce.Do(func() { pg.sem = sem })
	}
	return pg, nil
}

// portalRuntime is the hub's builder: the API a single-project portal served,
// for one project, read-only, with the full tool profile (a page pays nothing
// for a tool it does not call, and Health needs the full-profile tools).
func portalRuntime(parent *Global) uihub.Builder {
	return func(ctx stdctx.Context, p uihub.Project) (http.Handler, func(), error) {
		pg, err := projectGlobalDB(parent, p.Path, p.DBPath)
		if err != nil {
			return nil, nil, err
		}
		srv, closeServer, err := openAgentServer(ctx, pg, agentServerOptions{Profile: config.MCPFull, EstateOptional: true, NoAudit: true, ReadOnly: true})
		if err != nil {
			if store.IsCorrupt(err) {
				// The hub names the fix for this one (index_corrupt).
				return nil, nil, &uihub.IndexCorruptError{Err: err}
			}
			return nil, nil, err
		}
		inv, err := srv.NewInvoker(ctx, "portal")
		if err != nil {
			closeServer()
			return nil, nil, err
		}
		api := restapi.Handler(inv, restapi.Info{
			Project:  pg.Config().ProjectName,
			Version:  Version,
			Profile:  string(config.MCPFull),
			Log:      pg.Log(),
			Savings:  newSavingsSource(pg.Config().RepoRoot).report,
			Commands: sync.OnceValue(func() any { return buildCommandGuide(NewRoot()) }),
			Report:   newPortalReports(pg.Config().RepoRoot).report,
		})
		// The answer cache Studio uses: on a large index overview, coverage
		// and blindspots each take seconds, and every page asks for them.
		life, stop := stdctx.WithCancel(stdctx.WithoutCancel(ctx))
		cached := answercache.Cached(life, api, portalRevision(pg.DBPath(), pg.Config().RepoRoot), func(c stdctx.Context) {
			srv.PrewarmIndex(c)
		}, portalOpening)
		h := cached
		if hubStudio != nil {
			h = hubStudio(cached, Version)
		}
		return h, func() {
			// The warm-up and the answers computed in the background read
			// the index: they end before the server they call closes, so
			// nothing opens the index again after the runtime is closed.
			stop()
			answercache.Wait(cached)
			_ = inv.Close()
			closeServer()
		}, nil
	}
}

// hubStudio, when a file of the build sets it (in an init function), adds
// Studio to a hub project's runtime. A build that leaves that file out serves
// the API alone, as optionalCommands does for commands.
var hubStudio func(api http.Handler, version string) http.Handler

// portalOpening is what the portal's pages ask when they open (see
// internal/portal/assets/app.js), slowest first: the hub asks them in the
// background when a project is first opened, so the page does not wait.
var portalOpening = [][2]string{
	{"overview", `{}`}, {"coverage", `{}`}, {"blindspots", `{}`}, {"events", `{}`},
	{"endpoints", `{}`}, {"tables", `{}`}, {"policy", `{}`}, {"arch", `{}`}, {"deps", `{}`},
	{"tour", `{"depth":2,"limit":6,"width":4}`},
}

func newHubToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("make the hub token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ---------------------------------------------------------------- finding the hub

type hubInfo struct {
	Name        string `json:"name"`
	Hub         bool   `json:"hub"`
	Version     string `json:"version"`
	PID         int    `json:"pid"`
	Address     string `json:"address"`
	HomeProject string `json:"home_project"`
	// Owner is a hash of the uid the hub runs as. A hub that names another
	// owner is not joined; one that names none is an older build, and is.
	Owner string `json:"owner"`
}

type probeResult int

const (
	probeFree       probeResult = iota // nothing listens there
	probeIsHub                         // a GraphLume hub answers
	probeForeign                       // something else holds the port
	probeOtherOwner                    // a GraphLume hub of another user answers
)

var hubClient = &http.Client{
	Timeout:       2 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// probeHub asks addr whether it is a GraphLume hub. When nothing answers, it
// tries to bind addr: a port that binds is free, one that does not is held by
// something that does not speak HTTP.
func probeHub(addr string) (hubInfo, probeResult) {
	res, err := hubClient.Get("http://" + addr + "/api/v1/hub")
	if err == nil {
		defer func() { _ = res.Body.Close() }()
		var info hubInfo
		if res.StatusCode == http.StatusOK &&
			json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&info) == nil &&
			info.Name == "GraphLume" && info.Hub {
			// The answer is unauthenticated: anything on the port can write
			// it. The URL printed, and the token appended to it, go to the
			// address that was asked, never to one the answer names.
			info.Address = addr
			if info.Owner != "" && info.Owner != uihub.OwnerID() {
				return info, probeOtherOwner
			}
			return info, probeIsHub
		}
		return hubInfo{}, probeForeign
	}
	ln, lerr := net.Listen("tcp", addr)
	if lerr != nil {
		return hubInfo{}, probeForeign
	}
	_ = ln.Close()
	return hubInfo{}, probeFree
}

// hubPortAfterOtherOwner is the port a `ui` starts its own hub on when the
// requested one is held by another user's hub: any free port.
func hubPortAfterOtherOwner(uiOptions) int { return 0 }

// findHub finds the hub `ui` should join. With a port, it is whatever answers
// there. With port 0 (any port), it is the newest recorded portal that
// answers as a hub.
func findHub(host string, port int) (hubInfo, probeResult, string) {
	if port != 0 {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		info, res := probeHub(addr)
		return info, res, addr
	}
	entries, _ := procreg.List()
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Command != "ui" || e.Addr == "" {
			continue
		}
		if info, res := probeHub(e.Addr); res == probeIsHub {
			return info, res, e.Addr
		}
	}
	return hubInfo{}, probeFree, ""
}

// hubLogBackups is how many earlier hub logs are kept beside hub.log.
const hubLogBackups = 3

// openHubLog opens a fresh hub.log for the hub about to start. The previous
// run's log (the output that says why that hub died) is kept as hub.log.1,
// older ones shifting to .2 and .3, instead of being truncated away.
func openHubLog(path string) (*os.File, error) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 { //nolint:gosec // G703: the hub's own log path under the user's state directory
		_ = os.Remove(fmt.Sprintf("%s.%d", path, hubLogBackups)) //nolint:gosec // G703: as above
		for i := hubLogBackups - 1; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1)) //nolint:gosec // G703: as above
		}
		_ = os.Rename(path, path+".1") //nolint:gosec // G703: as above
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: GraphLume's own log under the user's home
}

// spawnHub starts `ui --foreground` detached, its output in
// ~/.graphlume/hub.log, and waits for it to answer.
func spawnHub(g *Global, home string, opts uiOptions) (hubInfo, error) {
	exe, err := os.Executable()
	if err != nil {
		return hubInfo{}, fmt.Errorf("locate executable: %w", err)
	}
	args := []string{"ui", "--foreground", "--port", strconv.Itoa(opts.Port), "--host", opts.Host}
	if root := g.Config().RepoRoot; root != "" {
		args = append(args, "--project", root)
	}
	logPath := filepath.Join(home, multirepo.GlobalRegistryDir, "hub.log")
	c := exec.Command(exe, args...) //nolint:gosec // G204: this binary, with arguments built here
	if err := safefile.MkdirPrivate(filepath.Dir(logPath)); err == nil {
		if logf, err := openHubLog(logPath); err == nil {
			defer func() { _ = logf.Close() }()
			c.Stdout, c.Stderr = logf, logf
		}
	}
	started := time.Now().Add(-time.Second).Unix()
	if err := startDetached(c); err != nil {
		return hubInfo{}, fmt.Errorf("start the portal hub: %w", err)
	}

	deadline := time.Now().Add(hubStartWait)
	for time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
		if opts.Port != 0 {
			// Any hub: a `ui` started at the same moment in another terminal
			// may have won the port, and joining it is the right outcome.
			if info, res := probeHub(net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port))); res == probeIsHub {
				return info, nil
			}
			continue
		}
		entries, _ := procreg.List()
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			if e.Command != "ui" || e.Addr == "" || e.Started < started {
				continue
			}
			if info, res := probeHub(e.Addr); res == probeIsHub {
				return info, nil
			}
		}
	}
	return hubInfo{}, fmt.Errorf("the portal hub did not answer within %s; its output is in %s", hubStartWait, logPath)
}

// runningHubURL is the project's URL on a running hub, or "" when none
// answers. The configured port is tried first; then every hub procreg
// recorded, newest first, because `ui --port N` and a hub that lost the
// default port both serve elsewhere.
func runningHubURL(id string) string {
	if port, err := uiPort(defaultUIPort, false); err == nil {
		if info, res, _ := findHub(defaultUIHost, port); res == probeIsHub {
			return projectURL(info.Address, id)
		}
	}
	if info, res, _ := findHub(defaultUIHost, 0); res == probeIsHub {
		return projectURL(info.Address, id)
	}
	return ""
}

// ---------------------------------------------------------------- projects, attach, detach

func newUIProjectsCmd(g *Global) *cobra.Command {
	var attachedOnly, availableOnly bool
	cmd := &cobra.Command{
		Use:   "projects",
		Short: "List the indexes the portal hub can serve, and which are attached",
		Long: `Lists every repository in the GraphLume registry (~/.graphlume/registry.json)
with its ID, whether the portal hub serves it (attached) or could (available),
and whether it has an index. 'graphlume ui attach <id>' adds one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := hubHome()
			if err != nil {
				return err
			}
			ps, err := hubCatalog(home).Load()
			if err != nil {
				return err
			}
			shown := ps[:0:0]
			for _, p := range ps {
				if (attachedOnly && !p.Attached) || (availableOnly && p.Attached) {
					continue
				}
				shown = append(shown, p)
			}
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, map[string]any{"projects": shown})
			}
			return printProjects(out, home, shown)
		},
	}
	cmd.Flags().BoolVar(&attachedOnly, "attached", false, "only the projects the hub serves")
	cmd.Flags().BoolVar(&availableOnly, "available", false, "only the projects the hub does not serve yet")
	return cmd
}

func printProjects(out io.Writer, home string, ps []uihub.Project) error {
	if len(ps) == 0 {
		_, _ = fmt.Fprintln(out, "No projects. Run 'graphlume init --index' in a repository to add one.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "  ID\tNAME\tHUB\tSTATUS\tLAST INDEXED\tLANGS\tPATH")
	var fixes []string
	for _, p := range ps {
		hub := "available"
		if p.Attached {
			hub = "attached"
		}
		langs := strings.Join(p.Languages, ", ")
		if langs == "" {
			langs = "—"
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			p.ID, p.Name, hub, p.Status, humanAge(p.LastIndexedAt), langs, homeRelative(home, p.Path))
		switch p.Status {
		case uihub.StatusNotIndexed:
			fixes = append(fixes, fmt.Sprintf("%s: run 'graphlume index' in %s", p.ID, uihub.ShellQuote(homeRelative(home, p.Path))))
		case uihub.StatusPathMissing:
			if p.Attached {
				fixes = append(fixes, fmt.Sprintf("%s: its directory is gone; 'graphlume ui detach %s'", p.ID, uihub.ShellQuote(p.ID)))
			}
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, f := range fixes {
		_, _ = fmt.Fprintln(out, "  "+f)
	}
	_, _ = fmt.Fprintln(out, "\n  Attach: graphlume ui attach <id>   Detach: graphlume ui detach <id>")
	return nil
}

func newUIAttachCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "attach [id|path|name]",
		Short: "Add a registered index to the portal hub",
		Long: `Adds a repository to the portal hub, by its ID (see 'graphlume ui projects'),
its path, or its name. A name two repositories share is refused: use the ID.
With no argument at a terminal, offers the available indexes to pick from.

Only an indexed repository can be attached; registering a new one is
'graphlume init' in it. A running hub shows the change within seconds.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := hubHome()
			if err != nil {
				return err
			}
			ps, err := hubCatalog(home).Load()
			if err != nil {
				return err
			}
			var p uihub.Project
			if len(args) == 1 {
				if p, err = uihub.Resolve(ps, args[0]); err != nil {
					return err
				}
			} else if p, err = pickAvailable(cmd, home, ps); err != nil {
				return err
			}
			if p.Status != uihub.StatusIndexed {
				return fmt.Errorf("%s is %s; run 'graphlume init --index' in %s first", p.ID, p.Status, p.Path)
			}
			if err := multirepo.MutateHubState(cmd.Context(), home, func(s *multirepo.HubState) error {
				s.Attach(p.ID)
				return nil
			}); err != nil {
				return err
			}
			hubURL := runningHubURL(p.ID)
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"project": p.ID, "attached": true, "url": hubURL})
			}
			u := NewUI(cmd.OutOrStdout())
			u.Success("Attached %s (%s).", p.ID, p.Path)
			if hubURL != "" {
				u.Info("Open: %s", hubURL)
			} else {
				u.Info("No hub is running. Start it: graphlume ui")
			}
			return nil
		},
	}
}

// pickAvailable offers the attachable projects at a terminal. Without one it
// lists them and fails, so a script never waits for input that cannot come.
func pickAvailable(cmd *cobra.Command, home string, ps []uihub.Project) (uihub.Project, error) {
	var avail []uihub.Project
	for _, p := range ps {
		if !p.Attached && p.Status == uihub.StatusIndexed {
			avail = append(avail, p)
		}
	}
	if len(avail) == 0 {
		return uihub.Project{}, errors.New("every indexed project is already attached ('graphlume ui projects' lists them)")
	}
	out := cmd.OutOrStdout()
	if !stdinIsTerminal() {
		_ = printProjects(out, home, avail)
		return uihub.Project{}, errors.New("name a project: graphlume ui attach <id>")
	}
	for i, p := range avail {
		_, _ = fmt.Fprintf(out, "  %d) %s  %s\n", i+1, p.ID, homeRelative(home, p.Path))
	}
	_, _ = fmt.Fprint(out, "Attach which? ")
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(avail) {
		return uihub.Project{}, fmt.Errorf("no choice %q: want 1 to %d", strings.TrimSpace(line), len(avail))
	}
	return avail[n-1], nil
}

func newUIDetachCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "detach <id|path|name>",
		Short: "Remove an index from the portal hub (its index is untouched)",
		Long: `Removes a repository from the portal hub. Its index, and its entry in the
registry, are not touched: 'graphlume ui attach' adds it back. A running hub
closes its index within seconds.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := hubHome()
			if err != nil {
				return err
			}
			ps, err := hubCatalog(home).Load()
			if err != nil {
				return err
			}
			var attached []uihub.Project
			for _, p := range ps {
				if p.Attached {
					attached = append(attached, p)
				}
			}
			p, err := uihub.Resolve(attached, args[0])
			if err != nil {
				var re *uihub.ResolveError
				if errors.As(err, &re) && !re.Ambiguous {
					if _, aerr := uihub.Resolve(ps, args[0]); aerr == nil {
						return fmt.Errorf("%s is not attached", args[0])
					}
				}
				return err
			}
			if err := multirepo.MutateHubState(cmd.Context(), home, func(s *multirepo.HubState) error {
				s.Detach(p.ID)
				return nil
			}); err != nil {
				return err
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"project": p.ID, "attached": false})
			}
			NewUI(cmd.OutOrStdout()).Success("Detached %s; its index is untouched.", p.ID)
			return nil
		},
	}
}

// humanAge is an RFC 3339 time as "3h ago"; "—" when unknown.
func humanAge(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// homeRelative shortens a path under home to ~/….
func homeRelative(home, p string) string {
	if p == "" {
		return "—"
	}
	if rel, err := filepath.Rel(home, p); err == nil && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, "..") {
		return "~/" + rel
	}
	return p
}

// portalRevision is what the portal's answer cache is keyed by: the size and
// modification time of the index file and its write-ahead log (any write to
// the index, by any process, moves one of them), the project configuration
// file (rules and settings some reports read), and the commit at HEAD (the
// history hotspots, owners and busfactor read). A stat and a ref read; cheap
// enough to read on every call. An empty string means unknown: answer without
// the cache.
func portalRevision(dbPath, repoRoot string) func(stdctx.Context) string {
	repo, err := acquiregit.Open(repoRoot)
	if err != nil {
		repo = nil
	}
	files := []string{dbPath, dbPath + "-wal", filepath.Join(repoRoot, config.RepoConfigName)}
	return func(ctx stdctx.Context) string {
		var b strings.Builder
		for _, f := range files {
			if fi, err := os.Stat(f); err == nil {
				fmt.Fprintf(&b, "%d.%d;", fi.Size(), fi.ModTime().UnixNano())
			} else {
				b.WriteString("-;")
			}
		}
		if repo != nil {
			head, err := repo.HeadSHA(ctx)
			if err != nil {
				return ""
			}
			b.WriteString(head)
		}
		return b.String()
	}
}

// hubRevisions reads the freshness poll's token for hub projects: the same
// one that keys a project's answer cache (portalRevision), read without
// opening its runtime. A reader holds the repository open, so one is kept per
// project ID: a relocated project's reader is replaced, and a detached one's
// dropped (Forget), so readers never pile up for paths the hub no longer
// serves.
type hubRevisions struct {
	cat     uihub.Catalog
	mu      sync.Mutex
	readers map[string]hubRevisionReader
}

type hubRevisionReader struct {
	path string
	read func(stdctx.Context) string
}

func newHubRevisions(cat uihub.Catalog) *hubRevisions {
	return &hubRevisions{cat: cat, readers: map[string]hubRevisionReader{}}
}

// Read is p's revision token.
func (h *hubRevisions) Read(ctx stdctx.Context, p uihub.Project) string {
	h.mu.Lock()
	rd, ok := h.readers[p.ID]
	if !ok || rd.path != p.Path {
		rd = hubRevisionReader{path: p.Path, read: portalRevision(h.cat.IndexFor(p), p.Path)}
		h.readers[p.ID] = rd
	}
	h.mu.Unlock()
	return rd.read(ctx)
}

// Forget drops id's reader: the hub calls it when id is detached.
func (h *hubRevisions) Forget(id string) {
	h.mu.Lock()
	delete(h.readers, id)
	h.mu.Unlock()
}

func (h *hubRevisions) len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.readers)
}
