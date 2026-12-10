package cli

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/satyendrakumarsingh/graphlume/internal/githubapp"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/httpx"
	"github.com/satyendrakumarsingh/graphlume/internal/observe"
	"github.com/satyendrakumarsingh/graphlume/internal/ratelimit"
	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	reposync "github.com/satyendrakumarsingh/graphlume/internal/sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// mcpTokenEnv names the environment variable that supplies the bearer token
// for `graphlume serve --http`. When it is unset a random token is generated for
// the life of the process.
const mcpTokenEnv = "GRAPHLUME_MCP_TOKEN" //nolint:gosec // G101: the name of an environment variable, not a credential

// mcpPath is where the Streamable HTTP endpoint is mounted. A client that
// cannot send an Authorization header uses mcpPath + "/" + token instead.
const mcpPath = "/mcp"

// minTokenLen keeps a hand-picked GRAPHLUME_MCP_TOKEN from being guessable.
const minTokenLen = 24

// httpServeOptions configures the HTTP transport.
type httpServeOptions struct {
	Addr         string   // host:port to listen on
	AllowRemote  bool     // permit a non-loopback listen address
	AllowedHosts []string // extra Host header values accepted, for a tunnel or proxy
	Token        string   // bearer token; required unless Team is set

	// PathToken is the only token a request from beyond this machine may put
	// in the URL (/mcp/<token>). It is generated per run by
	// --allow-path-token-remote, differs from Token, and is never read from
	// the environment. Empty: the path form answers only requests from this
	// machine (requestIsLocal).
	PathToken string
	// PathTokenFile is where PathToken was written, for the start-up text.
	PathTokenFile string

	// Stateless serves without sessions: no Mcp-Session-Id, no initialize
	// handshake required, each request on its own. It is the only way a
	// client negotiates MCP 2026-07-28, which removed both (SEP-2567,
	// SEP-2575); a stateful server negotiates 2025-11-25 at most. Off by
	// default, so clients that rely on a session keep one.
	Stateless bool

	// Team, when set, replaces the single token with the named, scoped tokens
	// of a tokens file. See serve_team.go.
	Team *teamAccess

	// AuditReady, when set, is asked before every request but the health
	// probe; an error answers 503. serve sets it under audit.compliance.
	AuditReady func() error

	// Repos, when set, serves several repositories (serve --all): /repos
	// and everything under /r/ go to it, behind the same Host, Origin and
	// bearer-token checks, and there is no /mcp or /api/v1 of one project.
	// See serve_all.go.
	Repos http.Handler

	// SyncHook, when set, receives push webhooks at reposync.HookPrefix
	// (serve --all --sync). It authenticates each push by its own secret,
	// so it is not behind the bearer token a hosting service cannot send.
	SyncHook http.Handler

	// GitHubAppHook, when set, receives a GitHub App's webhooks at
	// githubapp.HookPath (serve --all --github-app). It authenticates each
	// delivery by the App's webhook secret, not the bearer token.
	GitHubAppHook http.Handler

	// Ready reports when the index the server answers from was last built. An
	// error means it cannot answer yet. Nil: /readyz answers ready without an
	// age. It backs the readiness probe of an orchestrator.
	Ready func(ctx context.Context) (time.Time, error)
}

// checkListenAddr refuses to listen beyond this machine unless the caller
// asked for it explicitly. The index describes private source code, and an
// accidental 0.0.0.0 would publish it to the local network.
func checkListenAddr(addr string, allowRemote bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--http %q: want host:port, such as 127.0.0.1:7788", addr)
	}
	if port == "" {
		return fmt.Errorf("--http %q: missing port", addr)
	}
	if isLoopbackHost(host) || allowRemote {
		return nil
	}
	return fmt.Errorf("--http %q listens beyond this machine; use 127.0.0.1, or add --allow-remote if that is intended", addr)
}

// isLoopbackHost reports whether host names this machine only. An empty host
// means every interface, so it is not loopback.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// forwardingHeaders are set by proxies and tunnels. A request carrying any of
// them came from somewhere else, whatever its Host says.
var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Cf-Connecting-Ip", "True-Client-Ip"}

// requestIsLocal reports whether r was made on this machine directly: a
// loopback Host, a loopback peer, and no sign of having been forwarded. A
// tunnel's request fails at least one of the three: its Host is the tunnel's
// name, or the tunnel adds a forwarding header.
func requestIsLocal(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !isLoopbackHost(strings.ToLower(host)) {
		return false
	}
	peer := r.RemoteAddr
	if h, _, err := net.SplitHostPort(peer); err == nil {
		peer = h
	}
	if ip := net.ParseIP(strings.Trim(peer, "[]")); ip == nil || !ip.IsLoopback() {
		return false
	}
	for _, h := range forwardingHeaders {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return true
}

// remotePathTokenRefusal is the body of the 401 a forwarded or remote
// /mcp/<token> request gets.
const remotePathTokenRefusal = "the /mcp/<token> form is answered only for requests made on this machine, because a URL " +
	"ends up in proxy and tunnel logs; send 'Authorization: Bearer <token>' to /mcp, or start the server with " +
	"--allow-path-token-remote and use the separate path token it writes to .graphlume/mcp-path-token"

// newPathToken is a fresh random token for --allow-path-token-remote.
func newPathToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate path token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// resolveToken returns the configured token, or a fresh random one. generated
// tells the caller to show the new token to the user once.
func resolveToken() (token string, generated bool, err error) {
	if v := strings.TrimSpace(os.Getenv(mcpTokenEnv)); v != "" {
		if len(v) < minTokenLen {
			return "", false, fmt.Errorf("%s is %d characters; use at least %d", mcpTokenEnv, len(v), minTokenLen)
		}
		return v, false, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", false, fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), true, nil
}

// resolveTokenOrReuse resolves the MCP token from GRAPHLUME_MCP_TOKEN, or when
// reuse is true, from an existing tokenPath file before generating a new one.
func resolveTokenOrReuse(tokenPath string, reuse bool) (token string, generated, reused bool, err error) {
	if v := strings.TrimSpace(os.Getenv(mcpTokenEnv)); v != "" {
		if len(v) < minTokenLen {
			return "", false, false, fmt.Errorf("%s is %d characters; use at least %d", mcpTokenEnv, len(v), minTokenLen)
		}
		return v, false, false, nil
	}
	if reuse && tokenPath != "" {
		if _, lerr := os.Lstat(tokenPath); lerr == nil {
			// A token another user can read is a token another user holds;
			// one behind a link is a token someone else chose. Refuse rather
			// than regenerate: regenerating would silently replace a file the
			// user may be sharing on purpose.
			if cerr := security.CheckSecretFile(tokenPath); cerr != nil {
				return "", false, false, fmt.Errorf("token file %s: %w; remove it to generate a new one", tokenPath, cerr)
			}
		}
		if b, rerr := os.ReadFile(tokenPath); rerr == nil { //nolint:gosec // G304: checked by CheckSecretFile above
			if v := strings.TrimSpace(string(b)); len(v) >= minTokenLen {
				return v, false, true, nil
			}
		}
	}
	tok, gen, err := resolveToken()
	return tok, gen, false, err
}

// newHTTPMCPHandler wraps the SDK's Streamable HTTP handler with the checks a
// network-facing server needs and the SDK does not do on its own:
//
//   - a bearer token on every request, compared in constant time;
//   - a Host allowlist, which blocks DNS rebinding; loopback names are always
//     allowed, AllowedHosts adds a tunnel or proxy hostname;
//   - an Origin check, so a web page in the user's browser cannot drive the
//     server, as the MCP transport specification requires.
//
// The token may also be the last path segment (/mcp/<token>), for clients
// that take a URL but cannot set headers.
func newHTTPMCPHandler(srv *sdk.Server, opts httpServeOptions, logger *slog.Logger) http.Handler {
	return newHTTPHandler(srv, nil, opts, logger)
}

// healthPath answers liveness probes. It is the one route served without a
// token, and it says nothing but that the process is up: no project name, no
// version, no counts. A supervisor needs to know the server is alive without
// being handed the credential that reads the index.
const healthPath = "/healthz"

// metricsPath is the Prometheus scrape endpoint (observe.ServeMetrics).
const metricsPath = "/metrics"

// readyPath answers readiness probes, also without a token. Unlike /healthz it
// asks whether an index is there to answer from, and says how old it is. It
// reports the age and nothing else: no project, path or error text.
const readyPath = "/readyz"

func serveReady(w http.ResponseWriter, r *http.Request, ready func(context.Context) (time.Time, error)) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if ready == nil {
		_, _ = io.WriteString(w, `{"status":"ready"}`+"\n")
		return
	}
	at, err := ready(r.Context())
	if err != nil || at.IsZero() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":"not_ready"}`+"\n")
		return
	}
	age := int64(time.Since(at).Seconds())
	if age < 0 {
		age = 0
	}
	_, _ = fmt.Fprintf(w, `{"status":"ready","indexed_at":%q,"age_seconds":%d}`+"\n", at.UTC().Format(time.RFC3339), age)
}

// newHTTPHandler is newHTTPMCPHandler plus the REST API.
//
// api is mounted at restapi.BasePath behind the SAME guard as the MCP
// endpoint: one Host allowlist, one Origin check, one token. Two front ends
// with two notions of who may call them is how one of them ends up open.
//
// The REST routes take the token only as a bearer header. The path-token form
// exists for MCP clients that accept nothing but a URL; an HTTP client that
// can make a REST call can set a header, and a token in a path is a token in
// every access log and proxy between the caller and here.
//
// With opts.Team set the single token gives way to the named tokens of a
// tokens file. The Host and Origin checks and /healthz are unchanged and still
// run first; api is not used, because each token has a REST handler of its own
// over the tools in its scope.
func newHTTPHandler(srv *sdk.Server, api http.Handler, opts httpServeOptions, logger *slog.Logger) http.Handler {
	return failClosedOnAudit(newHTTPHandlerBase(srv, api, opts, logger), opts.AuditReady)
}

// failClosedOnAudit answers 503 to everything but the health probe while ready
// reports the audit log cannot be written (audit.compliance): no answer may go
// out without its record. A nil ready passes everything through.
func failClosedOnAudit(next http.Handler, ready func() error) http.Handler {
	if ready == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthPath {
			if err := ready(); err != nil {
				w.Header().Set("Retry-After", "5")
				http.Error(w, "audit log unavailable; refusing to answer without a record (audit.compliance)", http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func newHTTPHandlerBase(srv *sdk.Server, api http.Handler, opts httpServeOptions, logger *slog.Logger) http.Handler {
	allowed := map[string]bool{}
	for _, h := range opts.AllowedHosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			allowed[h] = true
		}
	}
	hostOK := func(hostport string) bool {
		host := hostport
		if h, _, err := net.SplitHostPort(hostport); err == nil {
			host = h
		}
		host = strings.ToLower(host)
		return isLoopbackHost(host) || allowed[host] || allowed[strings.ToLower(hostport)]
	}

	team := opts.Team
	getServer := func(*http.Request) *sdk.Server { return srv }
	if team != nil {
		// A shared server has one tool server per scope; a new session gets
		// the one built for the token that opened it.
		getServer = team.serverFor
	}
	var mcp http.Handler = sdk.NewStreamableHTTPHandler(getServer, &sdk.StreamableHTTPOptions{
		Logger:         logger,
		Stateless:      opts.Stateless,
		SessionTimeout: 30 * time.Minute,
		// Tied to originating HTTP request context so cancelled/dropped clients abort work.
		PropagateRequestCancellation: true,
		// The Host check below covers DNS rebinding for loopback and also
		// admits the hostnames the user allowed, which the SDK's built-in
		// check would reject.
		DisableLocalhostProtection: true,
	})
	if team != nil {
		mcp = team.bindSessions(mcp)
	}
	want := []byte(opts.Token)
	tokenOK := func(got string) bool {
		return got != "" && subtle.ConstantTimeCompare([]byte(got), want) == 1
	}
	wantPath := []byte(opts.PathToken)
	pathTokenOK := func(got string) bool {
		return len(wantPath) > 0 && got != "" && subtle.ConstantTimeCompare([]byte(got), wantPath) == 1
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostOK(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			o := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
			if !hostOK(o) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}

		path := r.URL.Path
		bearerOK := func() bool {
			bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			return ok && tokenOK(strings.TrimSpace(bearer))
		}

		var next http.Handler
		authorized := false
		switch {
		case path == healthPath:
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, `{"status":"ok"}`+"\n")
			return
		case path == readyPath:
			serveReady(w, r, opts.Ready)
			return
		case path == metricsPath:
			// Operator metrics: behind the same token as everything else,
			// because repo ids and token names are not for anonymous eyes.
			// With a tokens file, only an admin token that reaches every
			// repository and every path: the labels name every token and
			// every served repository, which a narrower token may not learn.
			if team != nil {
				var who *teamPrincipal
				r, who = team.authenticate(r)
				if ok, wait := team.admit(r, who); !ok {
					w.Header().Set("Retry-After", strconv.Itoa(ratelimit.RetryAfterSeconds(wait)))
					http.Error(w, "too many requests", http.StatusTooManyRequests)
					return
				}
				if who != nil && !who.entry.seesEverything() {
					http.Error(w, "forbidden: /metrics needs an admin token with no repos or paths", http.StatusForbidden)
					return
				}
				authorized = who != nil
			} else {
				authorized = bearerOK()
			}
			next = observe.Serve().Handler()
		case opts.GitHubAppHook != nil && path == githubapp.HookPath:
			next, authorized = opts.GitHubAppHook, true
		case opts.SyncHook != nil && strings.HasPrefix(path, reposync.HookPrefix):
			next, authorized = opts.SyncHook, true
		case opts.Repos != nil:
			if path != reposPath && !strings.HasPrefix(path, repoPrefix) {
				http.NotFound(w, r)
				return
			}
			// Only the bearer header: a token in a path would be one in
			// every proxy's access log, and a server of many repositories
			// is the one most likely to sit behind a proxy.
			if team == nil {
				next, authorized = opts.Repos, bearerOK()
				break
			}
			// With a tokens file the identity rides on the request: the
			// repository server reads its repos and scope from it.
			var who *teamPrincipal
			r, who = team.authenticate(r)
			if ok, wait := team.admit(r, who); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(ratelimit.RetryAfterSeconds(wait)))
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			next, authorized = opts.Repos, who != nil
		case team != nil:
			// Shared mode. The routes are the same three; what differs is
			// that a token is read from the Authorization header and nowhere
			// else, and that it decides which tool server answers.
			isMCP := path == mcpPath
			isMCPPathToken := strings.HasPrefix(path, mcpPath+"/")
			isAPI := path == restapi.BasePath || strings.HasPrefix(path, restapi.BasePath+"/")
			if !isMCP && !isMCPPathToken && !isAPI {
				http.NotFound(w, r)
				return
			}
			// /mcp/<token> is never authorized here, whatever follows the
			// slash: see serve_team.go for why the path form is off.
			var who *teamPrincipal
			if !isMCPPathToken {
				r, who = team.authenticate(r)
			}
			// Every request is counted before it does any work: against the
			// token's own bucket, or against its client address when no
			// token was accepted. One caller's loop empties its own bucket.
			if ok, wait := team.admit(r, who); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(ratelimit.RetryAfterSeconds(wait)))
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			if who != nil && who.backend.hidden {
				http.NotFound(w, r)
				return
			}
			if !isMCPPathToken {
				if who != nil {
					authorized = true
					next = mcp
					if isAPI {
						next = who.backend.api
					}
				}
			}
		case path == mcpPath:
			next, authorized = mcp, bearerOK()
		case strings.HasPrefix(path, mcpPath+"/"):
			seg := strings.TrimPrefix(path, mcpPath+"/")
			if !requestIsLocal(r) {
				// Never the bearer token in a URL that crossed a proxy.
				if !pathTokenOK(seg) {
					w.Header().Set("WWW-Authenticate", `Bearer realm="graphlume"`)
					http.Error(w, remotePathTokenRefusal, http.StatusUnauthorized)
					return
				}
				next, authorized = mcp, true
				break
			}
			next, authorized = mcp, tokenOK(seg) || pathTokenOK(seg)
		case api != nil && (path == restapi.BasePath || strings.HasPrefix(path, restapi.BasePath+"/")):
			next, authorized = api, bearerOK()
		default:
			http.NotFound(w, r)
			return
		}
		if !authorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="graphlume"`)
			http.Error(w, "missing or wrong token", http.StatusUnauthorized)
			return
		}
		// JSON answers over 1 KB and event streams are compressed for
		// clients that accept it; Cache-Control stays whatever the route set.
		httpx.Gzip(next).ServeHTTP(w, r)
	})
}

// writeTokenFile stores a generated token where only the user can read it,
// rather than printing it: a token on stderr ends up in terminal scrollback,
// CI logs and log collectors. The .graphlume directory is git-ignored.
//
// It writes a new 0600 file beside path and renames it over path, so a link
// planted at path is replaced, never followed, and a reader never sees half a
// token.
func writeTokenFile(path, token string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-token-*")
	if err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if _, err := tmp.WriteString(token + "\n"); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write token file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	return nil
}

// serveHTTP runs the MCP server over Streamable HTTP until ctx ends. tokenFrom
// tells the user where the token is, never the token itself.
func serveHTTP(ctx context.Context, srv *sdk.Server, api http.Handler, opts httpServeOptions, logger *slog.Logger, out io.Writer, tokenFrom string) error {
	if err := checkListenAddr(opts.Addr, opts.AllowRemote); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", opts.Addr, err)
	}
	hs := newHTTPServer(newHTTPHandler(srv, api, opts, logger))

	base := "http://" + ln.Addr().String()
	endpoint := base + mcpPath
	switch {
	case opts.Repos != nil:
		_, _ = fmt.Fprintf(out, "Repositories:  %s%s lists them; each serves MCP at %s%s<id>%s and REST at %s%s<id>%s\n",
			base, reposPath, base, repoPrefix, mcpPath, base, repoPrefix, restapi.BasePath)
	default:
		_, _ = fmt.Fprintf(out, "MCP over HTTP: %s\n", endpoint)
	}
	if opts.Repos == nil && (api != nil || opts.Team != nil) {
		_, _ = fmt.Fprintf(out, "REST API:      %s%s  (OpenAPI: %s%s/openapi.json)\n",
			base, restapi.BasePath, base, restapi.BasePath)
	}
	if opts.Stateless {
		_, _ = fmt.Fprintln(out, "Sessions: none (stateless). Clients may negotiate MCP 2026-07-28; each request stands alone.")
	}
	switch {
	case opts.Repos != nil:
		_, _ = fmt.Fprintf(out, "Token: %s\n", tokenFrom)
		_, _ = fmt.Fprintln(out, "Send it as 'Authorization: Bearer <token>'; a server of several repositories takes it nowhere else.")
	case opts.Team != nil:
		_, _ = fmt.Fprintf(out, "Tokens: %s\n", tokenFrom)
		_, _ = fmt.Fprintln(out, "Send a token as 'Authorization: Bearer <token>'. The /mcp/<token> path form is off with --tokens-file.")
	default:
		_, _ = fmt.Fprintf(out, "Token: %s\n", tokenFrom)
		switch {
		case opts.PathToken != "":
			_, _ = fmt.Fprintf(out, "Send it as 'Authorization: Bearer <token>'. A client beyond this machine that cannot set headers uses %s/<path token>, with the path token in %s.\n",
				endpoint, opts.PathTokenFile)
		case opts.AllowRemote || len(opts.AllowedHosts) > 0:
			_, _ = fmt.Fprintln(out, "Send it as 'Authorization: Bearer <token>'. The /mcp/<token> form answers only requests made on this machine; see --allow-path-token-remote.")
		default:
			_, _ = fmt.Fprintf(out, "Send it as 'Authorization: Bearer <token>', or use %s/<token> if an MCP client on this machine cannot set headers.\n", endpoint)
		}
	}

	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(shutdown)
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)
	}
}

// indexFreshness reads when the newest committed index run finished. It opens the
// database for each probe, so an index built after the server started counts.
func indexFreshness(dbPath string) func(context.Context) (time.Time, error) {
	return func(ctx context.Context) (time.Time, error) {
		if _, err := os.Stat(dbPath); err != nil {
			return time.Time{}, err
		}
		db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
		if err != nil {
			return time.Time{}, err
		}
		defer func() { _ = db.Close() }()
		var finished int64
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(finished_unix), 0) FROM index_runs WHERE committed = 1`).Scan(&finished); err != nil {
			return time.Time{}, err
		}
		if finished == 0 {
			return time.Time{}, errors.New("no finished index run")
		}
		return time.Unix(finished, 0), nil
	}
}
