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
	"unicode"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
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
// An index that is there and will not open (made by a newer or an older
// graphlume, not built on this machine, locked) is treated the same way: a
// launched server starts and gives the reason in every answer, the other two
// exit with it (openServe). Any other failure to start still exits.
//
// Nothing is indexed implicitly and nothing is written to the project: the
// user did not ask for either. The placeholder schema lives in a temporary
// directory that is removed on exit.
//
// THE AUDIT LOG. A call made before the index exists is a call an agent made,
// and the log is the record of those. But the log a project names is usually
// .graphlume/audit.jsonl, and opening it would create .graphlume/ in a project
// nobody initialised. So each such call's record (outcome no_index) is kept in
// memory and written, oldest first and before any later line, when the log's
// directory exists: at once when it already does (an absolute path elsewhere),
// otherwise when the index appears, and at exit if it has appeared by then.
// A server that ends with the directory still absent says how many records it
// could not write.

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

// indexOpenError marks a failure to open the index itself, apart from every
// other reason a server does not start (an estate file or an audit log it
// must have), which must still stop it.
type indexOpenError struct{ err error }

func (e *indexOpenError) Error() string { return e.err.Error() }
func (e *indexOpenError) Unwrap() error { return e.err }

// openServe opens the server for a project whose index exists. When that
// index will not open and launched says a client started this process, it
// returns a pending server, which answers with the reason and starts
// answering from the index once it opens.
func openServe(ctx context.Context, g *Global, opts agentServerOptions, launched bool) (srv *devmcp.Server, stop func(), pending bool, err error) {
	srv, stop, err = openAgentServer(ctx, g, opts)
	var openErr *indexOpenError
	if err == nil || !launched || !errors.As(err, &openErr) {
		return srv, stop, false, err
	}
	g.Log().Warn("the index could not be opened; serving anyway so the client sees a running server. "+
		"Every tool call will answer with the reason", "index", g.DBPath(), "error", err)
	srv, stop, err = openPendingAgentServer(ctx, g, opts)
	return srv, stop, err == nil, err
}

// pendingServer is a tool server for a project with no index yet, or with one
// that does not open.
type pendingServer struct {
	g    *Global
	opts agentServerOptions
	ctx  context.Context
	root string // absolute project root, as the user must cd to it
	db   string // where the index will be

	// unopened: the index was there at start-up and did not open.
	unopened bool
	// pinned: --project was given, so no client root can change the project.
	pinned bool
	// base marks a server that began on an existing index: its own tools
	// answer for baseRoot, and this type only steps in when a client root
	// names another project.
	base     bool
	baseRoot string
	baseProj string
	baseCfg  config.Config

	// discovering counts rounds of asking the client for its roots still
	// running; discoverStop ends them when the server is released.
	discovering  sync.WaitGroup
	discoverCtx  context.Context
	discoverStop context.CancelFunc

	mu           sync.Mutex
	rootsChecked bool
	// rootsAsking is closed when the round of asking for roots in progress
	// ends; nil when none is, so concurrent calls share one round.
	rootsAsking chan struct{}
	// rootsStale: the client said its roots changed during the round.
	rootsStale bool
	// released: the server is closing, so no new round starts.
	released bool
	retired  []func() // servers for a root the client has since left
	roots    []string // every project folder the client opened
	others   map[string]*liveRoot
	live     *devmcp.Invoker // the real server, once an index exists
	liveStop func()
	// liveErr is why an index file that now exists could not be opened, kept
	// so the answer can say so; retried no more often than retryAfter.
	liveErr    error
	retryAfter time.Time

	// placeholder is the server that lists the tools while there is no index;
	// it names the session and client in the record of a call made then.
	placeholder *devmcp.Server
	// auditing: this server keeps an audit log of its own (a flag or the
	// environment names one, and no caller records its calls instead).
	auditing bool
	// unwritten are the records of calls made before the log could be
	// opened, oldest first, at most maxUnwrittenAudit; unwrittenLost counts
	// those past that.
	unwritten     []devmcp.AuditEvent
	unwrittenLost int
	// auditLog is the log this type opened, with the file it is in and what
	// closes it; nil until its directory exists.
	auditLog   *devmcp.AuditLog
	auditFile  string
	auditClose func()
}

// maxUnwrittenAudit bounds the records kept in memory for a log that cannot
// be opened yet. An agent told "no index" does not keep asking; a client that
// does must not grow the server without bound.
const maxUnwrittenAudit = 4096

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
		Roots:       opts.RootsView.depsFunc(),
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
	// The server opened when an index appears is this conversation still.
	opts.StdioSession = srv.StdioSession()
	p := &pendingServer{g: g, opts: opts, ctx: ctx, root: root, db: g.DBPath(), pinned: g.Project != "", placeholder: srv,
		auditing: !opts.NoAudit && opts.Audit == nil && auditLogPath(cfg, opts.AuditPath) != ""}
	if _, err := os.Stat(p.db); err == nil {
		p.unopened = true
	}
	opts.RootsView.set(p.rootInfos)
	srv.AddReceivingMiddleware(p.middleware)

	cleanup := func() {
		p.release()
		_ = db.Close()
		_ = os.RemoveAll(tmp)
	}
	return srv, cleanup, nil
}

// release closes the real server and every one retired from a root change.
func (p *pendingServer) release() {
	p.stopDiscovery()
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.closeAuditLocked()
	if p.liveStop != nil {
		_ = p.live.Close()
		p.liveStop()
		p.live, p.liveStop = nil, nil
	}
	for _, f := range p.retired {
		f()
	}
	p.retired = nil
	for k, o := range p.others {
		if o.inv != nil {
			_ = o.inv.Close()
			o.stop()
		}
		delete(p.others, k)
	}
}

// attachRootRouting lets a server that began on an existing index follow the
// client's roots as well. The index found from the working directory is a
// guess; a root the client names is not, so a root wins, and one that changes
// mid-session moves the answers with it. Calls go to srv's own tools until a
// root names a different project.
func attachRootRouting(ctx context.Context, g *Global, srv *devmcp.Server, opts agentServerOptions, closeSrv func()) func() {
	root := g.Config().RepoRoot
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	p := &pendingServer{
		g: g, opts: opts, ctx: ctx, root: root, db: g.DBPath(), pinned: g.Project != "",
		base: true, baseRoot: root, baseProj: g.Project, baseCfg: g.Config(),
	}
	opts.RootsView.set(p.rootInfos)
	srv.AddReceivingMiddleware(p.middleware)
	return func() {
		p.release()
		closeSrv()
	}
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
//
// Double quotes still let some characters act, and a folder's name can come
// from a clone. A POSIX path holding one is single-quoted. No quoting of a
// Windows path is safe in both of its shells, so there the folder is left for
// the reader to fill in from the line that names it.
func cdTarget(path string) string {
	if strings.HasPrefix(path, "/") {
		if strings.ContainsAny(path, "$`\"\\!|<>*?#") || strings.ContainsFunc(path, unicode.IsControl) {
			return shellQuote(path)
		}
	} else if strings.ContainsAny(path, "$`%\"\u201c\u201d\u201e") || // PowerShell ends a string at a curly quote too
		strings.ContainsFunc(path, unicode.IsControl) {
		return `"<the project folder>"`
	}
	if !strings.ContainsAny(path, " \t&()[]{}^=;!'+,`~") {
		return path
	}
	return `"` + path + `"`
}

// noIndexInstructions is the same text in every project.
const noIndexInstructions = "STATE AT START-UP: this project had no index, so every tool answers with the commands that " +
	"build one until it exists (graphlume init, graphlume index, graphlume resolve). Once it exists the tools answer " +
	"normally without a restart.\n\n"

// unopenedInstructions is noIndexInstructions for an index that did not open.
const unopenedInstructions = "STATE AT START-UP: this project's index could not be opened, so every tool answers with the " +
	"reason and the fix until it can be.\n\n"

// outsideInstructions is noIndexInstructions for a server started in a folder
// that is no project: the home directory or the filesystem root. Naming the
// commands that build an index there sent agents to run them in it.
const outsideInstructions = "STATE AT START-UP: GraphLume was started outside any project, so no index was looked for. " +
	"A workspace the client names is answered from its own index; until then every tool answers with how to start " +
	"GraphLume in the project. Do not build an index in the folder it was started in.\n\n"

const noIndexSummary = "UNKNOWN — GraphLume is running, but this project has no index yet, so no tool can answer."

// absent is the answer to a tool call while there is no index: what is wrong,
// what to run, where, and what happens next. openErr is why an index that is
// there could not be opened, which is another answer (unreadable).
func (p *pendingServer) absent(openErr error) *sdk.CallToolResult {
	root, db := p.location()
	if err := refuseBroadRoot(root); err != nil || p.inNoProject(root) {
		return p.startedOutside(root)
	}
	if openErr != nil {
		if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
			return unreadable(root, db, openErr)
		}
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

// unreadable is the answer when the index is there and will not open. The
// commands that build one are left out: they cannot help, and for an index a
// newer build wrote they would send the user to replace one that is fine.
func unreadable(root, db string, openErr error) *sdk.CallToolResult {
	summary := "UNKNOWN — this project has an index, but GraphLume cannot answer from it."
	status := "unreadable"
	next := "Then ask again: this server tries the index again and does not need restarting."
	notes := []string{"Project: " + root, "Index: " + db, "Why: " + openErr.Error()}

	var newer *store.ErrSchemaNewer
	var outdated *store.ErrSchemaOutdated
	switch {
	case errors.As(openErr, &newer):
		summary = "UNKNOWN — this project's index was made by a newer graphlume than the one running, so no tool can answer."
		status = "newer"
		// The client's entry may launch another binary than the user's PATH
		// finds, so upgrading "graphlume" can leave this one as it is.
		running := "Running: graphlume " + Version
		if exe, err := ownExecutable(); err == nil {
			running += " at " + exe
		}
		notes = append(notes, running)
		next = "Upgrade that binary, or point the agent's server entry at a newer one, then restart the agent's GraphLume server. " +
			"If graphlume was upgraded while this server ran, only the restart is needed: quit the agent's application fully and open it again, as a new chat keeps the old server. " +
			"The index is fine: do not rebuild or delete it."
	case errors.As(openErr, &outdated):
		summary = "UNKNOWN — this project's index was made by an older graphlume and needs upgrading, so no tool can answer."
		status = "outdated"
		notes = append(notes, "Run in a terminal: cd "+cdTarget(root)+" && "+outdated.Fix())
	}
	notes = append(notes, next, "This answer says nothing about the code.")

	structured, _ := json.Marshal(devmcp.Response{Summary: summary, IndexStatus: status, Notes: notes})
	return &sdk.CallToolResult{
		Content:           []sdk.Content{&sdk.TextContent{Text: summary + "\n\n" + strings.Join(notes, "\n") + "\n"}},
		StructuredContent: json.RawMessage(structured),
	}
}

// liveInvoker returns the real server once an index exists, opening it on the
// first call that finds one. call is that call: its session names the client.
//
// On stdio this process holds one conversation, so the real server is asked
// as that conversation: it keeps the session id the placeholder had, records
// the calls as a protocol client's and does not send the same source twice. A
// server that is not a stdio one (`graphlume tool`, doctor) asks single
// questions, and stays a front end.
func (p *pendingServer) liveInvoker(call *sdk.CallToolRequest) (*devmcp.Invoker, error) {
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
	// The index exists, so its directory does: the log can be opened without
	// creating anything in a project nobody initialised. The calls made
	// before go in first, and the real server records into the same log.
	opts := p.opts
	if p.auditing {
		log, err := p.auditLogLocked(true)
		if err != nil {
			p.liveErr, p.retryAfter = err, time.Now().Add(2*time.Second)
			return nil, err
		}
		opts.Audit = log
	}
	srv, stop, err := openAgentServer(p.ctx, p.g, opts)
	if err != nil {
		p.liveErr, p.retryAfter = err, time.Now().Add(2*time.Second)
		return nil, err
	}
	var inv *devmcp.Invoker
	if p.opts.SessionMode == devmcp.SessionModeStdio {
		var client *sdk.Implementation
		if call != nil && call.Session != nil {
			if init := call.Session.InitializeParams(); init != nil {
				client = init.ClientInfo
			}
		}
		inv, err = srv.NewConversationInvoker(p.ctx, client)
	} else {
		inv, err = srv.NewInvoker(p.ctx, "stdio")
	}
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

// rootsRetryDelays are the waits before each new request for the client's
// roots when one was not answered: a client that has just started often is
// not ready for it yet. A variable so a test need not wait seconds.
var rootsRetryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}

// rootsAskTimeout bounds one request for the roots.
var rootsAskTimeout = 500 * time.Millisecond

// rootsCallWait is how long a tool call waits for the client's roots before it
// answers with what is already known (the working directory's project, or what
// to run). Asking goes on behind the call through the whole retry schedule, so
// a client that answers late still moves the next call to its root; only the
// call no longer waits for that. A client that answers at once, or after a
// quick retry, is still answered for its root on the first call.
const rootsCallWait = 750 * time.Millisecond

// resolveRootFromSession asks the client for its roots whenever it advertises
// them, and binds the server to the one that names a project. A root the
// client names beats the working directory's guess. Unless --project was
// given, an answer is kept until the client says its roots changed
// (notifications/roots/list_changed), which asks again.
//
// The asking runs on its own goroutine, one round at a time; the call that
// starts a round waits for it no longer than rootsCallWait, and a call made
// while one is running does not wait.
func (p *pendingServer) resolveRootFromSession(ctx context.Context, call *sdk.CallToolRequest) {
	if call == nil || call.Session == nil || p.pinned {
		return
	}
	p.mu.Lock()
	if p.rootsChecked {
		p.mu.Unlock()
		return
	}
	done := p.rootsAsking
	started := done == nil
	if done == nil && p.released {
		p.mu.Unlock()
		return
	}
	if done == nil {
		caps := call.ClientCapabilities()
		if caps == nil || (caps.RootsV2 == nil && !caps.Roots.ListChanged) { //nolint:staticcheck // SA1019: see below; clients on earlier protocol versions still send roots
			p.rootsChecked = true
			p.mu.Unlock()
			return
		}
		if p.discoverCtx == nil {
			p.discoverCtx, p.discoverStop = context.WithCancel(p.ctx)
		}
		done = make(chan struct{})
		p.rootsAsking, p.rootsStale = done, false
		p.discovering.Add(1)
		go p.discoverRoots(p.discoverCtx, call.Session, done)
	}
	p.mu.Unlock()
	if !started {
		// Another call started this round and waits for it; this one
		// answers with what is known now.
		return
	}
	wait := time.NewTimer(rootsCallWait)
	defer wait.Stop()
	select {
	case <-done:
	case <-wait.C:
	case <-ctx.Done():
	}
}

// discoverRoots is one round of asking the client for its roots, retried on
// rootsRetryDelays until answered. It binds the server before closing done, so
// a call waiting on done is answered for the root.
func (p *pendingServer) discoverRoots(ctx context.Context, session *sdk.ServerSession, done chan struct{}) {
	defer p.discovering.Done()
	var uris []string
	defer func() {
		p.mu.Lock()
		// A list_changed that arrived during the round asks again on the
		// next call: this answer may be from before the change.
		p.rootsChecked = !p.rootsStale && ctx.Err() == nil
		p.rootsAsking = nil
		p.mu.Unlock()
		close(done)
	}()
	// Roots are deprecated from protocol 2026-07-28 (SEP-2577) but remain the
	// only way an agent that started us outside its workspace says where that
	// workspace is; clients on earlier protocol versions still send them.
	for i := 0; ; i++ {
		rctx, cancel := context.WithTimeout(ctx, rootsAskTimeout)
		r, err := session.ListRoots(rctx, &sdk.ListRootsParams{}) //nolint:staticcheck // SA1019: see above
		cancel()
		if err == nil && r != nil {
			uris = make([]string, 0, len(r.Roots))
			for _, root := range r.Roots {
				if root != nil {
					uris = append(uris, root.URI)
				}
			}
			break
		}
		var rpcErr *jsonrpc.Error
		if errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound {
			// The client says it has no roots: asking again will not change
			// that, until it says its roots changed.
			return
		}
		if i >= len(rootsRetryDelays) || ctx.Err() != nil {
			// Never answered: the working directory decides, until the
			// client says its roots changed.
			return
		}
		select {
		case <-time.After(rootsRetryDelays[i]):
		case <-ctx.Done():
			return
		}
	}
	p.setRoots(uris)
	if picked := pickWorkspaceRoot(uris); picked != "" {
		p.bindRoot(picked)
	} else {
		p.bindBase()
	}
}

// stopDiscovery ends a round of asking for roots and waits for it, so nothing
// is bound after the server is released.
func (p *pendingServer) stopDiscovery() {
	p.mu.Lock()
	p.released = true
	stop := p.discoverStop
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	p.discovering.Wait()
}

// rootsChanged makes the next call ask for the roots again.
func (p *pendingServer) rootsChanged() {
	p.mu.Lock()
	p.rootsChecked = false
	if p.rootsAsking != nil {
		p.rootsStale = true
	}
	p.mu.Unlock()
}

// bindRoot points the server at a project the client named.
func (p *pendingServer) bindRoot(picked string) {
	p.mu.Lock()
	same := p.root == picked
	p.mu.Unlock()
	if same {
		return
	}
	cfg, err := config.Load(picked)
	if err != nil {
		return
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = filepath.Base(picked)
	}
	p.rebind(picked, picked, cfg)
	p.g.Log().Info("bound MCP server to client workspace root", "root", picked)
}

// bindBase goes back to where the server began, when the client no longer
// names a usable root.
func (p *pendingServer) bindBase() {
	if !p.base {
		return
	}
	p.mu.Lock()
	same := p.root == p.baseRoot
	p.mu.Unlock()
	if !same {
		p.rebind(p.baseProj, p.baseRoot, p.baseCfg)
	}
}

func (p *pendingServer) rebind(project, root string, cfg config.Config) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.g.Project = project
	p.g.cfg = cfg
	p.root = root
	p.db = projectIndexPath(root)
	if p.live != nil {
		// A call may still be using it: close it with the server, not now.
		live, stop := p.live, p.liveStop
		p.retired = append(p.retired, func() { _ = live.Close(); stop() })
		p.live, p.liveStop = nil, nil
	}
	p.liveErr = nil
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
		// A client on protocol 2026-07-28 or later connects with
		// server/discover, an earlier one with initialize.
		if method == "initialize" || method == "server/discover" {
			res, err := next(ctx, method, req)
			if err != nil || p.base {
				return res, err
			}
			// No path: instructions are part of what an agent is sent before
			// its first question, and the answer to any tool call names the
			// project and what to do.
			state := noIndexInstructions
			if p.unopened {
				state = unopenedInstructions
			}
			if root, _ := p.location(); refuseBroadRoot(root) != nil || p.inNoProject(root) {
				state = outsideInstructions
			}
			switch r := res.(type) {
			case *sdk.InitializeResult:
				if r != nil {
					r.Instructions = state + r.Instructions
				}
			case *sdk.DiscoverResult:
				if r != nil {
					r.Instructions = state + r.Instructions
				}
			}
			return res, nil
		}
		if method == "notifications/roots/list_changed" {
			p.rootsChanged()
			return next(ctx, method, req)
		}
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		call, ok := req.(*sdk.CallToolRequest)
		if !ok || call.Params == nil {
			return next(ctx, method, req)
		}

		p.resolveRootFromSession(ctx, call)
		if target, answer := p.projectTarget(call.Params.Arguments); answer != nil {
			return answer, nil
		} else if target != "" {
			return p.routeTo(ctx, target, call), nil
		}
		if p.base {
			p.mu.Lock()
			onBase := p.root == p.baseRoot
			p.mu.Unlock()
			if onBase {
				return next(ctx, method, req)
			}
		}

		inv, openErr := p.liveInvoker(call)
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
		// in the session's usage, then replace its answer. A name that is not
		// a tool stays the protocol error it is. The placeholder has no audit
		// log (opening the project's would create .graphlume/); the call is
		// recorded here, as answered with "no index" (auditAbsent).
		started := time.Now()
		if p.base {
			return p.auditAbsent(call, started, p.absent(openErr)), nil // next would answer for the other project
		}
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		return p.auditAbsent(call, started, p.absent(openErr)), nil
	}
}

// auditAbsent records a call answered with "no index" and returns the answer.
// The record is written at once when the log's directory exists, and kept in
// memory until it does otherwise.
func (p *pendingServer) auditAbsent(call *sdk.CallToolRequest, started time.Time, answer *sdk.CallToolResult) *sdk.CallToolResult {
	if !p.auditing || p.placeholder == nil {
		return answer
	}
	ev := p.placeholder.UnansweredEvent(call, started, time.Since(started), devmcp.OutcomeNoIndex, answer)
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.unwritten) >= maxUnwrittenAudit {
		p.unwrittenLost++
		return answer
	}
	p.unwritten = append(p.unwritten, ev)
	_, _ = p.auditLogLocked(false) // writes what is kept when the log can be opened
	return answer
}

// auditLogLocked is the audit log of the project the server answers for now,
// opened on first use, with every record kept in memory written to it first.
// Unless create is set it opens nothing whose directory does not exist yet,
// and then returns nil: the directory is the project's .graphlume, which only
// `graphlume init` makes. p.mu is held.
func (p *pendingServer) auditLogLocked(create bool) (*devmcp.AuditLog, error) {
	cfg := p.g.Config()
	path := auditLogPath(cfg, p.opts.AuditPath)
	if path == "" {
		return nil, nil
	}
	if p.auditLog != nil && p.auditFile != path {
		// The client moved to another project, and the log is that
		// project's. A live server may still record into the old one, so it
		// closes with the server.
		p.retired = append(p.retired, p.auditClose)
		p.auditLog, p.auditClose = nil, nil
	}
	if p.auditLog == nil {
		if !create {
			if fi, err := os.Stat(filepath.Dir(path)); err != nil || !fi.IsDir() {
				return nil, nil //nolint:nilerr // no folder yet: no log until one is asked for
			}
		}
		log, closeLog, err := openAuditLog(p.g, cfg, p.opts.AuditPath, p.opts.AuditGate)
		if err != nil || log == nil {
			return nil, err
		}
		p.auditLog, p.auditFile, p.auditClose = log, path, closeLog
	}
	for _, ev := range p.unwritten {
		p.auditLog.Record(ev)
	}
	if p.unwrittenLost > 0 {
		p.g.Log().Warn("audit log: calls made before the index existed were not recorded, past the number kept in memory",
			"lost", p.unwrittenLost, "kept", maxUnwrittenAudit)
	}
	p.unwritten, p.unwrittenLost = nil, 0
	return p.auditLog, nil
}

// closeAuditLocked writes what can be written and closes the log. p.mu is
// held, and every server that records into the log has been closed.
func (p *pendingServer) closeAuditLocked() {
	if p.auditing && len(p.unwritten) > 0 {
		_, _ = p.auditLogLocked(false)
	}
	if n := len(p.unwritten) + p.unwrittenLost; n > 0 {
		p.g.Log().Warn("audit log: calls made before the index existed were not recorded; the log's directory was never created, and this server does not create it",
			"calls", n, "log", auditLogPath(p.g.Config(), p.opts.AuditPath))
		p.unwritten, p.unwrittenLost = nil, 0
	}
	if p.auditClose != nil {
		p.auditClose()
		p.auditLog, p.auditClose = nil, nil
	}
}

// inNoProject is holdsNoProject for a folder nobody named: one given by
// --project is the project, whatever it holds yet.
func (p *pendingServer) inNoProject(root string) bool {
	p.mu.Lock()
	named := p.g.Project != ""
	p.mu.Unlock()
	return !named && holdsNoProject(root)
}

// holdsNoProject reports whether root is a folder in no repository with
// nothing in it to index. An agent host starts servers in a folder of its own
// (~/.grok/agent-host-daemon/daemon-cwd), and the answer told the agent to
// build an index there.
func holdsNoProject(root string) bool {
	if !outsideAnyRepository(root) {
		return false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			return false
		}
	}
	return true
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
		"Start the agent in the project's folder (the entries 'graphlume install' writes rely on that), or give GraphLume's server entry --project <the project's path>. " +
			"In Cursor, run 'graphlume install --local --client cursor' in the project: it writes .cursor/mcp.json, which names the project.",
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
