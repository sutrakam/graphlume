// Package portal serves the GraphLume portal: a small web application
// that asks the index the same questions an agent does, through the same tools.
//
// # Why it has no routes of its own
//
// This package serves the page and nothing else (docs/guides/portal-guide.md
// lists what it shows). Whatever an agent can ask, the page asks the same way:
// a tool call to the REST surface in internal/restapi, which in turn calls the
// MCP server in-process. So a page and an agent cannot disagree about an
// answer, because there is one implementation of each answer, and "ask your
// agent the same thing" beside a table is literally true. What no agent asks
// (savings, settings, the reports and the command list) the hub hands to
// restapi as read-only sources; see restapi.Info.
//
// `graphlume ui` serves it.
//
// # Security
//
// The portal renders the structure of a private codebase and has no login, so
// it is reachable from this machine only, and four checks keep a web page in
// the user's own browser, or another machine, from reading it:
//
//   - the connection must come from this machine, and a fetch the browser
//     declares cross-site (Sec-Fetch-Site) is refused, before anything else
//     runs, so no other site can make the hub open a project;
//   - the Host header must name this machine, which defeats DNS rebinding;
//   - a request carrying an Origin must carry this server's own, which stops a
//     cross-site page from calling the tool endpoint with a simple POST;
//   - the Content-Security-Policy allows scripts, styles and connections from
//     this origin only, so the page cannot be made to load or send anything
//     elsewhere.
//
// The tool endpoint writes nothing: the tools are read-only, and the index is
// opened read-only by the caller. The hub's own write routes (attach, detach,
// cleanup, enrich) are listed in docs/portal-architecture.md and each needs the
// hub token.
package portal

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/httpx"
)

//go:embed assets
var assets embed.FS

// APIPrefix is where the tool endpoint is mounted. It must match
// restapi.BasePath; it is restated here so this package needs no import of it.
const APIPrefix = "/api/v1"

// Handler serves the portal's page and assets, and forwards APIPrefix to api.
func Handler(api http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(APIPrefix, api)
	mux.Handle(APIPrefix+"/", api)
	// No method on this pattern: "GET /" would conflict with the method-less
	// API patterns above, which the mux refuses at registration.
	mux.Handle("/", Assets())
	return Guard(httpx.Gzip(mux))
}

// Assets serves the embedded page and its files, GET and HEAD only. The UI
// hub mounts it under each project's path; every reference in the page is
// relative, so the same files work at / and at /p/<id>/.
//
// The page names its stylesheet, icon and script by content-hashed paths
// (app.1a2b3c4d.js), which are cached for a year: a new build has new paths,
// so a stale copy is never served. The page itself and the plain names stay
// no-store.
func Assets() http.Handler {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		// The directory is embedded at build time; its absence is a build
		// defect, not a runtime condition.
		panic("portal: embedded assets are missing: " + err.Error())
	}
	set, err := buildAssetSet(sub)
	if err != nil {
		panic("portal: " + err.Error())
	}
	return serveAssets(set)
}

// assetSet is the embedded files, each under its plain name and, for all but
// the page, under a hashed name.
type assetSet struct {
	plain  map[string][]byte // plain name -> bytes as embedded
	hashed map[string][]byte // hashed name -> bytes with references rewritten
	page   []byte            // index.html with references rewritten
	// gz is the gzip of each served text file worth compressing, keyed by
	// the name it is served at ("index.html" for the page). Built once with
	// the set: the files are fixed at build time.
	gz map[string][]byte
}

// buildAssetSet hashes every file other than index.html. A file's hash covers
// its bytes after the names it refers to were replaced by their hashed names,
// so a change in map.js changes app.js's hash too.
func buildAssetSet(fsys fs.FS) (*assetSet, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	set := &assetSet{plain: map[string][]byte{}, hashed: map[string][]byte{}}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, err
		}
		set.plain[e.Name()] = b
	}
	names := map[string]string{} // plain name -> hashed name
	var resolve func(name string, stack map[string]bool) (string, error)
	resolve = func(name string, stack map[string]bool) (string, error) {
		if h, ok := names[name]; ok {
			return h, nil
		}
		if stack[name] {
			return "", fmt.Errorf("assets %s refer to each other in a cycle", name)
		}
		stack[name] = true
		defer delete(stack, name)
		body, err := set.rewrite(name, func(dep string) (string, error) { return resolve(dep, stack) })
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(body)
		ext := path.Ext(name)
		h := strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:4]) + ext
		names[name] = h
		set.hashed[h] = body
		return h, nil
	}
	for name := range set.plain {
		if name == "index.html" {
			continue
		}
		if _, err := resolve(name, map[string]bool{}); err != nil {
			return nil, err
		}
	}
	set.page, err = set.rewrite("index.html", func(dep string) (string, error) { return resolve(dep, map[string]bool{}) })
	if err != nil {
		return nil, err
	}
	set.gz, err = precompress(set)
	return set, err
}

// rewrite returns name's bytes with each quoted reference to another asset
// ("app.css", './map.js') replaced by that asset's hashed name.
func (s *assetSet) rewrite(name string, hashedName func(string) (string, error)) ([]byte, error) {
	out := string(s.plain[name])
	for dep := range s.plain {
		if dep == name || dep == "index.html" {
			continue
		}
		for _, form := range []string{`"` + dep + `"`, `'./` + dep + `'`, `"./` + dep + `"`} {
			if !strings.Contains(out, form) {
				continue
			}
			h, err := hashedName(dep)
			if err != nil {
				return nil, err
			}
			out = strings.ReplaceAll(out, form, strings.ReplaceAll(form, dep, h))
		}
	}
	return []byte(out), nil
}

// gzipMinBytes is the size a file must exceed to be precompressed: below it
// the gzip header costs more than it saves. The same bound httpx.Gzip uses.
const gzipMinBytes = 1024

// precompress gzips, once, every served text file over gzipMinBytes that
// gzip makes smaller: the page, and each other asset under its hashed and its
// plain name. No minification: that would need a JavaScript build.
func precompress(set *assetSet) (map[string][]byte, error) {
	out := map[string][]byte{}
	add := func(name string, body []byte) error {
		if len(body) <= gzipMinBytes || !compressible(name) {
			return nil
		}
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err != nil {
			return err
		}
		if _, err := zw.Write(body); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		if buf.Len() < len(body) {
			out[name] = buf.Bytes()
		}
		return nil
	}
	if err := add("index.html", set.page); err != nil {
		return nil, err
	}
	for name, body := range set.hashed {
		if err := add(name, body); err != nil {
			return nil, err
		}
	}
	for name, body := range set.plain {
		if name == "index.html" {
			continue // served as set.page
		}
		if err := add(name, body); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// compressible reports whether a file of this name is text that gzip shrinks.
func compressible(name string) bool {
	switch path.Ext(name) {
	case ".html", ".js", ".css", ".svg", ".json":
		return true
	}
	return false
}

// addVary adds token to the Vary header unless a value there already names it.
func addVary(h http.Header, token string) {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

// immutableCache is for the hashed paths only: the bytes behind a path never
// change. "private" keeps a shared proxy from keeping a copy of the page's code.
const immutableCache = "private, max-age=31536000, immutable"

// serveAssets serves the embedded page and its files. It is a named handler,
// not the file server passed straight to the mux, so the route has a symbol
// that `graphlume blindspots` and a reader can both follow.
func serveAssets(set *assetSet) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "the portal's pages are read-only", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		var body []byte
		switch {
		case name == "" || name == "index.html":
			name, body = "index.html", set.page
		case set.hashed[name] != nil:
			body = set.hashed[name]
			w.Header().Set("Cache-Control", immutableCache)
		case set.plain[name] != nil:
			body = set.plain[name]
		default:
			http.NotFound(w, r)
			return
		}
		if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if gz := set.gz[name]; gz != nil {
			// One address, two encodings: a cache must key on the request's
			// Accept-Encoding.
			addVary(w.Header(), "Accept-Encoding")
			// A range names bytes of the file as it is, so it is answered
			// from those. ServeContent sets no Content-Length once
			// Content-Encoding is set, so the gzip copy is written here.
			if r.Header.Get("Range") == "" && httpx.AcceptsGzip(r) {
				h := w.Header()
				h.Set("Content-Encoding", "gzip")
				h.Set("Content-Length", strconv.Itoa(len(gz)))
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(gz)
				}
				return
			}
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
	}
}

// Guard applies the checks described in the package comment. The UI hub wraps
// its own router in it, so every route it serves has the same protections.
func Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuseCrossSite(r) {
			http.Error(w, "cross-site and remote requests are refused", http.StatusForbidden)
			return
		}
		if !loopbackHost(r.Host) {
			http.Error(w, "this portal answers only on this machine", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
			http.Error(w, "cross-origin requests are refused", http.StatusForbidden)
			return
		}

		h := w.Header()
		// No inline script and no inline style: the page sets dimensions
		// through the DOM, which this policy permits and an injected
		// attribute would not be.
		h.Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
				"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// The page describes private source. Nothing may keep a copy.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// refuseCrossSite reports whether a request must be refused before it reaches
// any route: the browser declared it a cross-site fetch, or the connection
// came from another machine. The Host header is the client's to write, so a
// remote client could name 127.0.0.1 and pass loopbackHost; the connection's
// own address is what says where the request came from, should the listener
// have been bound wider than loopback.
func refuseCrossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	return !loopbackRemote(r.RemoteAddr)
}

// loopbackRemote reports whether a connection's remote address is on this machine.
func loopbackRemote(remote string) bool {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// loopbackHost reports whether a Host header names this machine.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameOrigin reports whether origin is this server's own, as named by host.
func sameOrigin(origin, host string) bool {
	rest, ok := strings.CutPrefix(origin, "http://")
	if !ok {
		rest, ok = strings.CutPrefix(origin, "https://")
	}
	return ok && strings.EqualFold(rest, host)
}
