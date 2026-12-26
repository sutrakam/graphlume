package cli

import (
	"bytes"
	stdctx "context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/pagekey"
	"github.com/sutrakam/graphlume/internal/portal"
	"github.com/sutrakam/graphlume/internal/uihub"
)

// viewCookie names the session cookie the one-time token is traded for.
const viewCookie = "gl_view"

// viewMaxBody bounds a tool call's arguments the gate reads to check paths.
const viewMaxBody = 1 << 20

// newViewCmd is `graphlume view`: a portal over one committed or published
// index, for someone who has no local build of the repository.
func newViewCmd(g *Global) *cobra.Command {
	var (
		port int
		open bool
	)
	cmd := &cobra.Command{
		Use:   "view <index-or-artifact>",
		Short: "Open a read-only portal over a shared index, with a one-time token",
		Long: `Opens the portal on one index you were given, without indexing anything: a
repository directory that holds .graphlume/index.db, an index.db file, or an
index artifact directory (index.db and manifest.json, as 'index export'
writes; its checksum is verified first).

The viewer is read-only and listens on 127.0.0.1 only. It prints one URL that
carries a one-time token: the first browser to open it is given a session
cookie, and the same URL does nothing afterwards. A request without the
session is refused.

Files the pages and tools may name are the files the index holds, and the
folders above them. Any other path, an absolute one or one that climbs out of
the repository is refused, so the viewer cannot be pointed at a credential
file or at anything outside the indexed tree.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if port < 0 || port > 65535 {
				return fmt.Errorf("--port %d: want 0-65535", port)
			}
			return runView(cmd, g, args[0], port, open)
		},
	}
	cmd.Flags().IntVar(&port, "port", 0, "port to listen on (0 picks a free one)")
	cmd.Flags().BoolVar(&open, "open", false, "open the URL in your default web browser")
	return cmd
}

func runView(cmd *cobra.Command, g *Global, arg string, port int, open bool) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = stdctx.Background()
	}
	root, cleanup, err := resolveViewTarget(ctx, arg)
	if err != nil {
		return err
	}
	defer cleanup()

	paths, err := viewIndexedPaths(ctx, projectIndexPath(root))
	if err != nil {
		return fmt.Errorf("read the index's file list: %w", err)
	}
	token, err := newHubToken()
	if err != nil {
		return err
	}

	pg, err := projectGlobal(g, root)
	if err != nil {
		return err
	}
	// The viewer never writes, whatever the user's own config allows.
	pg.cfg.AllowEdits = false
	api, closeAPI, err := portalRuntime(pg)(ctx, uihub.Project{Path: pg.Config().RepoRoot})
	if err != nil {
		return err
	}
	defer closeAPI()

	handler := newViewGate(token, newViewAllowlist(paths), portal.Handler(api))
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	shown := strings.TrimSuffix(displayURL("127.0.0.1", ln.Addr()), "/") + "/"
	login := shown + "?token=" + url.QueryEscape(token)

	out := cmd.OutOrStdout()
	if g.JSON {
		if err := emitJSON(out, map[string]any{
			"url": login, "address": ln.Addr().String(), "read_only": true,
			"loopback": true, "files": len(paths), "one_time_token": true,
		}); err != nil {
			_ = ln.Close()
			return err
		}
	} else {
		u := NewUI(out)
		u.BrandHeader("Read-only viewer", login)
		u.TreeItem(false, "Index:   %s (%d files, read-only)", arg, len(paths))
		u.TreeItem(false, "Binding: loopback only; the URL's token works once")
		u.TreeItem(true, "Stop:    Ctrl+C")
	}
	if open {
		go openInBrowser(login)
	}
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second,
	}
	return serveUntilDone(ctx, srv, ln, func(err error) { g.Log().Debug("viewer shutdown", "error", err) })
}

// resolveViewTarget turns the argument into a repository root whose
// .graphlume/index.db is the index to show. An artifact directory or a loose
// index file is copied (verified, for an artifact) into a private temporary
// root, so the viewer never writes next to the original.
func resolveViewTarget(_ stdctx.Context, arg string) (root string, cleanup func(), err error) {
	noop := func() {}
	clean := filepath.Clean(arg)
	fi, err := os.Stat(clean)
	if err != nil {
		return "", noop, fmt.Errorf("%s: %w", arg, err)
	}
	if fi.IsDir() {
		if fileExists(projectIndexPath(clean)) {
			return clean, noop, nil
		}
		if fileExists(filepath.Join(clean, indexArtifactDB)) && fileExists(filepath.Join(clean, indexArtifactMani)) {
			return stageViewRoot(clean, true)
		}
		return "", noop, fmt.Errorf("%s holds no index: name a repository with %s/%s, an index.db, or an artifact directory",
			arg, IndexDir, IndexFile)
	}
	if filepath.Base(clean) == IndexFile && filepath.Base(filepath.Dir(clean)) == IndexDir {
		return filepath.Dir(filepath.Dir(clean)), noop, nil
	}
	if strings.HasSuffix(clean, ".db") {
		return stageViewRoot(filepath.Dir(clean), false, clean)
	}
	return "", noop, fmt.Errorf("%s is not an index: name a repository, an index.db or an artifact directory", arg)
}

func stageViewRoot(dir string, artifact bool, file ...string) (string, func(), error) {
	noop := func() {}
	tmp, err := os.MkdirTemp("", "graphlume-view-")
	if err != nil {
		return "", noop, fmt.Errorf("create a staging directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	fail := func(err error) (string, func(), error) { cleanup(); return "", noop, err }
	src := filepath.Join(dir, indexArtifactDB)
	if len(file) == 1 {
		src = file[0]
	}
	if artifact {
		stage := filepath.Join(tmp, "stage")
		if err := os.Mkdir(stage, 0o700); err != nil {
			return fail(err)
		}
		for name, limit := range map[string]int64{indexArtifactDB: maxArtifactDBBytes, indexArtifactMani: maxArtifactManifestBytes} {
			if err := copyCapped(filepath.Join(dir, name), filepath.Join(stage, name), limit); err != nil {
				return fail(fmt.Errorf("refusing the artifact: %s: %w", name, err))
			}
		}
		if _, err := checkExtractedArtifact(stage); err != nil {
			return fail(err)
		}
		src = filepath.Join(stage, indexArtifactDB)
	}
	root := filepath.Join(tmp, "root")
	if err := os.MkdirAll(filepath.Join(root, IndexDir), 0o700); err != nil {
		return fail(err)
	}
	if artifact {
		if err := os.Rename(src, projectIndexPath(root)); err != nil {
			return fail(err)
		}
	} else if err := copyCapped(src, projectIndexPath(root), maxArtifactDBBytes); err != nil {
		return fail(err)
	}
	return root, cleanup, nil
}

// viewIndexedPaths lists the files the index holds: the allowlist's source.
func viewIndexedPaths(ctx stdctx.Context, dbPath string) ([]string, error) {
	db, err := openReadOnly(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT path FROM files`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// viewAllowlist is the set of repository-relative files the viewer lets a
// request name, plus the folders that contain them.
type viewAllowlist struct{ names map[string]struct{} }

func newViewAllowlist(files []string) *viewAllowlist {
	a := &viewAllowlist{names: map[string]struct{}{".": {}}}
	for _, f := range files {
		f = path.Clean(filepath.ToSlash(f))
		for ; f != "." && f != "/"; f = path.Dir(f) {
			a.names[f] = struct{}{}
		}
	}
	return a
}

// allows reports whether p, as a request wrote it, is an indexed file or a
// folder of one. An absolute path or one that leaves the root never is.
func (a *viewAllowlist) allows(p string) bool {
	p = filepath.ToSlash(strings.TrimSpace(p))
	if p == "" {
		return true
	}
	if strings.HasPrefix(p, "/") || filepath.VolumeName(p) != "" {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	_, ok := a.names[path.Clean(p)]
	return ok
}

// viewPathKeys are the argument names the tools take a file or folder in.
// from_path, to_path, via_path and scope_dir are not listed: they only narrow
// which indexed symbols a question considers and never open a file.
var viewPathKeys = map[string]bool{"path": true, "file": true, "file_path": true, "paths": true, "files": true}

// viewEditTools are the tools that write to the repository; the viewer refuses
// them by name, besides running with edits switched off.
var viewEditTools = map[string]bool{"replace_symbol_body": true, "insert_after_symbol": true, "delete_symbol": true}

// viewGate admits requests with the session the one-time token was traded
// for, serves only reads, and checks every path a tool call names.
type viewGate struct {
	token   string
	session string
	page    string // the page key (see internal/pagekey)
	used    atomic.Bool
	allowed *viewAllowlist
	next    http.Handler
}

func newViewGate(token string, allowed *viewAllowlist, next http.Handler) *viewGate {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("view: no randomness: " + err.Error())
	}
	return &viewGate{token: token, session: hex.EncodeToString(b), page: rand.Text(), allowed: allowed, next: next}
}

func (v *viewGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !v.authorised(w, r) {
		return
	}
	isTool := strings.HasPrefix(r.URL.Path, portal.APIPrefix+"/tools/")
	switch {
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
	case r.Method == http.MethodPost && isTool:
		if viewEditTools[strings.TrimPrefix(r.URL.Path, portal.APIPrefix+"/tools/")] {
			http.Error(w, "the viewer is read-only", http.StatusForbidden)
			return
		}
		if !v.checkPaths(w, r) {
			return
		}
	default:
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "the viewer is read-only", http.StatusMethodNotAllowed)
		return
	}
	v.next.ServeHTTP(w, r)
}

// authorised passes a request with the session cookie. A request with the
// token, the first time, gets the cookie and a redirect that drops the token
// from the address; anything else is refused.
func (v *viewGate) authorised(w http.ResponseWriter, r *http.Request) bool {
	if c, err := r.Cookie(viewCookie); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(v.session)) == 1 && pagekey.OK(r, v.page) {
		return true
	}
	if t := r.URL.Query().Get("token"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(v.token)) == 1 &&
		v.used.CompareAndSwap(false, true) {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: served over plain HTTP on loopback, where Secure would drop the cookie; HttpOnly and SameSite=Strict are set
			Name: viewCookie, Value: v.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		pagekey.Login(w, withoutToken(r.URL), v.page)
		return false
	}
	http.Error(w, "this viewer needs the one-time URL 'graphlume view' printed; that URL works once", http.StatusUnauthorized)
	return false
}

// withoutToken is the address u names, on this server, with its login token
// dropped: where a gate sends the browser once the token became a cookie. A
// request path that reads as another host ("//host/", "/\\host/") or holds
// a character a browser drops from an address goes to "/" instead, so a
// login never sends the browser to another site.
func withoutToken(u *url.URL) string {
	q := u.Query()
	q.Del("token")
	next := *u
	next.RawQuery = q.Encode()
	t := next.RequestURI()
	if !strings.HasPrefix(t, "/") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/\\") || strings.ContainsFunc(t, unicode.IsControl) {
		return "/"
	}
	return t
}

// checkPaths refuses a tool call that names a file the index does not hold.
func (v *viewGate) checkPaths(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, viewMaxBody))
	if err != nil {
		http.Error(w, "the request body could not be read", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if len(bytes.TrimSpace(body)) == 0 {
		return true
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(body, &args); err != nil {
		return true // the tool endpoint answers a malformed body itself
	}
	for key, raw := range args {
		// encoding/json matches field names case-insensitively, folding each
		// rune as lower(upper(r)), so "Path" or "fileſ" reach the tool as a
		// path; fold the same way before the lookup.
		if !viewPathKeys[strings.ToLower(strings.ToUpper(key))] {
			continue
		}
		var one string
		var many []string
		switch {
		case json.Unmarshal(raw, &one) == nil:
			many = []string{one}
		case json.Unmarshal(raw, &many) == nil:
		default:
			http.Error(w, "a path argument must be a string or a list of strings", http.StatusForbidden)
			return false
		}
		for _, p := range many {
			if !v.allowed.allows(p) {
				http.Error(w, "the viewer serves only files the index holds", http.StatusForbidden)
				return false
			}
		}
	}
	return true
}
