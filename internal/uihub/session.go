package uihub

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/pagekey"
	"github.com/sutrakam/graphlume/internal/safefile"
)

// SessionCookie names the cookie a browser holds once it has shown the hub
// its token. Its value is an HMAC keyed by the token, never the token, and it
// is HttpOnly and SameSite=Strict: no script reads it and no other site's
// request carries it. Other ports of this machine do receive it, so a request
// for data needs the page key as well (see internal/pagekey).
const SessionCookie = "graphlume_hub"

// LoginCodeTTL is how long a one-time login code is accepted after it is
// written.
const LoginCodeTTL = 60 * time.Second

// sessionLabel is what the session cookie's HMAC signs.
const sessionLabel = "graphlume hub session v1"

// pageLabel is what the page key's HMAC signs (see internal/pagekey).
const pageLabel = "graphlume hub page v1"

// LoginDir is where `graphlume ui --open` leaves one-time login codes for the
// hub: ~/.graphlume/hub-login/ under home.
func LoginDir(home string) string {
	return filepath.Join(home, multirepo.GlobalRegistryDir, "hub-login")
}

// WriteLoginCode writes a fresh one-time login code to dir and returns it:
// 32 random bytes in hex, as an empty 0600 file named by the code. The hub
// accepts it once, within LoginCodeTTL of the write, and deletes it. The code
// is what a browser is opened with, so the hub token never appears in a
// process's arguments. Codes older than LoginCodeTTL are swept on the way.
func WriteLoginCode(dir string) (string, error) {
	if err := safefile.MkdirPrivate(dir); err != nil {
		return "", err
	}
	sweepLoginCodes(dir)
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	code := hex.EncodeToString(raw[:])
	f, err := safefile.OpenNoFollow(filepath.Join(dir, code), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return code, nil
}

func sweepLoginCodes(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !validLoginCode(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > LoginCodeTTL {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func validLoginCode(code string) bool {
	if len(code) != 64 {
		return false
	}
	for _, r := range code {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// consumeLoginCode reports whether code names a fresh code file in dir, and
// deletes it: only the request whose delete succeeds is accepted, so a code
// works once even when two requests race for it.
func consumeLoginCode(dir, code string) bool {
	if dir == "" || !validLoginCode(code) {
		return false
	}
	path := filepath.Join(dir, code)
	fi, err := os.Lstat(path) //nolint:gosec // G703: code is checked by validLoginCode to be a bare hex name
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	fresh := time.Since(fi.ModTime()) <= LoginCodeTTL
	if err := os.Remove(path); err != nil { //nolint:gosec // G703: as above
		return false
	}
	return fresh
}

// sessionValue is the session cookie's value for this hub's token.
func (s *server) sessionValue() string { return s.derived(sessionLabel) }

func (s *server) derived(label string) string {
	m := hmac.New(sha256.New, []byte(s.Token))
	m.Write([]byte(label))
	return hex.EncodeToString(m.Sum(nil))
}

// sessionOK reports whether r is from a page with a session: it carries the
// cookie and, when it asks for data, the page key too.
func (s *server) sessionOK(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.sessionValue())) == 1 &&
		pagekey.OK(r, s.derived(pageLabel))
}

// authorisedRead reports whether r may read: it carries a valid session
// cookie or the hub token in HubAuthHeader.
func (s *server) authorisedRead(r *http.Request) bool {
	return s.tokenOK(r)
}

// read wraps a route that answers with project data.
func (s *server) read(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorisedRead(r) {
			writeLoginNeeded(w)
			return
		}
		h(w, r)
	}
}

func writeLoginNeeded(w http.ResponseWriter) {
	writeErr(w, http.StatusUnauthorized,
		"this page has no hub session: open the link 'graphlume ui' prints (or run 'graphlume ui --open')",
		map[string]any{"code": "hub_login", "fix": "graphlume ui --open"})
}

// login turns a hub token in the address (?hub_token=…) or a one-time code
// (/login?code=…) into the session cookie and the page key, then sends the
// browser on to the same page without the credential in its address. A wrong token sets no
// cookie but still leaves the address; a wrong, used or stale code is a 401.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var ok bool
	var next string
	if r.URL.Path == "/login" {
		if !consumeLoginCode(s.LoginDir, q.Get("code")) {
			writeErr(w, http.StatusUnauthorized,
				"this login code is unknown, used or expired; run 'graphlume ui --open' again",
				map[string]any{"code": "hub_login", "fix": "graphlume ui --open"})
			return
		}
		ok = true
		next = localPath(q.Get("next"))
	} else {
		ok = s.Token != "" && subtle.ConstantTimeCompare([]byte(q.Get("hub_token")), []byte(s.Token)) == 1
		q.Del("hub_token")
		next = r.URL.EscapedPath()
		if rest := q.Encode(); rest != "" {
			next += "?" + rest
		}
		// The request's own path can read as another host ("//host/").
		next = localPath(next)
	}
	if ok {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: served over plain HTTP on loopback, where Secure would drop the cookie; HttpOnly and SameSite=Strict are set
			Name: SessionCookie, Value: s.sessionValue(), Path: "/",
			HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		pagekey.Login(w, next, s.derived(pageLabel))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, next, http.StatusFound) //nolint:gosec // G710: localPath keeps next a path on this hub
}

// localPath is p when it is a path on this hub, otherwise "/": a login never
// sends the browser to another site.
func localPath(p string) string {
	// A browser drops tabs and other control characters from an address,
	// so "/<TAB>/host" would become "//host", another site.
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || strings.ContainsFunc(p, unicode.IsControl) {
		return "/"
	}
	return p
}

// withLogin sends a GET whose address carries the hub token to login before
// any route sees it.
func (s *server) withLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Query().Has("hub_token") {
			s.login(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
