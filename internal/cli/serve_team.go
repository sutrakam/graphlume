package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/ratelimit"
	"github.com/sutrakam/graphlume/internal/restapi"

	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------- shared mode
//
// `graphlume serve --http ADDR --tokens-file FILE` serves one index to several
// people and bots. Each token in the file has a name and a scope; see
// teamtokens.go for the file and internal/mcp/scope.go for why a scope is a
// server of its own.
//
// What changes against the single-token server, and what does not:
//
//   - The Host allowlist, the Origin check, the loopback rule and /healthz are
//     the same code, run first, for every request.
//   - A token is accepted ONLY as `Authorization: Bearer`. The /mcp/<token>
//     path form is off. It exists for a client on your own machine that takes
//     nothing but a URL; a shared server sits behind a proxy, and a token in a
//     path is a token in that proxy's access log, readable by whoever runs it.
//   - GRAPHLUME_MCP_TOKEN is not consulted and no token is generated. One
//     unscoped token beside the scoped ones would be the way around them.
//   - Each MCP session belongs to the token that opened it. A request carrying
//     another token's session id is refused, so a narrow token cannot continue
//     a wide token's session.

// teamAccess is what a shared server needs per request: the tokens it accepts
// and, for each, the tool server and REST handler built for its scope.
//
// The tokens and backends are one snapshot, swapped whole when the tokens file
// is reloaded (graphlume reload): a request sees the old set or the new one,
// never a token from one with a backend from the other.
type teamAccess struct {
	cur atomic.Pointer[teamSnapshot]

	// limiter holds one request bucket per token name and per client address.
	// It outlives snapshots, so a reload does not hand every token a fresh
	// burst.
	limiter *ratelimit.Limiter

	mu      sync.Mutex
	closers []func() // every snapshot's, closed at shutdown
}

type teamSnapshot struct {
	tokens   *tokenSet
	backends map[string]*teamBackend // by token name
}

// teamBackend is the tool surface one token reaches. On a server of several
// repositories it is empty: the repository server builds each token's tools
// from its entry (serve_all.go).
type teamBackend struct {
	mcp *sdk.Server
	api http.Handler
	// hidden is set on a one-project server for a token whose repos do not
	// name the project: every route answers it 404, as for a server that
	// has no such project.
	hidden bool
}

// teamPrincipal is an authenticated request's identity.
type teamPrincipal struct {
	name    string
	backend *teamBackend
	entry   *tokenEntry
}

type teamPrincipalKey struct{}

func teamPrincipalFrom(ctx context.Context) *teamPrincipal {
	p, _ := ctx.Value(teamPrincipalKey{}).(*teamPrincipal)
	return p
}

// authenticate returns the request with its identity attached, or false.
//
// Only the Authorization header is read. Not the path, not the query string,
// not a cookie, not a form field: each of those is a place a token gets logged
// or replayed from.
func (t *teamAccess) authenticate(r *http.Request) (*http.Request, *teamPrincipal) {
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return r, nil
	}
	snap := t.cur.Load()
	entry := snap.tokens.lookup(strings.TrimSpace(bearer))
	if entry == nil {
		return r, nil
	}
	backend := snap.backends[entry.Name]
	if backend == nil {
		// Unreachable when buildTeamAccess made this value; refusing is the
		// only safe answer if it ever is not.
		return r, nil
	}
	p := &teamPrincipal{name: entry.Name, backend: backend, entry: entry}
	return r.WithContext(context.WithValue(r.Context(), teamPrincipalKey{}, p)), p
}

// anonymousLimit bounds requests that carry no valid token, per client
// address, so a guessing loop cannot run at wire speed and one address cannot
// crowd out the rest. It is not configurable: those callers have no entry in
// the tokens file to configure it on.
var anonymousLimit = ratelimit.Limit{PerSecond: 10, Burst: 40}

// admit takes one request from the caller's bucket: the token's own when the
// request is authenticated (a token with no rate is unlimited), the client
// address's when it is not. The address is the connection's peer, never a
// forwarded-for header, which the caller writes. Refused, it returns how long
// to wait.
func (t *teamAccess) admit(r *http.Request, who *teamPrincipal) (bool, time.Duration) {
	if who != nil {
		var lim ratelimit.Limit
		if e := t.cur.Load().tokens.byName(who.name); e != nil {
			lim = e.Limit
		}
		return t.limiter.Allow("token:"+who.name, lim)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return t.limiter.Allow("ip:"+host, anonymousLimit)
}

// serverFor picks the tool server for a new MCP session: the one built for the
// requesting token's scope. No identity means no server.
func (t *teamAccess) serverFor(r *http.Request) *sdk.Server {
	if p := teamPrincipalFrom(r.Context()); p != nil {
		return p.backend.mcp
	}
	return nil
}

// bindSessions hands the token's NAME to the MCP SDK as the request's user.
//
// The SDK does two things with it. It records the user on the session a
// request opens and refuses any later request for that session from a
// different user, which is what stops one token continuing another's session.
// And it passes the user to the tool-call middleware, where the audit log
// reads it.
//
// The verifier does not verify: authenticate already did, with the one answer
// this server gives for every failure. It reads the identity authenticate
// attached and ignores the token string, so there is exactly one place a
// token is checked.
func (t *teamAccess) bindSessions(next http.Handler) http.Handler {
	return bindTeamSessions(next)
}

// bindTeamSessions is bindSessions for a handler that is not the team's own:
// serve --all's per-repository MCP endpoints, whose requests authenticate
// already put the principal on.
func bindTeamSessions(next http.Handler) http.Handler {
	verifier := func(ctx context.Context, _ string, r *http.Request) (*auth.TokenInfo, error) {
		p := teamPrincipalFrom(ctx)
		if p == nil {
			return nil, auth.ErrInvalidToken
		}
		info := &auth.TokenInfo{UserID: p.name}
		if r != nil {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			info.Extra = map[string]any{"remote_addr": host}
		}
		return info, nil
	}
	// Expiry is enforced by authenticate on every request; the SDK's own
	// expiry check would answer an expired token differently from an unknown
	// one, so it is given nothing to check.
	return auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(next)
}

// buildTeamAccess builds one tool server per distinct scope and one REST
// handler per token. The returned function closes what it opened. With no
// base server (serve --all) it only checks tokens: the repository server
// builds the tools of each token's scope.
func buildTeamAccess(ctx context.Context, base *devmcp.Server, tokens *tokenSet, info restapi.Info) (*teamAccess, func(), error) {
	t := &teamAccess{limiter: ratelimit.New()}
	if err := t.load(ctx, base, tokens, info); err != nil {
		return nil, nil, err
	}
	return t, t.close, nil
}

// close closes every snapshot's invokers, the current one's last.
func (t *teamAccess) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.closers) - 1; i >= 0; i-- {
		t.closers[i]()
	}
	t.closers = nil
}

// load builds a snapshot for tokens and makes it current. On an error the
// current snapshot stays. A replaced snapshot is closed only at shutdown: a
// session or REST call it began may still be running, and a revoked token is
// already refused because authenticate reads the new snapshot.
func (t *teamAccess) load(ctx context.Context, base *devmcp.Server, tokens *tokenSet, info restapi.Info) error {
	var closers []func()
	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}

	snap := &teamSnapshot{tokens: tokens, backends: make(map[string]*teamBackend, len(tokens.entries))}
	scoped := map[string]*devmcp.Server{}
	for i := range tokens.entries {
		e := &tokens.entries[i]
		if base == nil {
			// A server of several repositories: no tool server here.
			snap.backends[e.Name] = &teamBackend{}
			continue
		}
		if !e.seesRepo(info.Project) {
			snap.backends[e.Name] = &teamBackend{hidden: true}
			continue
		}
		srv, ok := scoped[e.scopeKey()]
		if !ok {
			var err error
			if srv, err = base.ScopedAs(e.Profile, e.Tools, e.permissions()); err != nil {
				cleanup()
				return fmt.Errorf("token %q: %w", e.Name, err)
			}
			scoped[e.scopeKey()] = srv
		}
		// One in-process session per token, so the audit log can name the
		// token behind a REST call without trusting anything in the request.
		inv, err := srv.NewInvokerAs(ctx, "rest", e.Name)
		if err != nil {
			cleanup()
			return fmt.Errorf("token %q: %w", e.Name, err)
		}
		closers = append(closers, func() { _ = inv.Close() })

		tokenInfo := info
		tokenInfo.Profile = string(e.Profile)
		snap.backends[e.Name] = &teamBackend{mcp: srv.SDK(), api: restapi.Handler(inv, tokenInfo)}
	}
	t.mu.Lock()
	t.closers = append(t.closers, closers...)
	t.mu.Unlock()
	t.cur.Store(snap)
	return nil
}

// serveTeam is `serve --http` with a tokens file.
func serveTeam(ctx context.Context, cmd *cobra.Command, g *Global, base *devmcp.Server, opts httpServeOptions, tokensFile string) error {
	errOut := cmd.ErrOrStderr()

	// The address is checked before the file is read, so the first thing a
	// wrong command line reports is the listen address.
	if err := checkListenAddr(opts.Addr, opts.AllowRemote); err != nil {
		return fmt.Errorf("%w\nA shared server sends bearer tokens in clear text unless TLS is in front of it. "+
			"Keep it on 127.0.0.1 and put a reverse proxy that terminates TLS in front; "+
			"see 'Sharing one index with a team' in docs/guides/protocols.md", err)
	}

	tokens, warnings, err := loadTokensFile(tokensFile)
	if err != nil {
		return err
	}
	if w := teamListenWarning(opts.Addr); w != "" {
		warnings = append(warnings, w)
	}
	if strings.TrimSpace(os.Getenv(mcpTokenEnv)) != "" {
		warnings = append(warnings, mcpTokenEnv+" is set and ignored: with --tokens-file only the tokens in the file are accepted")
	}
	for _, w := range warnings {
		warnLine(errOut, "warning: ", w)
	}

	cfg := g.Config()
	info := restapi.Info{Project: cfg.ProjectName, Version: Version}
	team, closeTeam, err := buildTeamAccess(ctx, base, tokens, info)
	if err != nil {
		return err
	}
	defer closeTeam()
	// Registered before serving, so a reload sent the moment the server is up
	// is caught rather than ending the process (SIGHUP's default).
	reload := make(chan os.Signal, 1)
	notifyReload(reload)
	defer signal.Stop(reload)
	go reloadTokensOn(ctx, reload, g, team, base, nil, tokensFile, info)

	g.Log().Info("serving a shared index over HTTP", "project", cfg.ProjectName, "tokens", len(tokens.entries))
	opts.Team = team
	return serveHTTP(ctx, base.SDK(), nil, opts, g.Log(), errOut, describeTokens(tokensFile, tokens))
}

// tokenPollInterval is how often the tokens file's modification time is
// checked, on every OS: Windows has no SIGHUP, and an editor that rewrites
// the file should not need a separate 'graphlume reload'.
var tokenPollInterval = 5 * time.Second

// tokenFileStamp identifies one version of the tokens file.
type tokenFileStamp struct {
	mod  time.Time
	size int64
	ok   bool
}

func stampTokenFile(path string) tokenFileStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return tokenFileStamp{}
	}
	return tokenFileStamp{mod: fi.ModTime(), size: fi.Size(), ok: true}
}

// reloadTokensOn re-reads the tokens file on every reload request
// (graphlume reload, or SIGHUP) and whenever its modification time or size
// changes (checked every tokenPollInterval): added tokens work at once,
// removed and expired ones are refused on their next request. A file that no
// longer parses, or a token whose scope cannot be built, leaves the tokens as
// they were and says why in the log.
//
// audit receives the config_change line of a file whose tokens changed; nil
// takes base's log. serve --all has no base server and passes its own log.
func reloadTokensOn(ctx context.Context, ch <-chan os.Signal, g *Global, team *teamAccess, base *devmcp.Server, audit *devmcp.AuditLog, path string, info restapi.Info) {
	if audit == nil && base != nil {
		audit = base.Audit()
	}
	// The first tick always reads the file and compares it with the tokens in
	// use: a change made after they were loaded and before this loop started is
	// already in the first stamp, which would otherwise hide it.
	var seen tokenFileStamp
	first := true
	tick := time.NewTicker(tokenPollInterval)
	defer tick.Stop()
	for {
		startup := false
		select {
		case <-ctx.Done():
			return
		case <-ch:
			first = false
			seen = stampTokenFile(path)
		case <-tick.C:
			cur := stampTokenFile(path)
			if !cur.ok || cur == seen {
				continue
			}
			seen = cur
			startup, first = first, false
		}
		oldDigest := ""
		if cur := team.cur.Load(); cur != nil && cur.tokens != nil {
			oldDigest = cur.tokens.digest
		}
		tokens, warnings, err := loadTokensFile(path)
		if startup && err == nil && tokens.digest == oldDigest {
			continue
		}
		if err == nil {
			err = team.load(ctx, base, tokens, info)
		}
		if err != nil {
			g.Log().Warn("reload: kept the tokens already loaded", "file", path, "error", err)
			continue
		}
		for _, w := range warnings {
			g.Log().Warn("reload: " + w)
		}
		if tokens.digest != oldDigest {
			audit.RecordConfigChange("tokens_file", oldDigest, tokens.digest)
		}
		g.Log().Info("reload: tokens file read again", "file", path, "tokens", len(tokens.entries))
	}
}

// teamListenWarning is what a shared server says when it listens beyond this
// machine. --allow-remote permits that, as it does for the single-token
// server; a tokens file means the tokens belong to other people, so they are
// told what the flag accepted on their behalf.
func teamListenWarning(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || isLoopbackHost(host) {
		return ""
	}
	return "listening beyond this machine with no TLS in this process: every token crosses the network " +
		"in clear text unless a proxy that terminates TLS is the only thing that can reach " + addr
}

// describeTokens is the start-up summary: names and scopes, never a token or
// a hash.
func describeTokens(path string, tokens *tokenSet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d named token(s) from %s, read at start and again on 'graphlume reload' or when the file changes", len(tokens.entries), path)
	for i := range tokens.entries {
		e := &tokens.entries[i]
		fmt.Fprintf(&b, "\n  %s: %s", e.Name, e.describeScope())
	}
	return b.String()
}

// ---------------------------------------------------------------- create-token

func newServeCreateTokenCmd(g *Global) *cobra.Command {
	var (
		name       string
		profile    string
		tools      []string
		expires    string
		role       string
		tokensFile string
	)
	cmd := &cobra.Command{
		Use:   "create-token",
		Short: "Create a named token for a shared server and print it once",
		Long: `Creates one token for 'graphlume serve --http ADDR --tokens-file FILE'.

The token is printed once, here, and stored nowhere: the tokens file gets its
SHA-256 hash, which lets nobody in. Give the token to the person or the bot it
is for, over a channel you trust.

    graphlume serve create-token --name ci --profile minimal --tokens-file team-tokens.jsonl
    graphlume serve create-token --name reviewer --profile standard --expires 2027-01-31 --tokens-file team-tokens.jsonl
    graphlume serve create-token --name bot --profile standard --tool callers --tool impact

With --tokens-file the entry is appended to that file (created readable only by
you). Without it the entry is printed for you to add yourself.

A scope is a profile (minimal, standard or full), optionally narrowed with
--tool to the named tools. A tool outside a token's scope does not exist for
that token: it is not listed and cannot be called.

A role says what the token may do beyond calling its tools:
  viewer  read only; editing tools preview and never write (the default)
  editor  editing tools write, when the server runs with --allow-edits
  admin   editor, and the projects action lists every project on the server's machine
A role only narrows: no token writes on a server started without --allow-edits.

    graphlume serve create-token --name dev-bot --profile full --role editor --tokens-file team-tokens.jsonl

--expires takes a date (the token works through that day, UTC) or an RFC 3339
time. A running server reads the file again within 5 seconds of a change, and
on 'graphlume reload': a new token works, and a revoked one is refused, without
a restart.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := newTeamToken()
			if err != nil {
				return err
			}
			raw := tokenLine{
				Name:    name,
				SHA256:  hashToken(token),
				Profile: profile,
				Tools:   tools,
				Expires: expires,
				Role:    role,
			}
			if len(raw.Tools) == 0 {
				raw.Tools = nil
			}
			entry, err := checkTokenLine(raw)
			if err != nil {
				return err
			}
			if !entry.Expires.IsZero() && !time.Now().Before(entry.Expires) {
				return errors.New("--expires is in the past; the token would never work")
			}
			// Written the way the server reads it back: tools sorted, no
			// duplicates.
			raw.Tools = entry.Tools

			if tokensFile != "" {
				if err := appendTokenLine(tokensFile, raw); err != nil {
					return err
				}
				// The same warning the server gives, at the moment the
				// operator is looking at the file.
				if fi, err := os.Stat(tokensFile); err == nil {
					if w := tokensFileModeWarning(tokensFile, fi.Mode()); w != "" {
						warnLine(cmd.ErrOrStderr(), "warning: ", w)
					}
				}
			}
			return printCreatedToken(cmd.OutOrStdout(), g.JSON, token, raw, &entry, tokensFile)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "who or what the token is for; recorded in the audit log (lower-case letters, digits, '.', '_', '-')")
	addProfileFlag(cmd, &profile, string(config.MCPMinimal))
	cmd.Flags().StringSliceVar(&tools, "tool", nil, "narrow the profile to this tool (repeatable); default is the whole profile")
	cmd.Flags().StringVar(&role, "role", roleViewer, "what the token may do: viewer (read only), editor (editing tools may write when the server allows edits) or admin (editor, plus listing every project on the server's machine)")
	cmd.Flags().StringVar(&expires, "expires", "", "last day the token works, as 2027-01-31 (UTC), or an RFC 3339 time; default is no expiry")
	cmd.Flags().StringVar(&tokensFile, "tokens-file", "", "append the hashed entry to this file instead of printing it")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

// printCreatedToken is the one place a token is ever written out.
func printCreatedToken(out io.Writer, asJSON bool, token string, raw tokenLine, entry *tokenEntry, tokensFile string) error {
	if asJSON {
		return emitJSON(out, map[string]any{
			"name":        raw.Name,
			"token":       token,
			"entry":       raw,
			"tokens_file": tokensFile,
			"appended":    tokensFile != "",
		})
	}
	line, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("encode token entry: %w", err)
	}
	_, _ = fmt.Fprintf(out, "Token %q (%s):\n\n    %s\n\n", raw.Name, entry.describeScope(), token)
	_, _ = fmt.Fprintln(out, "This is the only time it is shown. GraphLume keeps its SHA-256 hash, not the token.")
	if tokensFile != "" {
		_, _ = fmt.Fprintf(out, "Appended the entry to %s. A running server loads it within 5 seconds, or at once after 'graphlume reload'.\n", tokensFile)
		return nil
	}
	_, _ = fmt.Fprintf(out, "Add this line to the file you pass to 'graphlume serve --tokens-file':\n\n    %s\n", line)
	return nil
}

// ---------------------------------------------------------------- list-tokens, revoke-token

func newServeListTokensCmd(g *Global) *cobra.Command {
	var tokensFile string
	cmd := &cobra.Command{
		Use:   "list-tokens",
		Short: "List the named tokens in a tokens file: name, scope and expiry, never a token or hash",
		Long: `Lists the tokens in the file you pass to 'graphlume serve --tokens-file':
who each is for, its role, profile, tool allow-list and expiry, and whether it
has expired. The token itself is not stored anywhere and its hash is not shown.

    graphlume serve list-tokens --tokens-file team-tokens.jsonl`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ts, _, err := loadTokensFile(tokensFile)
			if err != nil {
				return err
			}
			now := time.Now()
			type row struct {
				Name    string   `json:"name"`
				Role    string   `json:"role"`
				Profile string   `json:"profile"`
				Tools   []string `json:"tools,omitempty"`
				Expires string   `json:"expires,omitempty"`
				Expired bool     `json:"expired"`
			}
			rows := make([]row, 0, len(ts.entries))
			for i := range ts.entries {
				e := &ts.entries[i]
				r := row{Name: e.Name, Role: e.Role, Profile: string(e.Profile), Tools: e.Tools}
				if !e.Expires.IsZero() {
					r.Expires = e.Expires.UTC().Format(time.RFC3339)
					r.Expired = !now.Before(e.Expires)
				}
				rows = append(rows, r)
			}
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, map[string]any{"tokens_file": tokensFile, "tokens": rows})
			}
			_, _ = fmt.Fprintf(out, "%d token(s) in %s\n", len(rows), tokensFile)
			for i := range ts.entries {
				line := fmt.Sprintf("  %s: %s", rows[i].Name, ts.entries[i].describeScope())
				if rows[i].Expired {
					line += " (expired)"
				}
				_, _ = fmt.Fprintln(out, line)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&tokensFile, "tokens-file", "", "the tokens file to read")
	_ = cmd.MarkFlagRequired("tokens-file")
	return cmd
}

func newServeRevokeTokenCmd(g *Global) *cobra.Command {
	var tokensFile string
	cmd := &cobra.Command{
		Use:   "revoke-token NAME",
		Short: "Remove a named token from a tokens file",
		Long: `Removes the entry named NAME from the tokens file, leaving every other line
and comment as it was. A running server reads the file again within 5 seconds
of the change (or at once on 'graphlume reload') and refuses the token from
then on.

    graphlume serve revoke-token ci --tokens-file team-tokens.jsonl`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			remaining, err := removeTokenLine(tokensFile, name)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if g.JSON {
				return emitJSON(out, map[string]any{"name": name, "tokens_file": tokensFile, "revoked": true, "remaining": remaining})
			}
			_, _ = fmt.Fprintf(out, "Revoked %q from %s; %d token(s) remain. A running server refuses it within 5 seconds, or at once after 'graphlume reload'.\n", name, tokensFile, remaining)
			if remaining == 0 {
				_, _ = fmt.Fprintln(out, "The file now lists no tokens, so the server will not start with it; add one with 'graphlume serve create-token'.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&tokensFile, "tokens-file", "", "the tokens file to change")
	_ = cmd.MarkFlagRequired("tokens-file")
	return cmd
}
