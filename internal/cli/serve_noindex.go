package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serving a project that has no index.
//
// `graphlume serve` exited with "no index at ... run 'graphlume init' and
// 'graphlume index' first" when the project had never been indexed. In a
// terminal that is the right answer: the person who typed the command reads
// it. An MCP client that LAUNCHES the server (Claude Desktop through the .mcpb
// bundle, an editor, any agent) never shows it. The client sees a process that
// died during start-up and reports "server disconnected", and the one sentence
// that says what to do is in a log file the user does not know exists.
//
// WHAT WAS CHOSEN.
//
//	Launched by a client     Start anyway. Every tool is listed, and every
//	(stdio, stdin a pipe)    call is answered with what to run and in which
//	                         directory. When the index appears the same
//	                         server starts answering from it: no restart.
//
//	Typed in a terminal      Exit non-zero with the message, as before. A
//	(stdio, stdin a tty)     server waiting on a terminal for JSON-RPC nobody
//	                         will type helps no one.
//
//	--http                   Exit non-zero with the message, as before. It is
//	                         started by a person, who sees it, and a listener
//	                         that hands out a token for an index that does not
//	                         exist is a worse thing to leave running than
//	                         nothing.
//
// Nothing is indexed implicitly and nothing is written to the project: the
// user did not ask for either. The placeholder schema lives in a temporary
// directory that is removed on exit.

// stdinIsTerminal reports whether standard input is an interactive terminal,
// which is how a person running `graphlume serve` by hand is told apart from
// a client that launched it over a pipe.
func stdinIsTerminal() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// serveWithoutIndex is the decision in the table above.
func serveWithoutIndex(http, terminal bool) bool { return !http && !terminal }

// pendingServer is a tool server for a project with no index yet.
type pendingServer struct {
	g    *Global
	opts agentServerOptions
	ctx  context.Context
	root string // absolute project root, as the user must cd to it
	db   string // where the index will be

	mu           sync.Mutex
	rootsChecked bool
	live         *devmcp.Invoker // the real server, once an index exists
	liveStop     func()
	// liveErr is why an index file that now exists could not be opened, kept
	// so the answer can say so; retried no more often than retryAfter.
	liveErr    error
	retryAfter time.Time
}

// openPendingAgentServer builds a tool server over an empty schema, so the
// client can list the tools it will have, and makes every call answer with
// what to run. The returned function releases everything, including the real
// server if one was opened later.
func openPendingAgentServer(ctx context.Context, g *Global, opts agentServerOptions) (*devmcp.Server, func(), error) {
	cfg := g.Config()
	if opts.Profile != "" {
		if !opts.Profile.Valid() {
			return nil, nil, fmt.Errorf("--profile %q: want minimal, standard, full, compact or frontdoor", opts.Profile)
		}
		cfg.MCPProfile = opts.Profile
	}

	// A schema with no run in it. In a temporary directory, never in the
	// project: creating .graphlume/ is `graphlume init`, which nobody ran.
	tmp, err := os.MkdirTemp("", "graphlume-noindex-")
	if err != nil {
		return nil, nil, fmt.Errorf("prepare a placeholder schema: %w", err)
	}
	db, err := openPlaceholder(ctx, filepath.Join(tmp, IndexFile))
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, nil, fmt.Errorf("prepare a placeholder schema: %w", err)
	}

	// The tools a server has depend on these two being there, and a client
	// keeps the list it is sent first: without them a session that began
	// before the index existed never saw the report tools. Neither runs here;
	// the middleware answers every call.
	deps := devmcp.Deps{
		Registry:    registry.New(db),
		Graph:       graph.New(db, graph.WithCSR()),
		Config:      cfg,
		Judgeable:   bindsReferences,
		SessionMode: opts.SessionMode,
		Reports:     newReportRunner(cfg.RepoRoot),
	}
	estate, err := openServeEstate(cfg, opts.Estate)
	if err != nil {
		_ = db.Close()
		_ = os.RemoveAll(tmp)
		return nil, nil, err
	}
	if estate != nil {
		deps.Estate = estate
	}
	srv, err := devmcp.New(deps)
	if err != nil {
		_ = db.Close()
		_ = os.RemoveAll(tmp)
		return nil, nil, err
	}

	root := cfg.RepoRoot
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	p := &pendingServer{g: g, opts: opts, ctx: ctx, root: root, db: g.DBPath()}
	srv.SDK().AddReceivingMiddleware(p.middleware)

	cleanup := func() {
		p.mu.Lock()
		if p.liveStop != nil {
			_ = p.live.Close()
			p.liveStop()
		}
		p.mu.Unlock()
		_ = db.Close()
		_ = os.RemoveAll(tmp)
	}
	return srv, cleanup, nil
}

func (p *pendingServer) location() (root, db string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.root, p.db
}

// steps are the commands that build an index, in the directory to run them in.
func (p *pendingServer) steps() []string {
	root, _ := p.location()
	return []string{
		"cd " + cdTarget(root),
		"graphlume init",
		"graphlume index",
		"graphlume resolve",
	}
}

// cdTarget renders the project root for a `cd` a person will paste. Double
// quotes, and only when the path needs them: they mean the same thing to a
// POSIX shell, PowerShell and cmd.exe, which single quotes do not.
func cdTarget(path string) string {
	if !strings.ContainsAny(path, " \t&()[]{}^=;!'+,`~") {
		return path
	}
	return `"` + path + `"`
}

// noIndexInstructions is the same text in every project.
const noIndexInstructions = "STATE AT START-UP: this project had no index, so every tool answers with the commands that " +
	"build one until it exists (graphlume init, graphlume index, graphlume resolve). Once it exists the tools answer " +
	"normally without a restart.\n\n"

const noIndexSummary = "GraphLume is running, but this project has no index yet, so no tool can answer."

// absent is the answer to a tool call while there is no index: what is wrong,
// what to run, where, and what happens next.
func (p *pendingServer) absent(openErr error) *sdk.CallToolResult {
	root, db := p.location()
	if err := refuseBroadRoot(root); err != nil {
		return p.startedOutside(root)
	}
	steps := p.steps()
	notes := []string{
		"Project: " + root,
		"Build the index by running these in a terminal: " + strings.Join(steps, " && "),
		"Then ask again. This server uses the index as soon as it exists and does not need restarting.",
		"GraphLume does not start indexing on its own: nothing has been read from this project yet, " +
			"and an empty answer here says nothing about the code.",
	}
	var text strings.Builder
	text.WriteString(noIndexSummary + "\n\n")
	text.WriteString("Project: " + root + "\n")
	text.WriteString("Run these in a terminal, then ask again:\n\n")
	for _, s := range steps {
		text.WriteString("  " + s + "\n")
	}
	text.WriteString("\nThis server uses the index as soon as it exists and does not need restarting. " +
		"GraphLume does not start indexing on its own, so nothing has been read from this project yet " +
		"and this answer says nothing about the code.\n")
	if openErr != nil {
		note := fmt.Sprintf("An index file now exists at %s but could not be opened: %v", db, openErr)
		notes = append(notes, note)
		text.WriteString("\n" + note + "\n")
	}

	// The same envelope every tool answer uses, so a client that reads
	// index_status sees "absent" here exactly as it would see "ready".
	structured, _ := json.Marshal(devmcp.Response{
		Summary:     noIndexSummary,
		IndexStatus: "absent",
		Notes:       notes,
	})
	return &sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: text.String()}},
		StructuredContent: json.RawMessage(structured),
	}
}

// liveInvoker returns the real server once an index exists, opening it on the
// first call that finds one.
func (p *pendingServer) liveInvoker() (*devmcp.Invoker, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.live != nil {
		return p.live, nil
	}
	if _, err := os.Stat(p.db); err != nil {
		return nil, nil //nolint:nilerr // no index yet is the state this type exists for, not a failure
	}
	// An index that exists and will not open (a schema this build does not
	// read, a file being written) is retried, but not on every call.
	if p.liveErr != nil && time.Now().Before(p.retryAfter) {
		return nil, p.liveErr
	}
	srv, stop, err := openAgentServer(p.ctx, p.g, p.opts)
	if err != nil {
		p.liveErr, p.retryAfter = err, time.Now().Add(2*time.Second)
		return nil, err
	}
	inv, err := srv.NewInvoker(p.ctx, "stdio")
	if err != nil {
		stop()
		p.liveErr, p.retryAfter = err, time.Now().Add(2*time.Second)
		return nil, err
	}
	p.live, p.liveStop, p.liveErr = inv, stop, nil
	p.g.Log().Info("an index now exists; answering from it", "index", p.db)
	return inv, nil
}

// Which project a server answers for.
//
// A server started without --project used to learn its workspace by asking
// the client for its roots. Roots are deprecated from MCP 2026-07-28
// (SEP-2577), a client on that version may not be sent a request at all, and a
// stateless server has no session to send one on. So the project comes from
// the first of these that names one:
//
//  1. --project, given by hand or pasted from `graphlume agent`.
//  2. The client's roots, for a client before 2026-07-28 that declares them.
//  3. The working directory, or the nearest folder above it with an index.
//     The entries `graphlume install` writes rely on this one: they name no
//     project on purpose (userLevelSpec), so one entry serves every project
//     the agent is started in.
//
// When none is a project folder (the working directory is the home folder or
// the filesystem root, as a desktop client's often is), every answer says so
// and names the fixes (startedOutside). It never guesses a folder.

// resolveRootFromSession queries MCP client roots when the server was started
// without --project (e.g. desktop clients spawning from "/"). The SDK refuses
// the request for a client on 2026-07-28, which leaves the working directory.
func (p *pendingServer) resolveRootFromSession(ctx context.Context, call *sdk.CallToolRequest) {
	if call == nil || call.Session == nil || p.g.Project != "" {
		return
	}
	p.mu.Lock()
	checked := p.rootsChecked
	p.rootsChecked = true
	p.mu.Unlock()
	if checked {
		return
	}
	if call.ClientCapabilities() == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	// Roots are deprecated from protocol 2026-07-28 (SEP-2577) but remain the
	// only way an agent that started us outside its workspace says where that
	// workspace is; clients on earlier protocol versions still send them.
	res, err := call.Session.ListRoots(rctx, &sdk.ListRootsParams{}) //nolint:staticcheck // SA1019: see above
	if err != nil || res == nil || len(res.Roots) == 0 {
		return
	}
	uris := make([]string, 0, len(res.Roots))
	for _, r := range res.Roots {
		if r != nil {
			uris = append(uris, r.URI)
		}
	}
	picked := pickWorkspaceRoot(uris)
	if picked == "" {
		return
	}
	cfg, err := config.Load(picked)
	if err != nil {
		return
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(picked)
	}
	p.mu.Lock()
	p.g.Project = picked
	p.g.cfg = cfg
	p.root = picked
	p.db = projectIndexPath(picked)
	p.mu.Unlock()
	p.g.Log().Info("bound MCP server to client workspace root", "root", picked)
}

func parseFileRootURI(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return ""
	}
	p := filepath.FromSlash(u.Path)
	// Windows file:///C:/path leaves a leading slash before drive letter.
	if len(p) >= 3 && p[0] == '\\' && p[2] == ':' {
		p = p[1:]
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	return abs
}

func pickWorkspaceRoot(rootURIs []string) string {
	var firstDir string
	for _, uri := range rootURIs {
		dir := parseFileRootURI(uri)
		if dir == "" || refuseBroadRoot(dir) != nil {
			// The filesystem root, the home folder or the folder holding
			// homes: never a project, whatever a client names.
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Stat(projectIndexPath(dir)); err == nil {
			return dir
		}
		if firstDir == "" {
			firstDir = dir
		}
	}
	return firstDir
}

// middleware answers tools/call. Everything else (initialize, tools/list)
// passes through to the placeholder server, which lists the real tool set.
func (p *pendingServer) middleware(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		if method == "initialize" {
			res, err := next(ctx, method, req)
			if init, ok := res.(*sdk.InitializeResult); ok && init != nil && err == nil {
				// No path: instructions are part of what an agent is sent
				// before its first question, and the answer to any tool call
				// names the project and the commands.
				init.Instructions = noIndexInstructions + init.Instructions
			}
			return res, err
		}
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		call, ok := req.(*sdk.CallToolRequest)
		if !ok || call.Params == nil {
			return next(ctx, method, req)
		}

		p.resolveRootFromSession(ctx, call)

		inv, openErr := p.liveInvoker()
		if inv != nil {
			res, err := inv.Call(ctx, call.Params.Name, call.Params.Arguments)
			if err != nil {
				if errors.Is(err, devmcp.ErrUnknownTool) {
					return next(ctx, method, req) // the SDK's own unknown-tool error
				}
				return nil, err
			}
			out := &sdk.CallToolResult{
				Content: []sdk.Content{&sdk.TextContent{Text: res.Text}},
				IsError: res.IsError,
			}
			if len(res.Structured) > 0 {
				out.StructuredContent = res.Structured
			}
			return out, nil
		}

		// Let the placeholder server handle the call first, so it is counted
		// and written to the audit log like any other, then replace its
		// answer. A name that is not a tool stays the protocol error it is.
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		return p.absent(openErr), nil
	}
}

const startedOutsideSummary = "GraphLume was started outside any project, so no tool can answer."

// startedOutside is the answer when the server's folder is the home
// directory or the filesystem root and the client named no indexed workspace.
// Telling an agent to build an index there sent it to index a whole home
// directory, or to rebuild a project's index from the wrong place.
func (p *pendingServer) startedOutside(root string) *sdk.CallToolResult {
	p.mu.Lock()
	flagged := p.g.Project != ""
	p.mu.Unlock()
	how := "No --project was given and the client named no workspace (clients on MCP 2026-07-28 cannot), " +
		"so the working directory was the only place left to look."
	if flagged {
		how = "--project names this folder, which is not a project folder."
	}
	notes := []string{
		"Started in: " + root + " (not a project folder)",
		how,
		"Start the agent in the project's folder (the entries 'graphlume install' writes rely on that), or give GraphLume's server entry --project <the project's path>.",
		"Do not build an index here. If the project already has one (graphlume status in its folder says so), nothing needs rebuilding.",
	}
	text := startedOutsideSummary + "\n\n" + strings.Join(notes, "\n") + "\n"
	structured, _ := json.Marshal(devmcp.Response{
		Summary:     startedOutsideSummary,
		IndexStatus: "absent",
		Notes:       notes,
	})
	return &sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: text}},
		StructuredContent: json.RawMessage(structured),
	}
}
