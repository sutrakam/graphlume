package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sutrakam/graphlume/internal/enrich"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/procreg"
	"github.com/sutrakam/graphlume/internal/uihub"

	"github.com/spf13/cobra"
)

// `graphlume ui` — the local portal.
//
// # One hub for every index
//
// The portal is a hub: one background process, on one port, that serves every
// attached index under /p/<id>/. `graphlume ui` in any indexed repository, in
// any terminal, attaches that repository and joins the hub (starting it when
// none runs), then returns to the shell. A second terminal therefore gets a
// URL, not "port in use". See internal/uihub for the runtime cache that keeps
// at most a handful of indexes open.
//
// # Why it binds to loopback and says so
//
// This server renders the entire structure of a codebase: every symbol, every
// file path, every architectural boundary. Defaulting to 0.0.0.0 would publish
// that to every host on the network the moment someone ran it on a shared
// machine or inside a container with a mapped port, and the reader would have no
// signal that it had happened. So the default is 127.0.0.1, the bound address is
// printed on every start, and choosing anything else requires typing it — at
// which point the command says plainly what has been given up.
//
// The portal has no login, so it is served on loopback ONLY: --host accepts a
// loopback address and nothing else. The server-side guard (internal/portal) is
// the second half of the same decision: it refuses requests whose Host header
// is not a loopback name, which is what stops a public web page from using a
// reader's own browser to fetch this API off their laptop.

const (
	// defaultUIPort is a fixed default so the URL is memorable across restarts
	// and a bookmark keeps working. --port 0 asks the OS for a free one.
	defaultUIPort = 7777

	// defaultUIHost is loopback. See the comment above.
	defaultUIHost = "127.0.0.1"

	// uiShutdownGrace bounds how long a Ctrl-C waits for in-flight reads.
	uiShutdownGrace = 3 * time.Second

	// hubRefreshEvery is how often the hub re-checks hub.json, so a detach
	// from another terminal closes that project's index promptly.
	hubRefreshEvery = 2 * time.Second
)

// hubStartWait bounds how long `ui` waits for a hub it started to answer. A
// variable only so a test can shorten it.
var hubStartWait = 5 * time.Second

func newUICmd(g *Global) *cobra.Command {
	var (
		port        int
		host        string
		printOnly   bool
		openBrowser bool
		background  bool
		foreground  bool
	)

	cmd := &cobra.Command{
		Use:   "ui [port]",
		Short: "Serve the local portal over every attached index, and print its address",
		Long: `Serves this repository in the GraphLume portal, a local web application over
the index, and prints its address. Add --open to open it in your browser too.

ONE PORTAL FOR EVERY INDEX. The portal is a hub: one background process on one
port (7777 by default) that serves every attached repository under
http://127.0.0.1:7777/p/<id>/. Running 'graphlume ui' in a repository attaches
it to the hub, starts the hub if none is running, prints this repository's URL
and returns to your shell. Run it in another repository, in another terminal,
and that repository joins the same hub. Switch between them with the selector
in the page; add or remove indexes on the page's Indexes view, or with
'graphlume ui attach', 'detach' and 'projects'. 'graphlume ui stop' stops the
hub.

The hub opens an index only when it is viewed, keeps at most six open, and
closes one unused for 15 minutes, so ten attached repositories cost about what
one does.

Its pages are grouped by what you came to find out: the architecture, a change
and its risk, the surface (routes, tables, events, dependencies), the health of
the code and of the index, the agents, and this machine. Every function, type,
file, route and table has its own page: what uses it, what a change to it can
reach, and the tests that cover it.

The portal asks the index the same questions an agent does, through the same
tools under /api/v1, so a page and an agent cannot disagree. What no agent asks
(savings, settings, notes, languages, contract changes, this command list) it
reads from the command of the same name.

The portal is READ-ONLY over every index: it opens each one read-only, and the
tools and commands it asks only read. What it can change, you start with a
button: the hub's own list of attached repositories (~/.graphlume/hub.json),
the cleanup of a project's GraphLume files, a run of the compiler indexers, and
stopping the hub. Reading a project and every write need the hub's per-start
token, which is in the URL this command prints (?hub_token=...) and is never
returned by the hub. The hub trades it for an HttpOnly session cookie and
takes it out of the address; --open passes a one-time login code instead, so
the token never appears in the browser's command line.

It is reachable from this machine only. It binds to 127.0.0.1, accepts only a
loopback address for --host, refuses requests whose Host header is not a
loopback name, and refuses cross-origin requests: it renders the structure of
your codebase, so a page on the internet must not be able to point your own
browser at http://localhost:7777 and read it.

Everything is served from the binary. There is no npm, no build step and no CDN:
the assets are embedded, and the page's Content-Security-Policy forbids loading
anything from another origin, so it works offline on a machine with no Node.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && !cmd.Flags().Changed("port") {
				parsed, err := strconv.Atoi(args[0])
				if err != nil || parsed < 0 || parsed > 65535 {
					return exitUsage(fmt.Errorf("invalid port %q: want 0..65535 (or use --port)", args[0]))
				}
				port = parsed
			}
			p, err := uiPort(port, cmd.Flags().Changed("port") || len(args) == 1)
			if err != nil {
				return err
			}
			if p < 0 || p > 65535 {
				return fmt.Errorf("--port %d: want 0-65535", p)
			}
			if host == "" {
				host = defaultUIHost
			}
			// The portal has no login and calls the tool endpoint without a
			// token, so it is never served beyond this machine. Checked before
			// --print-url too: printing a URL the portal would refuse to serve
			// on is a wrong answer.
			if !isLoopbackAddr(host) {
				return fmt.Errorf("--host %s: the portal is served on a loopback address only (127.0.0.1, ::1 or localhost); "+
					"it renders the structure of your codebase and has no login", host)
			}
			opts := uiOptions{Host: host, Port: p, Open: openBrowser}
			_ = background // the hub runs in the background unless --foreground
			switch {
			case printOnly:
				return printHubURL(cmd, g, opts)
			case foreground:
				return runHub(cmd, g, opts)
			default:
				return joinOrStartHub(cmd, g, opts)
			}
		},
	}

	cmd.Flags().IntVar(&port, "port", defaultUIPort, "port the hub listens on (0 picks a free one; $GRAPHLUME_UI_PORT sets it when the flag is absent)")
	cmd.Flags().StringVar(&host, "host", defaultUIHost,
		"loopback address to bind (127.0.0.1, ::1 or localhost); the portal has no login and is never served beyond this machine")
	cmd.Flags().BoolVar(&printOnly, "print-url", false,
		"print this repository's portal URL and exit, without starting anything")
	cmd.Flags().BoolVar(&openBrowser, "open", false,
		"open this repository's page in your default web browser")
	cmd.Flags().BoolVar(&foreground, "foreground", false,
		"serve the hub in this terminal (Ctrl+C stops it) instead of in the background")
	cmd.Flags().BoolVarP(&background, "background", "d", false,
		"kept for compatibility: the hub runs in the background unless --foreground")
	_ = cmd.Flags().MarkDeprecated("background", "the hub runs in the background by default; drop the flag, or use --foreground to serve in this terminal")
	cmd.AddCommand(newUIExportCmd(g), newUIStopCmd(g), newUIProjectsCmd(g), newUIAttachCmd(g), newUIDetachCmd(g), newUIRelocateCmd(g))

	return cmd
}

type uiOptions struct {
	Host string
	Port int
	Open bool
}

// printHubURL prints this repository's URL on the hub. It reads only: the
// registry, for the repository's ID (the ID registration will give it when
// it is not registered yet), and whether it has an index and is attached.
// The URL is printed either way; what it will show until then is said on
// stderr.
func printHubURL(cmd *cobra.Command, g *Global, opts uiOptions) error {
	p := hubProjectFor(g)
	u := projectURL(net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port)), p.ID)
	if g.JSON {
		return emitJSON(cmd.OutOrStdout(), map[string]any{
			"url": u, "project": p.ID, "registered": p.Registered, "indexed": p.Indexed, "attached": p.Attached,
		})
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), u); err != nil {
		return err
	}
	errw := cmd.ErrOrStderr()
	switch {
	case !p.Indexed:
		_, _ = fmt.Fprintf(errw, "This repository has no index yet, so the hub has nothing to show there: run 'graphlume init --index', then 'graphlume ui'.\n")
	case !p.Attached:
		_, _ = fmt.Fprintf(errw, "This repository is not attached to the hub yet: 'graphlume ui' attaches it and starts the hub.\n")
	}
	return nil
}

// runHub serves the hub in this process until the command's context ends.
// The background hub `ui` starts is this, run with --foreground.
func runHub(cmd *cobra.Command, g *Global, opts uiOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = stdctx.Background()
	}
	out := cmd.OutOrStdout()

	home, err := hubHome()
	if err != nil {
		return err
	}
	proj, err := ensureAttached(ctx, g, home)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use") {
			if info, res := probeHub(addr); res == probeIsHub {
				return fmt.Errorf("a GraphLume hub (PID %d, %s) already serves on %s; "+
					"run 'graphlume ui' without --foreground to join it", info.PID, info.Version, addr)
			}
			return fmt.Errorf("%s", portInUseGuidance(addr, opts.Port, err))
		}
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	// The listener owns the real port, which is not opts.Port when it was 0.
	// It is what procreg records, so `ps` and a later `ui` find the real URL.
	bound := ln.Addr().String()
	shown := strings.TrimSuffix(displayURL(opts.Host, ln.Addr()), "/") + projectPath(proj.ID)
	defer registerProcess(g, "ui", bound, "")()

	token, err := newHubToken()
	if err != nil {
		_ = ln.Close()
		return err
	}
	// The token is what the writing routes check. It reaches the page through
	// the URL printed below, and a joining `ui` through a file only this user
	// can read; no route returns it.
	if err := writeHubToken(os.Getpid(), token); err != nil {
		g.Log().Warn("could not record the hub token; a 'graphlume ui' that joins this hub prints a URL without it", "error", err)
	}
	defer removeHubToken(os.Getpid())
	login := loginURL(shown, token)
	cat := hubCatalog(home)
	// ctx also ends when the page's Stop button asks the hub to exit.
	ctx, stopFromPage := stdctx.WithCancel(ctx)
	defer stopFromPage()
	hubCtx, stopHub := stdctx.WithCancel(ctx)
	defer stopHub()
	// A hub with no request for ui.idle_exit (default 8 h) ends the process,
	// through the same shutdown path as Ctrl+C.
	serveCtx, endServe := stdctx.WithCancel(ctx)
	defer endServe()
	activity := newHubActivity()
	idleExit := g.Config().UIIdleExitDuration()
	// bg holds the hub's own goroutines. They open projects' indexes (the
	// catalog refresh reads each one, the first Acquire builds a runtime),
	// so the hub ends them, and then closes the runtimes, before it returns:
	// nothing writes into an index directory after the hub has stopped.
	var bg sync.WaitGroup
	goBG := func(f func()) {
		bg.Add(1)
		go func() {
			defer bg.Done()
			f()
		}()
	}
	rts := uihub.NewRuntimes(hubCtx, portalRuntime(g), uihub.DefaultConfig())
	defer rts.Close()
	defer func() {
		endServe()
		stopHub()
		bg.Wait()
	}()
	goBG(func() {
		activity.WatchIdle(serveCtx, idleExit, time.Minute, func() {
			g.Log().Info("the portal hub is idle; exiting", "idle_exit", idleExit.String())
			endServe()
			stopHub()
		})
	})
	revs := newHubRevisions(cat)
	live := uihub.NewLive(cat, func(id string) {
		rts.Retire(id)
		revs.Forget(id)
	})
	live.Refresh()
	goBG(func() { rts.Run(hubCtx) })
	goBG(func() {
		t := time.NewTicker(hubRefreshEvery)
		defer t.Stop()
		for {
			select {
			case <-hubCtx.Done():
				return
			case <-t.C:
				live.Refresh()
			}
		}
	})
	// Open the project this hub was started for now, so its first page finds
	// the answer cache already warming rather than starting it.
	goBG(func() {
		if _, release, err := rts.Acquire(hubCtx, proj, g.DBPath()); err == nil {
			release()
		}
	})
	// The hub audits its tool calls at its own door, one log for every
	// project it serves (GRAPHLUME_AUDIT_LOG, as for serve); the projects'
	// servers keep none of their own, so a call is not recorded twice.
	// Under audit.compliance the hub, like serve, answers 503 while its log
	// cannot be written.
	hubGate := &auditGate{}
	hubAudit, closeAudit, err := openAuditLog(g, g.Config(), "", hubGate)
	if err != nil {
		_ = ln.Close()
		return err
	}
	if closeAudit != nil {
		defer closeAudit()
	}
	handler := uihub.Handler(uihub.Options{
		Audit:   hubAudit,
		Catalog: cat, Live: live, Runtimes: rts,
		HomeProject: proj.ID, Version: Version, Token: token,
		Addr:     func() string { return bound },
		LoginDir: uihub.LoginDir(home),
		Cleaner:  hubCleaner{home: cat.Home},
		Enricher: newHubEnricher(defaultEnrichLimit, 2*time.Second),
		Revision: revs.Read,
		Stop:     stopFromPage,
	})

	if g.JSON {
		if err := emitJSON(out, map[string]any{
			"url":        shown,
			"login_url":  login,
			"address":    bound,
			"read_only":  true,
			"loopback":   isLoopbackAddr(opts.Host),
			"index_path": g.DBPath(),
			"hub":        true,
			"project":    proj.ID,
		}); err != nil {
			_ = ln.Close()
			return err
		}
	} else {
		u := NewUI(out)
		u.BrandHeader("Portal hub", login)
		u.TreeItem(false, "Project: %s (attached)", proj.ID)
		u.TreeItem(false, "Index:   %s (read-only)", g.DBPath())
		u.TreeItem(false, "Binding: loopback only — not reachable from other machines")
		u.TreeItem(false, "Add:     run 'graphlume ui' in any indexed repository, or use the page's Indexes view")
		u.TreeItem(true, "Stop:    Ctrl+C")
	}

	if opts.Open {
		// A one-time code, not the token: a browser's arguments are readable
		// by every process on the machine.
		go openBrowser(hubOpenURL(uihub.LoginDir(home), shown))
	}

	httpSrv := &http.Server{
		Handler: activity.Wrap(failClosedOnAudit(handler, hubGate.Ready)),
		// A local server still gets scanned, and an idle half-open connection
		// should not be able to hold a slot forever (docs/development.md §4.4).
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          nil,
	}

	// Shutdown is driven by the command's context, which the root wires to the
	// signal handler. Serve returns ErrServerClosed on a clean stop, which is
	// how a server ENDS rather than how it fails — reporting it as an error
	// would make `graphlume ui` exit non-zero on every Ctrl-C.
	g.Log().Info("serving the portal hub", "url", shown)
	return serveUntilDone(serveCtx, httpSrv, ln, func(err error) { g.Log().Debug("portal shutdown", "error", err) })
}

// serveUntilDone serves on ln until ctx ends, then shuts the server down
// within uiShutdownGrace. A Serve that fails first is returned at once: the
// caller must not sit waiting on a context nobody will cancel, with nothing
// listening. A clean stop returns nil. onShutdownErr hears a shutdown that
// did not finish in time.
func serveUntilDone(ctx stdctx.Context, srv *http.Server, ln net.Listener, onShutdownErr func(error)) error {
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := stdctx.WithTimeout(stdctx.Background(), uiShutdownGrace)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		onShutdownErr(err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// joinOrStartHub attaches this repository, joins the hub on the chosen port
// (starting it in the background when none runs) and prints the URL.
func joinOrStartHub(cmd *cobra.Command, g *Global, opts uiOptions) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = stdctx.Background()
	}
	home, err := hubHome()
	if err != nil {
		return err
	}
	proj, err := ensureAttached(ctx, g, home)
	if err != nil {
		return err
	}

	info, res, addr := findHub(opts.Host, opts.Port)
	joined := true
	restartedFrom := ""
	switch res {
	case probeIsHub:
		// A hub left running from before an upgrade serves the old build's
		// pages and reads its schema: replace it rather than join it.
		if hubIsOlder(info.Version, Version) && restartOlderHub(info) {
			restartedFrom = info.Version
			joined = false
			var serr error
			if info, serr = spawnHub(g, home, opts); serr != nil {
				return serr
			}
		}
	case probeOtherOwner:
		// Another user's hub holds the port. Its token is that user's, so it
		// is never joined: start this user's own hub on the next free port.
		joined = false
		opts.Port = hubPortAfterOtherOwner(opts)
		if info, err = spawnHub(g, home, opts); err != nil {
			return err
		}
	case probeForeign:
		return fmt.Errorf("%s", portInUseGuidance(addr, opts.Port, errors.New("held by a program that is not a GraphLume hub")))
	default:
		joined = false
		if info, err = spawnHub(g, home, opts); err != nil {
			return err
		}
	}
	shown := projectURL(info.Address, proj.ID)
	login := loginURL(shown, hubTokenFor(info))

	out := cmd.OutOrStdout()
	if g.JSON {
		if err := emitJSON(out, map[string]any{
			"url": shown, "login_url": login, "project": proj.ID, "hub_pid": info.PID, "hub_version": info.Version,
			"address": info.Address, "joined": joined, "restarted_from": restartedFrom,
		}); err != nil {
			return err
		}
	} else {
		u := NewUI(out)
		u.BrandHeader("Portal", login)
		u.TreeItem(false, "Project: %s (attached)", proj.ID)
		how := "started in the background"
		if joined {
			how = "already running"
		}
		u.TreeItem(false, "Hub:     PID %d · %s · %s", info.PID, info.Address, how)
		u.TreeItem(false, "Others:  graphlume ui projects · graphlume ui attach <id>")
		u.TreeItem(true, "Stop:    graphlume ui stop")
		if restartedFrom != "" {
			u.Info("Restarted the portal hub: it was GraphLume %s, now %s.", restartedFrom, Version)
		} else if info.Version != "" && info.Version != Version {
			u.Warn("The running hub is GraphLume %s; this is %s. Restart it to use this version: graphlume ui stop && graphlume ui",
				info.Version, Version)
		}
	}
	if opts.Open {
		// A code only for a hub shown to be ours (hubTokenFor gave its token):
		// a program squatting on the port must not be handed one to redeem.
		open := shown
		if login != shown {
			open = hubOpenURL(uihub.LoginDir(home), shown)
		}
		openBrowser(open)
	}
	return nil
}

// hubIsOlder reports whether the hub's build is a release older than this
// one. A version that is not vMAJOR.MINOR.PATCH (a development build, an
// unnamed one) is never "older": it is left running.
func hubIsOlder(hub, self string) bool {
	h, ok1 := releaseTriple(hub)
	s, ok2 := releaseTriple(self)
	if !ok1 || !ok2 {
		return false
	}
	for i := range h {
		if h[i] != s[i] {
			return h[i] < s[i]
		}
	}
	return false
}

func releaseTriple(v string) ([3]int, bool) {
	var t [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return t, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return t, false
		}
		t[i] = n
	}
	return t, true
}

// restartOlderHub stops the hub that answered the probe, when the process
// registry lists a portal with that pid at that address (the probe is
// unauthenticated: its pid alone is not trusted). It reports whether the hub
// is gone; on false the caller joins it and warns.
func restartOlderHub(info hubInfo) bool {
	entries, err := hubProcesses()
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Command != "ui" || e.PID <= 0 || e.PID == os.Getpid() || e.PID != info.PID || e.Addr != info.Address {
			continue
		}
		if killHubProcess(e.PID) != nil {
			return false
		}
		forgetHub(e.PID)
		return true
	}
	return false
}

// hubStopWait is how long ui stop waits for a hub to end after asking it to:
// its own shutdown takes up to uiShutdownGrace.
const hubStopWait = uiShutdownGrace + 2*time.Second

// hubProcesses and killHubProcess are how ui stop finds and ends the hub. A
// test replaces both, so no test signals a real process.
var (
	hubProcesses   = procreg.List
	killHubProcess = func(pid int) error {
		return stopGracefully(pid, hubStopWait, func(pid int) bool { return enrich.OwnedCommand(pid, "ui") })
	}
)

// stopGracefully asks pid to stop (SIGTERM: the hub shuts its server down
// and removes its run entry and token file), waits up to wait for it to
// end, and then kills it if stillOurs says the pid is still the process
// asked (not a pid reused since). Windows has no SIGTERM for another
// process: there it is killed at once.
func stopGracefully(pid int, wait time.Duration, stillOurs func(int) bool) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return p.Kill()
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if sigErr := p.Signal(syscall.Signal(0)); sigErr != nil {
			return nil //nolint:nilerr // the process has ended, which is what was waited for
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !stillOurs(pid) {
		return nil
	}
	if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// forgetHub removes what a stopped hub may have left: its run entry and its
// token file. A hub that ended on its own removed both.
func forgetHub(pid int) {
	if dir, err := procreg.Dir(); err == nil {
		_ = os.Remove(filepath.Join(dir, strconv.Itoa(pid)+".json"))
	}
	removeHubToken(pid)
}

func newUIStopCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the GraphLume portal hub",
		Long: `Stops the portal hub, which serves every attached repository: their pages
stop answering until 'graphlume ui' starts it again. The list of attached
repositories is kept.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entries, err := hubProcesses()
			if err != nil {
				return err
			}
			attached := []string{}
			if home, err := hubHome(); err == nil {
				if st, err := multirepo.LoadHubState(home); err == nil {
					attached = append(attached, st.Attached...)
				}
			}
			type failure struct {
				PID   int    `json:"pid"`
				Error string `json:"error"`
			}
			stopped, failed := []int{}, []failure{}
			for _, e := range entries {
				if e.Command != "ui" || e.PID <= 0 || e.PID == os.Getpid() {
					continue
				}
				if err := killHubProcess(e.PID); err != nil {
					failed = append(failed, failure{PID: e.PID, Error: err.Error()})
					continue
				}
				forgetHub(e.PID)
				stopped = append(stopped, e.PID)
			}
			// A hub that is still running after every attempt failed is a
			// failed stop: a script must not read it as done. The report has
			// already said which process and why, so the exit code is enough.
			var stopErr error
			if len(stopped) == 0 && len(failed) > 0 {
				stopErr = &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("could not stop the portal hub (%d process(es))", len(failed))}
			}
			if g.JSON {
				if err := emitJSON(cmd.OutOrStdout(), map[string]any{"stopped": stopped, "failed": failed, "attached": attached}); err != nil {
					return err
				}
				return stopErr
			}
			u := NewUI(cmd.OutOrStdout())
			for _, f := range failed {
				u.Warn("Could not stop the portal hub with PID %d: %s", f.PID, f.Error)
			}
			if len(stopped) == 0 {
				if len(failed) == 0 {
					u.Info("No GraphLume portal hub is running.")
				}
				return stopErr
			}
			u.Success("Stopped %d GraphLume portal process(es).", len(stopped))
			if len(attached) > 0 {
				u.Info("It was serving: %s. They stay attached for the next 'graphlume ui'.", strings.Join(attached, ", "))
			}
			return nil
		},
	}
}

// projectPath is a project's page path on the hub.
func projectPath(id string) string { return "/p/" + url.PathEscape(id) + "/" }

// projectURL is a project's page on the hub at addr (host:port).
func projectURL(addr, id string) string { return "http://" + addr + projectPath(id) }

func portInUseGuidance(addr string, port int, err error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "port %d is already in use (%s: %v)", port, addr, err)
	if entries, lerr := procreg.List(); lerr == nil {
		portSuffix := ":" + strconv.Itoa(port)
		for _, e := range entries {
			if e.Addr == addr || strings.HasSuffix(e.Addr, portSuffix) {
				fmt.Fprintf(&b, "\n  ├─ Running:   graphlume %s (PID %d · %s)", e.Command, e.PID, e.Project)
				fmt.Fprintf(&b, "\n  ├─ Stop it:   kill %d   (or 'graphlume clean --processes')", e.PID)
				break
			}
		}
	}
	alt := 8888
	if port == 8888 {
		alt = 8889
	}
	fmt.Fprintf(&b, "\n  ├─ New port:  graphlume ui --port %d   (or 'graphlume ui %d' / '--port 0')", alt, alt)
	fmt.Fprintf(&b, "\n  └─ List all:  graphlume ps")
	return b.String()
}

// A wildcard bind reports 0.0.0.0 or ::, neither of which is a URL anyone should
// paste into a browser, so those become localhost while the real bound address
// is still printed beside it.
func displayURL(requestedHost string, addr net.Addr) string {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return "http://" + addr.String() + "/"
	}
	host := requestedHost
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		host = "localhost"
	}
	return fmt.Sprintf("http://%s/", net.JoinHostPort(host, fmt.Sprint(tcp.Port)))
}

// isLoopbackAddr reports whether binding to host keeps the portal on this
// machine. An unresolvable name is treated as NOT loopback: the safe assumption
// when the answer is unknown is the one that keeps the Host guard switched on.
func isLoopbackAddr(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" {
		// Empty binds every interface in Go. A caller that means the loopback
		// default must say so before asking, as ui and studio do.
		return false
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// startBrowser starts the launcher openInBrowser built; a test replaces it,
// so no test opens a browser.
var startBrowser = func(c *exec.Cmd) error { return c.Start() }

// openBrowser is how --open opens the portal; a test replaces it.
var openBrowser = openInBrowser

// openInBrowser opens url in the default browser. Each launcher gets the URL as
// one argument and no shell reads it: on Windows `cmd /c start` would split a
// URL at `&`, so the URL handler is called directly.
func openInBrowser(url string) {
	if url == "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url) //nolint:gosec // G702: one argument, no shell; url is the loopback address this process serves
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url) //nolint:gosec // G702: one argument, no shell; url is the loopback address this process serves
	default:
		cmd = exec.Command("xdg-open", url) //nolint:gosec // G702: one argument, no shell; url is the loopback address this process serves
	}
	_ = startBrowser(cmd)
}

// uiPort is the port to serve on: --port when given, else GRAPHLUME_UI_PORT,
// else the default. A port taken by another program is common enough (7777
// is a popular development port) that a person sets theirs once.
func uiPort(flag int, flagSet bool) (int, error) {
	if flagSet {
		return flag, nil
	}
	env := strings.TrimSpace(os.Getenv("GRAPHLUME_UI_PORT"))
	if env == "" {
		return flag, nil
	}
	p, err := strconv.Atoi(env)
	if err != nil || p < 0 || p > 65535 {
		return 0, fmt.Errorf("GRAPHLUME_UI_PORT=%q: want a port number from 0 to 65535", env)
	}
	return p, nil
}
