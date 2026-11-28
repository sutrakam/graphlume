package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/portal"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/satyendrakumarsingh/graphlume/internal/restapi"

	"github.com/spf13/cobra"
)

// `graphlume ui` — the local portal.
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
)

func newUICmd(g *Global) *cobra.Command {
	var (
		port        int
		host        string
		printOnly   bool
		openBrowser bool
		background  bool
	)

	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Serve a local, read-only portal over the index",
		Long: `Starts a local web portal over the indexed repository.

Five sections, built around what you came to find out: Home (ask a question,
and the state of the index), Explore (routes, tables and layout), Change (plan
a change safely), Health (hotspots, unused code, blind spots) and Agents
(connect an agent, and what each tool costs). Every function, type, file,
route and table has its own page: what uses it, what a change to it can reach,
and the tests that cover it.

The portal asks the index the same questions an agent does, through the same
tools: it has no data routes of its own, and every figure on every page is a
call to the tool endpoint under /api/v1. A page and an agent cannot disagree.

The portal is READ-ONLY. It opens the index read-only, the tools it calls are
read-only, and it serves no route that writes.

It is reachable from this machine only. It binds to 127.0.0.1, accepts only a
loopback address for --host, refuses requests whose Host header is not a
loopback name, and refuses cross-origin requests: it renders the structure of
your codebase and has no login, so a page on the internet must not be able to
point your own browser at http://localhost:7777 and read it.

Everything is served from the binary. There is no npm, no build step and no CDN:
the assets are embedded, and the page's Content-Security-Policy forbids loading
anything from another origin, so it works offline on a machine with no Node.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && !cmd.Flags().Changed("port") {
				parsed, err := strconv.Atoi(args[0])
				if err != nil || parsed < 0 || parsed > 65535 {
					return fmt.Errorf("invalid port %q: want 0..65535 (or use --port)", args[0])
				}
				port = parsed
			}
			p, err := uiPort(port, cmd.Flags().Changed("port") || len(args) == 1)
			if err != nil {
				return err
			}
			if background && !printOnly {
				return runUIDetached(cmd, g, uiOptions{Host: host, Port: p, Open: openBrowser})
			}
			if !printOnly {
				defer registerProcess(g, "ui", net.JoinHostPort(host, strconv.Itoa(p)), "")()
			}
			return runUI(cmd, g, uiOptions{Host: host, Port: p, PrintOnly: printOnly, Open: openBrowser})
		},
	}

	cmd.Flags().IntVar(&port, "port", defaultUIPort, "port to listen on (0 picks a free one; default $GRAPHLUME_UI_PORT, else 7777)")
	cmd.Flags().StringVar(&host, "host", defaultUIHost,
		"loopback address to bind (127.0.0.1, ::1 or localhost); the portal has no login and is never served beyond this machine")
	cmd.Flags().BoolVar(&printOnly, "print-url", false,
		"print the URL that would be served and exit, without listening")
	cmd.Flags().BoolVar(&openBrowser, "open", false,
		"open the portal URL in your default web browser after starting")
	cmd.Flags().BoolVarP(&background, "background", "d", false,
		"start the portal in the background and return to your shell immediately")
	cmd.AddCommand(newUIExportCmd(g), newUIStopCmd(g))

	return cmd
}

type uiOptions struct {
	Host      string
	Port      int
	PrintOnly bool
	Open      bool
}

func runUI(cmd *cobra.Command, g *Global, opts uiOptions) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	if opts.Host == "" {
		opts.Host = defaultUIHost
	}
	if opts.Port < 0 || opts.Port > 65535 {
		return fmt.Errorf("--port %d: want 0-65535", opts.Port)
	}
	loopback := isLoopbackAddr(opts.Host)

	// The portal has no login and calls the tool endpoint without a token, so
	// it is never served beyond this machine. Checked before --print-url too:
	// printing a URL the portal would refuse to serve on is a wrong answer.
	if !loopback {
		return fmt.Errorf("--host %s: the portal is served on a loopback address only (127.0.0.1, ::1 or localhost); "+
			"it renders the structure of your codebase and has no login", opts.Host)
	}

	if opts.PrintOnly {
		fmt.Fprintf(out, "http://%s/\n", net.JoinHostPort(opts.Host, fmt.Sprint(opts.Port)))
		return nil
	}

	dbPath := g.DBPath()
	handler, closePortal, err := newPortal(ctx, g)
	if err != nil {
		return err
	}
	defer closePortal()

	addr := net.JoinHostPort(opts.Host, fmt.Sprint(opts.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use") {
			return fmt.Errorf("%s", portInUseGuidance(addr, opts.Port, err))
		}
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	// The listener owns the real port, which is not opts.Port when it was 0.
	// Printing the requested one would hand the reader a URL that does not work.
	shown := displayURL(opts.Host, ln.Addr())

	if g.JSON {
		if err := emitJSON(out, map[string]any{
			"url":        shown,
			"address":    ln.Addr().String(),
			"read_only":  true,
			"loopback":   loopback,
			"index_path": dbPath,
		}); err != nil {
			_ = ln.Close()
			return err
		}
	} else {
		u := NewUI(out)
		u.BrandHeader("Portal", shown)
		u.TreeItem(false, "Index:   %s (read-only)", dbPath)
		u.TreeItem(false, "Binding: loopback only — not reachable from other machines")
		if colorSupported(out) {
			u.TreeItem(true, "Stop:    Ctrl+C")
			nextStepLine(out, "Run in background:", "graphlume ui -d")
			nextStepLine(out, "Stop background:", "graphlume ui stop")
		} else {
			u.TreeItem(true, "Stop:    Ctrl+C  (or run 'graphlume ui -d' for background, 'graphlume ui stop' to stop)")
		}
	}

	if opts.Open {
		go openBrowser(shown)
	}

	httpSrv := &http.Server{
		Handler: handler,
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
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutCtx, cancel := stdctx.WithTimeout(stdctx.Background(), uiShutdownGrace)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			g.Log().Debug("portal shutdown", "error", err)
		}
	}()

	g.Log().Info("serving the portal", "url", shown, "loopback", loopback)
	err = httpSrv.Serve(ln)
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// newPortal assembles the portal: its embedded page and assets, plus the tool
// endpoint over the read-only index.
//
// It uses the `full` profile whatever .graphlume.yml says. A profile exists to
// keep tool schemas out of a model's context; a web page pays nothing for a
// tool it does not call, and the Health section needs the full-profile tools.
func newPortal(ctx stdctx.Context, g *Global) (http.Handler, func(), error) {
	srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull})
	if err != nil {
		return nil, nil, err
	}
	inv, err := srv.NewInvoker(ctx, "portal")
	if err != nil {
		closeServer()
		return nil, nil, err
	}
	api := restapi.Handler(inv, restapi.Info{
		Project: g.Config().ProjectName,
		Version: Version,
		Profile: string(config.MCPFull),
	})
	return portal.Handler(api), func() {
		_ = inv.Close()
		closeServer()
	}, nil
}

// displayURL turns a listener address into something a reader can paste.
func runUIDetached(cmd *cobra.Command, g *Global, opts uiOptions) error {
	addr := net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port))
	if opts.Port > 0 {
		if ln, err := net.Listen("tcp", addr); err != nil {
			if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use") {
				return fmt.Errorf("%s", portInUseGuidance(addr, opts.Port, err))
			}
			return fmt.Errorf("listen on %s: %w", addr, err)
		} else {
			_ = ln.Close()
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	args := []string{"ui", "--port", strconv.Itoa(opts.Port), "--host", opts.Host}
	if root := g.Config().RepoRoot; root != "" {
		args = append(args, "--project", root)
	}
	if opts.Open {
		args = append(args, "--open")
	}
	c := exec.Command(exe, args...)
	devNull, _ := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if devNull != nil {
		c.Stdin = devNull
		c.Stdout = devNull
		c.Stderr = devNull
		defer func() { _ = devNull.Close() }()
	}
	if err := startDetached(c); err != nil {
		return fmt.Errorf("start background portal: %w", err)
	}
	pid := 0
	if c.Process != nil {
		pid = c.Process.Pid
	}
	shown := fmt.Sprintf("http://%s/", addr)
	if opts.Port == 0 {
		shown = fmt.Sprintf("http://%s:<auto>/", opts.Host)
	}
	u := NewUI(cmd.OutOrStdout())
	u.BrandHeader("Portal (background)", shown)
	if pid > 0 {
		u.TreeItem(false, "PID:   %d", pid)
	}
	u.TreeItem(true, "Stop:  graphlume ui stop  (or 'graphlume clean --processes')")
	return nil
}

func newUIStopCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the running GraphLume portal for this project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := g.Config().RepoRoot
			entries, err := procreg.List()
			if err != nil {
				return err
			}
			stopped := 0
			for _, e := range entries {
				if e.Command != "ui" || (root != "" && e.Project != root) || e.PID <= 0 {
					continue
				}
				if p, err := os.FindProcess(e.PID); err == nil && p.Kill() == nil {
					stopped++
				}
			}
			u := NewUI(cmd.OutOrStdout())
			if stopped == 0 {
				u.Info("No running GraphLume portal found for this project.")
			} else {
				u.Success("Stopped %d GraphLume portal process(es).", stopped)
			}
			return nil
		},
	}
}

func portInUseGuidance(addr string, port int, err error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "✘ Port %d is already in use (%s: %v)", port, addr, err)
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
		return true // empty binds every interface in Go, but our default is loopback
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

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
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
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
