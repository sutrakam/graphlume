// Package pagekey is the second half of a browser's session with a GraphLume
// page served on loopback (the UI hub, Studio, the viewer).
//
// A cookie belongs to a host, not to a port: a browser that holds a session
// cookie for 127.0.0.1 sends it to every port of 127.0.0.1, another user's
// listener included, and SameSite counts all of them as one site. So the
// cookie alone opens no data. Every API request must also carry the page key,
// which the login page puts in localStorage, where the port is part of the
// origin, and which the page's script (pagekey.js) sends as a header.
package pagekey

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	// Header carries the key.
	Header = "X-GraphLume-Page-Key"
	// Query carries it on the event stream only: an EventSource cannot send
	// headers.
	Query = "page_key"
	// StorageKey is its name in the page's localStorage.
	StorageKey = "graphlume.page_key"
)

// OK reports whether r may be answered on the strength of its session cookie:
// it carries key, or it asks for a page or one of its files, which hold no
// project data and which a browser fetches with no script to add a header.
func OK(r *http.Request, key string) bool {
	if !strings.Contains(r.URL.Path+"/", "/api/") {
		return true
	}
	got := r.Header.Get(Header)
	if got == "" && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/api/v1/events") {
		got = r.URL.Query().Get(Query)
	}
	return key != "" && subtle.ConstantTimeCompare([]byte(got), []byte(key)) == 1
}

// Login answers a login that succeeded: a page that keeps key and goes on to
// next, a path on this server, keeping the address's fragment (the page's own
// route). The caller has set the session cookie.
func Login(w http.ResponseWriter, next, key string) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		http.Error(w, "no randomness", http.StatusInternalServerError)
		return
	}
	nonce := base64.RawURLEncoding.EncodeToString(raw[:])
	// json.Marshal escapes <, > and &, so neither value can end the script.
	k, _ := json.Marshal(key)
	n, _ := json.Marshal(next)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en"><meta charset="utf-8"><title>GraphLume</title>
<noscript>This page needs JavaScript.</noscript>
<script nonce="%s">
try { localStorage.setItem(%q, %s); } catch { /* the page will say it has no session */ }
location.replace(%s + location.hash);
</script></html>
`, nonce, StorageKey, k, n)
}
