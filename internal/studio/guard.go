package studio

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
)

// Path constants. APIPrefix must match restapi.BasePath; it is restated so this
// package needs no import of it.
const (
	APIPrefix    = "/api/v1"
	studioPrefix = APIPrefix + "/studio/"
	capsPath     = studioPrefix + "capabilities"
	sessionPath  = studioPrefix + "session"
	writePrefix  = studioPrefix + "write/"

	// SessionHeader carries the per-process write token.
	SessionHeader = "X-Studio-Session"

	// contentSecurityPolicy is deliberately a single literal: tests compare it
	// byte for byte, and nothing may widen it without a visible diff.
	contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
		"img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// newToken returns a random 256-bit token, hex encoded.
func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		// No entropy means no safe token. Failing closed beats a guessable one.
		panic("studio: cannot read random bytes: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// guard applies the request checks and security headers to every response:
// the Host must name this machine (defeats DNS rebinding), an Origin must be
// this server's own, and a browser-declared cross-site fetch is refused.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// The page describes private source. Nothing may keep a copy.
		h.Set("Cache-Control", "no-store")
		w = &noStoreWriter{ResponseWriter: w}

		// The Host header is the client's to write, so a remote client could
		// name 127.0.0.1 and pass the check above it. Studio has no login and
		// is meant for this machine alone; the connection's own address is
		// what says where the request came from, should the listener have
		// been bound wider than loopback.
		if !loopbackHost(r.Host) || !loopbackRemote(r.RemoteAddr) {
			http.Error(w, "studio answers only on this machine", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
			http.Error(w, "cross-origin requests are refused", http.StatusForbidden)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "cross-site requests are refused", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// noStoreWriter restores Cache-Control just before the status line is sent.
// net/http's error helpers (http.Error, http.NotFound, the file server's
// errors) strip that header, and an error page about private source must not be
// cached either.
type noStoreWriter struct{ http.ResponseWriter }

func (n *noStoreWriter) WriteHeader(code int) {
	n.Header().Set("Cache-Control", "no-store")
	n.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (n *noStoreWriter) Unwrap() http.ResponseWriter { return n.ResponseWriter }

// writeGate fronts the write prefix. Writes are off unless allow is set; when
// on, every request must carry the session token. No write handler exists yet,
// so a request that passes the gate is answered 404.
func writeGate(allow bool, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allow {
			http.NotFound(w, r)
			return
		}
		got := r.Header.Get(SessionHeader)
		if got == "" {
			http.Error(w, "missing "+SessionHeader, http.StatusUnauthorized)
			return
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "invalid "+SessionHeader, http.StatusForbidden)
			return
		}
		http.NotFound(w, r)
	})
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

// loopbackRemote reports whether a connection's remote address (ip:port, as
// net/http sets it) is on this machine. Only an address counts: a name here
// would be the client's claim, not the connection's.
func loopbackRemote(remote string) bool {
	host := remote
	if h, _, err := net.SplitHostPort(remote); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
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
