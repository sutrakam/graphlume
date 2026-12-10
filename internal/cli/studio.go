package cli

import (
	stdctx "context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	acquiregit "github.com/satyendrakumarsingh/graphlume/internal/acquire/git"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
	"github.com/satyendrakumarsingh/graphlume/internal/studio"

	"github.com/spf13/cobra"
)

// `graphlume studio` — the new web application, in development. Hidden until
// the cutover from `graphlume ui`. It is served on loopback only, like `ui`.
func init() { optionalCommands = append(optionalCommands, newStudioCmd) }

func newStudioCmd(g *Global) *cobra.Command {
	var (
		addr        string
		allowWrites bool
	)
	cmd := &cobra.Command{
		Use:    "studio",
		Short:  "Serve Studio, the new local web application (in development)",
		Hidden: true,
		// Hidden commands are not placed by commandGroupOf; assign the group
		// here so the help-layout test needs no second edit.
		GroupID: groupServe,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runStudio(cmd, g, addr, allowWrites)
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:0", "loopback host:port to listen on (port 0 picks a free one)")
	cmd.Flags().BoolVar(&allowWrites, "allow-writes", false, "enable Studio's write surface (off by default)")
	return cmd
}

func runStudio(cmd *cobra.Command, g *Global, addr string, allowWrites bool) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	host, addr, err := studioListenAddr(addr)
	if err != nil {
		return err
	}

	// GRAPHLUME_PROFILE_DIR, as for index: a slow screen is explained from a
	// profile rather than guessed at. Unset, it costs nothing.
	defer startProfiling()()

	dbPath := g.DBPath()
	handler, closeStudio, err := newStudio(ctx, g, allowWrites)
	if err != nil {
		return err
	}
	defer closeStudio()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	token, err := newHubToken()
	if err != nil {
		_ = ln.Close()
		return err
	}
	// Studio answers only the user who started it: the token is in the URL
	// printed here and in a 0600 file, and is traded for a session cookie.
	if werr := writeHubToken(os.Getpid(), token); werr != nil {
		g.Log().Warn("could not record the studio token", "error", werr)
	}
	defer removeHubToken(os.Getpid())
	handler = newStudioGate(token, handler)
	shown := strings.TrimSuffix(displayURL(host, ln.Addr()), "/") + "/?token=" + url.QueryEscape(token)

	if g.JSON {
		if err := emitJSON(out, map[string]any{
			"url":        shown,
			"address":    ln.Addr().String(),
			"read_only":  !allowWrites,
			"loopback":   true,
			"index_path": dbPath,
		}); err != nil {
			_ = ln.Close()
			return err
		}
	} else {
		fmt.Fprintf(out, "GraphLume Studio: %s\n", shown)
		fmt.Fprintf(out, "  index      %s\n", dbPath)
		fmt.Fprintln(out, "  binding    loopback only; requests with a non-loopback Host or a foreign Origin are refused; only the URL above (it carries a token) opens a session.")
		if allowWrites {
			fmt.Fprintf(out, "  %s    --allow-writes is ON: Studio may change this machine through its write surface.\n", warnLabel(out))
		}
		fmt.Fprintln(out, "\nPress Ctrl-C to stop.")
	}

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	g.Log().Info("serving studio", "url", shown, "writes", allowWrites)
	return serveUntilDone(ctx, httpSrv, ln, func(err error) { g.Log().Debug("studio shutdown", "error", err) })
}

// studioListenAddr checks --addr and returns its host and the address to
// listen on. An empty host (":7000") means every interface to net.Listen, so
// it is read as the loopback default instead, as `ui` reads an empty --host.
func studioListenAddr(addr string) (host, listen string, err error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", "", fmt.Errorf("--addr %q: want host:port: %w", addr, err)
	}
	if host == "" {
		host = defaultUIHost
	}
	if !isLoopbackAddr(host) {
		return "", "", fmt.Errorf("--addr %s: Studio is served on a loopback address only (127.0.0.1, ::1 or localhost); "+
			"it renders the structure of your codebase and has no login", addr)
	}
	return host, net.JoinHostPort(host, port), nil
}

// newStudio builds the same REST surface `ui` serves (full profile, read-only
// index) and wraps it with studio.Handler.
func newStudio(ctx stdctx.Context, g *Global, allowWrites bool) (http.Handler, func(), error) {
	srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull})
	if err != nil {
		return nil, nil, err
	}
	inv, err := srv.NewInvoker(ctx, "studio")
	if err != nil {
		closeServer()
		return nil, nil, err
	}
	warmCtx, stopWarm := stdctx.WithCancel(stdctx.WithoutCancel(ctx))
	api := restapi.Handler(inv, restapi.Info{
		Project: g.Config().ProjectName,
		Version: Version,
		Profile: string(config.MCPFull),
	})
	log := g.Log()
	handler := studio.Handler(api, studio.Options{
		AllowWrites: allowWrites,
		Version:     Version,
		Revision:    studioRevision(g.DBPath(), g.Config().RepoRoot),
		// The warm-up runs beside the server and never holds up a page: it
		// loads the symbol index, the graph and the history once, and asks
		// each screen's opening questions, so a first visit is answered from
		// memory. See internal/studio/cache.go.
		WarmContext: warmCtx,
		// One warm-up path: what many tools share (symbol index, graph,
		// history) and the context engine's catalogue, which the first
		// context pack otherwise pays for (seconds on a large index).
		BeforeWarm: func(c stdctx.Context) {
			done := make(chan struct{})
			go func() { defer close(done); srv.PrewarmContext(c) }()
			srv.PrewarmIndex(c)
			<-done
		},
		OnWarm: func(took time.Duration, calls int) {
			log.Info("studio warm", "took", took.Round(time.Millisecond).String(), "calls", calls)
		},
	})
	return handler, func() {
		stopWarm()
		_ = inv.Close()
		closeServer()
	}, nil
}

// studioRevision returns what Studio's answer cache is keyed by: the size and
// modification time of the index file and its write-ahead log (any write to
// the index, by any process, moves one of them), the project configuration
// file (rules and settings some reports read), and the commit at HEAD (the
// history hotspots, owners and busfactor read). A stat and a ref read; cheap
// enough to read on every call.
func studioRevision(dbPath, repoRoot string) func(stdctx.Context) string {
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
				return "" // unknown: answer without the cache
			}
			b.WriteString(head)
		}
		return b.String()
	}
}
