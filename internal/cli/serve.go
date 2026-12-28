package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/restapi"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func newServeCmd(g *Global) *cobra.Command {
	var (
		listTools            bool
		httpAddr             string
		allowRemote          bool
		allowedHosts         []string
		auditLog             string
		tokensFile           string
		profileFlag          string
		watchTree            bool
		checkEdits           bool
		allowEdits           bool
		readOnly             bool
		toolProfile          string
		estateFile           string
		stateless            bool
		allowAnyRoot         bool
		reuseToken           bool
		syncRepos            bool
		githubApp            bool
		allowPathTokenRemote bool
		serveAllRepos        bool
		reposFile            string
		shared               bool
		sharedDaemon         bool
		sharedSocket         string
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve the index to AI agents over MCP",
		Long: `Runs an MCP server on stdio, exposing the index to a coding agent.

Register with Claude Code:

    claude mcp add graphlume -- graphlume --project /path/to/repo serve

With --http it serves MCP over Streamable HTTP instead, for clients that only
accept a remote server (ChatGPT developer mode, Android Studio):

    graphlume serve --http 127.0.0.1:7788

The same listener serves the tools as plain HTTP and JSON at /api/v1, for
callers with no MCP client, with an OpenAPI document at /api/v1/openapi.json:

    curl -H "Authorization: Bearer $TOKEN" -d '{"name":"ParseConfig"}' \
         http://127.0.0.1:7788/api/v1/tools/callers

From a shell with no server at all, 'graphlume tool call' runs the same tools.

Every request needs the token from GRAPHLUME_MCP_TOKEN, or the one generated for
the run and written to .graphlume/mcp-token (readable only by you),
as 'Authorization: Bearer <token>' or as the last path segment, /mcp/<token>.
The server listens on loopback only unless --allow-remote is given, and accepts
Host and Origin values that name this machine or a host in --allowed-host, such
as the hostname of a tunnel you run.

To share one index with a team, give --tokens-file a file of named tokens, each
with its own scope and optional expiry ('graphlume serve create-token' makes
one). A token then works only as a bearer header, a tool outside its scope does
not exist for it, and --audit-log records the token's name with every call:

    graphlume serve --http 127.0.0.1:7788 --tokens-file team-tokens.jsonl

The file is read at start, again on 'graphlume reload' (SIGHUP), and again
when its modification time changes (checked every 5 seconds, on every OS): added
tokens work at once, removed or expired ones are refused on their next request,
and a file that no longer parses leaves the tokens as they were.

With --stateless (or serve: {stateless: true} in user config) the HTTP server
keeps no sessions: each request stands alone, which is what lets a client
negotiate MCP 2026-07-28. Without it the server is stateful and clients
negotiate 2025-11-25, as before. A stateless server cannot tell one
conversation from another, so it never withholds source it served earlier
and its usage counts are per client rather than per session.

    graphlume serve --http 127.0.0.1:7788 --stateless

On a project with no index yet, a server launched by a client (stdin is a pipe)
starts anyway: it lists its tools and answers every call with the commands
that build the index and the directory to run them in, then answers from the
index once it exists, without a restart. It never starts indexing itself. Run
from a terminal, or with --http, it exits with that message instead.

Before every answer the server checks the working tree and re-indexes the
files changed since the last check, so an agent that edits a file sees the
change in its next answer instead of after the next commit, and the answer
names the files it re-indexed. Comparing the working tree takes a fraction
of a second (0.2 s on a 17,700-file repository) and runs at most every few
seconds, less often the longer it takes. Re-indexing what changed costs more
on a large index (about 7 s for one edited file on that repository, paid by
the next answer), so turn it off on such a repository if answers matter more
than freshness. handoff and prompt are the exceptions: handoff reads the
working tree itself and maps each changed file on the side of the diff the
index holds, and prompt grounding is a hint inside a 200 ms budget, so both
answer without the check, and a later call of another tool runs it. The index is
written through its own handle and under the
same lock git hooks and --watch use; the agent's connection stays read-only.
--check-edits=false turns it off, and answers then say working-tree edits
are not reflected.

Every tool also takes an optional root: the path of a linked worktree of this
repository, or of a registered checkout inside this project (a workspace
member), answered from that checkout's own index. Any other path, reached
directly, through a symlink or with '..', is refused with the allowed roots
named. --allow-any-root (or serve: {allow_any_root: true} in user config) lets
root name any registered repository instead.

With --watch the server also keeps the index current between questions, as
'graphlume watch' does. Nothing is printed: stdout is the MCP transport.

With --all it serves every repository in the registry from one listener
instead of one project, or with --repos FILE the repositories that file lists
(one registry id or repository root per line). Each repository answers at
/r/<id>/mcp and /r/<id>/api/v1 and is opened on its first request; /repos
lists the ids. Every tool takes an optional project argument naming another
served repository, and the estate tool (full profile) answers across all of
them. Only an Authorization bearer header is accepted. Without
--tokens-file the one token comes from GRAPHLUME_MCP_TOKEN or is generated
into ~/.graphlume/serve-all-token; with it, each named token's repos decide
which repositories it sees and its paths narrow every answer. /metrics needs
an admin token with no repos or paths.

    graphlume serve --http 127.0.0.1:7788 --all --profile full

With --estate the full profile also exposes the estate tool, which answers
what 'graphlume system' answers across a multi-repository estate: HTTP route
links, shared tables and Go module links between members, and callers and
impact of member:symbol across them. Each member's index is opened read-only
when first asked about; one that cannot be opened is reported in the answer
and the others still answer. Without the flag the estate comes from estate:
in user config, or from estate: in .graphlume.yml when that path resolves,
symlinks included, inside the repository.

    graphlume serve --profile full --estate ./graphlume.system.yml

The exposed tool set is governed by mcp.profile in .graphlume.yml
(minimal | standard | full). The default is deliberately small: every tool's
schema is injected into the agent's context on every request, so a large tool
surface spends the very context this tool exists to save.

With --shared the process a client launches is a thin relay to one server
per user, on the socket ~/.graphlume/run/serve.sock (readable and writable by
you alone). The relay starts that server when none answers, and the server
exits after 30 minutes with no client. It holds each repository open once,
with one semantic model, however many clients use it, so many agent windows
cost about what one does:

    claude mcp add graphlume -- graphlume --project /path/to/repo serve --shared

The server keeps the --profile, --tool-profile, --read-only, --allow-edits
and --check-edits of the relay that started it.

Responses are bounded and never contain whole files. Repository content is
labelled as untrusted evidence, because indexed source may have been written by
someone other than you.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg := g.Config()
			if httpAddr == "" && (allowRemote || len(allowedHosts) > 0) {
				return errors.New("--allow-remote and --allowed-host apply only with --http")
			}
			if httpAddr == "" && tokensFile != "" {
				return errors.New("--tokens-file applies only with --http")
			}
			if httpAddr == "" && cmd.Flags().Changed("stateless") && stateless {
				return errors.New("--stateless applies only with --http")
			}
			if httpAddr == "" && reuseToken {
				return errors.New("--reuse-token applies only with --http")
			}
			if httpAddr == "" && allowPathTokenRemote {
				return errors.New("--allow-path-token-remote applies only with --http")
			}
			if githubApp && !serveAllRepos && reposFile == "" {
				return errors.New("--github-app applies only with --all or --repos")
			}
			if syncRepos && !serveAllRepos && reposFile == "" {
				return errors.New("--sync applies only with --all or --repos")
			}
			if tokensFile != "" && allowPathTokenRemote {
				return errors.New("--allow-path-token-remote cannot be used with --tokens-file: a shared server reads tokens from the Authorization header only")
			}
			if shared || sharedDaemon {
				if httpAddr != "" || serveAllRepos || reposFile != "" || listTools || watchTree || estateFile != "" {
					return errors.New("--shared serves stdio clients through one server per user; it cannot be used with --http, --all, --repos, --list-tools, --watch or --estate")
				}
				if profileFlag != "" {
					if err := checkProfileFlag(profileFlag); err != nil {
						return err
					}
				}
				path := sharedSocket
				if path == "" {
					p, err := sharedSocketPath()
					if err != nil {
						return err
					}
					path = p
				}
				if sharedDaemon {
					opts := agentServerOptions{
						AuditPath:   auditLog,
						CheckEdits:  checkEdits,
						FillDeps:    true,
						AllowEdits:  allowEdits,
						ReadOnly:    readOnly,
						ToolProfile: toolProfile,
						Profile:     config.MCPProfile(profileFlag),
					}
					defer registerProcess(g, "serve", "shared "+path, "")()
					return runSharedServer(ctx, g, opts, path)
				}
				execSlimRelay()
				root := cfg.RepoRoot
				if root == "" {
					return errors.New("--shared needs a project: run it inside a repository or give --project")
				}
				flags, err := sharedRelayFlags(profileFlag, toolProfile, auditLog, readOnly, allowEdits, checkEdits)
				if err != nil {
					return err
				}
				runCtx, stopWatch := exitWhenParentDies(ctx, parentPollInterval)
				defer stopWatch()
				// A person at a terminal is told at once, as by plain `serve`.
				if _, err := os.Stat(g.DBPath()); errors.Is(err, os.ErrNotExist) && stdinIsTerminal() {
					return errNoIndex(g.DBPath())
				}
				return relayShared(runCtx, path, root, flags, os.Stdin, os.Stdout, g.Log().Warn)
			}
			// The flag, when given, wins over serve.stateless in user config.
			if !cmd.Flags().Changed("stateless") {
				stateless = cfg.ServeStateless
			}
			if serveAllRepos || reposFile != "" {
				if err := checkServeAllFlags(httpAddr, serveAllRepos, reposFile, tokensFile, estateFile, allowPathTokenRemote, watchTree, listTools); err != nil {
					return err
				}
				opts := agentServerOptions{
					AuditPath:   auditLog,
					CheckEdits:  checkEdits,
					FillDeps:    true,
					AllowEdits:  allowEdits,
					ReadOnly:    readOnly,
					ToolProfile: toolProfile,
					SessionMode: serveSessionMode(httpAddr, stateless),
				}
				if profileFlag != "" {
					if err := checkProfileFlag(profileFlag); err != nil {
						return err
					}
					opts.Profile = config.MCPProfile(profileFlag)
				}
				defer registerProcess(g, "serve", httpAddr, "")()
				return serveAll(ctx, g, opts, httpServeOptions{
					Addr:         httpAddr,
					AllowRemote:  allowRemote,
					AllowedHosts: allowedHosts,
					Stateless:    stateless,
				}, reposFile, tokensFile, reuseToken, syncRepos, githubApp, cmd.ErrOrStderr())
			}

			dbPath := g.DBPath()
			gate := &auditGate{}
			serverOpts := agentServerOptions{
				AuditGate:   gate,
				AuditPath:   auditLog,
				CheckEdits:  checkEdits,
				FillDeps:    true,
				AllowEdits:  allowEdits,
				ReadOnly:    readOnly,
				ToolProfile: toolProfile,
				Estate:      estateFile,
				// Over stdio the client is this machine's own user.
				ListAllProjects: httpAddr == "",
				KeepOutputs:     httpAddr == "",
				SessionMode:     serveSessionMode(httpAddr, stateless),
			}
			if profileFlag != "" {
				if err := checkProfileFlag(profileFlag); err != nil {
					return err
				}
				serverOpts.Profile = config.MCPProfile(profileFlag)
			}
			// The profile this server runs with: --profile wins over mcp.profile.
			profile := cfg.MCPProfile
			if serverOpts.Profile != "" {
				profile = serverOpts.Profile
			}
			launched := !listTools && serveWithoutIndex(httpAddr != "", stdinIsTerminal())
			// A stdio server a client launched follows the client's roots
			// (serve_roots.go) unless --project named one.
			followRoots := launched && g.Project == ""
			if followRoots {
				serverOpts.RootsView = &rootsView{}
			}
			// A client that launched this over a pipe cannot show the user an
			// exit message, so on a project with no index it gets a running
			// server whose every answer says what to run. A person at a
			// terminal, and --http, still get the message and a non-zero exit.
			// An index that is there and will not open is treated the same way
			// (openServe). See serve_noindex.go for the reasoning.
			_, statErr := os.Stat(dbPath)
			pending := errors.Is(statErr, os.ErrNotExist) && (listTools || launched)
			if pending {
				if !listTools {
					g.Log().Warn("no index for this project; serving anyway so the client sees a running server. "+
						"Every tool call will answer with how to build one",
						"index", dbPath, "run", "graphlume init && graphlume index && graphlume resolve",
						"in", cfg.RepoRoot)
				}
			}
			// Every tool takes `root`: a linked worktree of this repository,
			// or a registered checkout inside it, answered from its own index.
			// Confined to this project's worktrees and the checkouts inside
			// it unless --allow-any-root or serve.allow_any_root opts in.
			rootRouter, closeRoots := rootRouterFor(ctx, g, serverOpts, allowAnyRoot)
			defer closeRoots()
			serverOpts.RootRouter = rootRouter
			var srv *devmcp.Server
			var closeServer func()
			var err error
			if pending {
				srv, closeServer, err = openPendingAgentServer(ctx, g, serverOpts)
			} else {
				srv, closeServer, pending, err = openServe(ctx, g, serverOpts, launched)
			}
			if err != nil {
				return err
			}
			if followRoots && !pending {
				// An index found from the working directory is a guess: the
				// client's roots, when it has them, decide. A pending server
				// follows them itself.
				closeServer = attachRootRouting(ctx, g, srv, serverOpts, closeServer)
			}
			defer closeServer()

			if watchTree && !listTools {
				if pending {
					g.Log().Warn("--watch needs an index that opens; serving without it", "index", dbPath)
				} else {
					// The watcher writes per file in its own transactions on
					// its own connection; the server reads the committed run
					// and notices the update on its next request (see
					// Server.currentRun). Output goes nowhere: on stdio,
					// stdout is the protocol. The watcher ends with the server:
					// serve cancels it and waits for it before returning, so
					// nothing writes into .graphlume or holds the watch lease
					// once serve is done.
					watchCtx, stopWatcher := context.WithCancel(ctx)
					watcherDone := make(chan struct{})
					defer func() {
						stopWatcher()
						<-watcherDone
					}()
					go func() {
						defer close(watcherDone)
						werr := watchWhenFree(watchCtx, g.Log(), func() error {
							return watchLoop(watchCtx, g, 300*time.Millisecond, io.Discard, io.Discard)
						})
						if werr != nil && watchCtx.Err() == nil {
							g.Log().Warn("the in-process watcher stopped; answers may describe code from before your edits", "error", werr)
						}
					}()
				}
			}

			if listTools {
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{
						"profile": string(profile),
						"tools":   srv.Tools(),
						"version": devmcp.Version,
					})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "MCP profile %q exposes %d tool(s):\n",
					profile, len(srv.Tools()))
				for _, t := range srv.Tools() {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", t)
				}
				return nil
			}

			// Load what many tools share (the symbol index, the graph, the
			// recent history) beside the server, as studio and the UI hub
			// do, so the first tool call does not pay seconds for it on a
			// large index. Nothing waits for it: the handshake is answered
			// at once, and a call that arrives first loads what it needs
			// itself. The deferred stop runs before closeServer (deferred
			// above), so the warm-up never reads a closed index. A project
			// with no index has nothing to warm.
			if !pending {
				defer startServePrewarm(ctx, srv)()
			}

			addr, reloads := httpAddr, ""
			if addr == "" {
				addr = "stdio"
			}
			if httpAddr != "" && tokensFile != "" {
				reloads = "tokens file"
			}
			defer registerProcess(g, "serve", addr, reloads)()

			if httpAddr != "" && tokensFile != "" {
				// Several named, scoped tokens instead of one. No token is
				// generated and none is read from the environment.
				return serveTeam(ctx, cmd, g, srv, httpServeOptions{
					Addr:         httpAddr,
					AllowRemote:  allowRemote,
					AllowedHosts: allowedHosts,
					Stateless:    stateless,
					AuditReady:   gate.Ready,
					Ready:        indexFreshness(dbPath),
				}, tokensFile)
			}

			if httpAddr != "" {
				tokenPath := filepath.Join(filepath.Dir(dbPath), "mcp-token")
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
				g.Log().Info("serving MCP over HTTP",
					"project", cfg.ProjectName,
					"profile", string(profile),
					"tools", len(srv.Tools()))
				// The REST API rides on the same listener. It calls the tools
				// through an in-process client, so it is the MCP surface in a
				// different envelope and not a second implementation.
				inv, err := srv.NewInvoker(ctx, "rest")
				if err != nil {
					return err
				}
				defer func() { _ = inv.Close() }()
				api := restapi.Handler(inv, restapi.Info{
					Project: cfg.ProjectName,
					Version: Version,
					Profile: string(profile),
				})
				var pathToken, pathTokenFile string
				if allowPathTokenRemote {
					if pathToken, err = newPathToken(); err != nil {
						return err
					}
					pathTokenFile = filepath.Join(filepath.Dir(dbPath), "mcp-path-token")
					if err := writeTokenFile(pathTokenFile, pathToken); err != nil {
						return err
					}
				}
				return serveHTTP(ctx, srv.SDK(), api, httpServeOptions{
					Addr:          httpAddr,
					AllowRemote:   allowRemote,
					AllowedHosts:  allowedHosts,
					Token:         token,
					PathToken:     pathToken,
					PathTokenFile: pathTokenFile,
					Stateless:     stateless,
					AuditReady:    gate.Ready,
					Ready:         indexFreshness(dbPath),
				}, g.Log(), cmd.ErrOrStderr(), tokenFrom)
			}

			// Logs go to stderr; stdout is the MCP transport and any stray
			// write to it corrupts the protocol stream.
			g.Log().Info("serving MCP on stdio",
				"project", cfg.ProjectName,
				"profile", string(profile),
				"tools", len(srv.Tools()))

			// IOTransport rather than StdioTransport, so the client's stream
			// passes through a filter first. The SDK treats an unparseable line
			// as a fatal transport error, which meant one stray line from a
			// client — a debug print, a truncated write — ended the session and
			// every request after it went unanswered. See jsonLineFilter.
			sess := newStdioSession(os.Stdout)
			transport := &sdk.IOTransport{
				Reader: io.NopCloser(newSessionFilter(os.Stdin, sess, g.Log())),
				Writer: nopWriteCloser{sess.Writer()},
			}
			runCtx, stopWatch := exitWhenParentDies(ctx, parentPollInterval)
			defer stopWatch()
			// Protocol sessions only: an in-process caller owns its context.
			srv.SDK().AddReceivingMiddleware(cancelOnShutdown(runCtx))
			if err := runStdioSession(runCtx, func(c context.Context) error { return srv.Run(c, transport) }, sess, shutdownGrace); err != nil {
				if errors.Is(err, context.Canceled) {
					return nil
				}
				// A client hanging up is how an MCP session ENDS, not how it
				// fails. Reporting EOF as an error meant `graphlume serve` exited
				// 1 on every normal disconnect, which turns a supervisor's
				// restart-on-failure into a restart loop and makes a real
				// failure indistinguishable from a client closing its pipe.
				if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "EOF") {
					g.Log().Info("MCP client disconnected; session ended")
					return nil
				}
				return fmt.Errorf("mcp server: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&listTools, "list-tools", false, "print the exposed tools and exit")
	cmd.Flags().BoolVar(&watchTree, "watch", false, "keep the index current while serving, as 'graphlume watch' does")
	cmd.Flags().BoolVar(&checkEdits, "check-edits", true,
		"before every answer, re-index files changed in the working tree since the last check (at most every few seconds)")
	cmd.Flags().StringVar(&httpAddr, "http", "", "serve MCP over Streamable HTTP on host:port instead of stdio (e.g. 127.0.0.1:7788)")
	cmd.Flags().BoolVar(&allowRemote, "allow-remote", false, "with --http, allow listening on a non-loopback address")
	cmd.Flags().StringSliceVar(&allowedHosts, "allowed-host", nil, "with --http, also accept this Host/Origin hostname (repeatable), e.g. a tunnel's hostname")
	cmd.Flags().BoolVar(&allowPathTokenRemote, "allow-path-token-remote", false,
		"with --http, answer /mcp/<path token> for requests through a tunnel or proxy; the path token is new each run, separate from the bearer token, and written to .graphlume/mcp-path-token")
	cmd.Flags().BoolVar(&allowAnyRoot, "allow-any-root", false,
		"let a tool's root argument name any registered repository, not only this project's worktrees and the checkouts inside it (default: serve.allow_any_root in user config, else off)")
	cmd.Flags().StringVar(&auditLog, "audit-log", "", "append one JSON line per tool call to this file (default: $"+auditLogEnv+"); records the call, never the answer")
	cmd.Flags().BoolVar(&stateless, "stateless", false,
		"with --http, keep no sessions, so clients can negotiate MCP 2026-07-28 (default: serve.stateless in user config, else stateful)")
	cmd.Flags().BoolVar(&reuseToken, "reuse-token", false,
		"with --http, reuse an existing .graphlume/mcp-token across restarts instead of generating a new one")
	cmd.Flags().StringVar(&tokensFile, "tokens-file", "", "with --http, accept the named, scoped tokens in this file instead of one token (see 'serve create-token')")
	addProfileFlag(cmd, &profileFlag, "")
	cmd.Flags().BoolVar(&allowEdits, "allow-edits", false,
		"list the graphlume_edit tool (replace_body, insert_after, safe_delete) so edits can write to disk (otherwise it is not offered)")
	cmd.Flags().BoolVar(&readOnly, "read-only", false,
		"never list the graphlume_edit tool and mark every tool read-only; wins over --allow-edits")
	cmd.Flags().StringVar(&toolProfile, "tool-profile", "", devmcp.ToolProfileFlagUsage)
	cmd.Flags().StringVar(&estateFile, "estate", "",
		"serve the estate tool (full profile) over the members in this estate file (YAML: members: [{name, index}])")
	cmd.Flags().BoolVar(&serveAllRepos, "all", false,
		"with --http, serve every repository in the registry, each at /r/<id>/mcp and /r/<id>/api/v1, opened when first asked")
	cmd.Flags().BoolVar(&syncRepos, "sync", false,
		"with --all or --repos, fetch each repository every sync.interval and on a push webhook at /hooks/sync/<id> (signed with "+syncSecretEnv+"), and swap in its updated index")
	cmd.Flags().BoolVar(&githubApp, "github-app", false,
		"with --all or --repos, answer a GitHub App's pull-request webhooks at /hooks/github-app with a check run holding the pr-impact verdict (credentials from "+githubAppIDEnv+", "+githubAppKeyEnv+" and "+githubAppSecretEnv+")")
	cmd.Flags().BoolVar(&shared, "shared", false,
		"relay this stdio client to one server per user on ~/.graphlume/run/serve.sock, starting it when none answers")
	cmd.Flags().BoolVar(&sharedDaemon, "shared-daemon", false, "run the shared server itself (started by --shared)")
	cmd.Flags().StringVar(&sharedSocket, "shared-socket", "", "with --shared, the socket of the shared server (default ~/.graphlume/run/serve.sock)")
	_ = cmd.Flags().MarkHidden("shared-daemon")
	_ = cmd.Flags().MarkHidden("shared-socket")
	cmd.Flags().StringVar(&reposFile, "repos", "",
		"with --http, serve the repositories listed in this file (one registry id or repository root per line) as --all does")
	cmd.AddCommand(newServeCreateTokenCmd(g))
	cmd.AddCommand(newServeListTokensCmd(g), newServeRevokeTokenCmd(g))
	addWorkspaceFlag(cmd, g)
	return cmd
}

// serveSessionMode is what a session is for this server's calls.
func serveSessionMode(httpAddr string, stateless bool) devmcp.SessionMode {
	switch {
	case httpAddr == "":
		return devmcp.SessionModeStdio
	case stateless:
		return devmcp.SessionModeStateless
	default:
		return devmcp.SessionModeHTTP
	}
}

// nopWriteCloser adapts stdout to the io.WriteCloser IOTransport wants without
// letting the SDK close the process's own stdout on shutdown.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
