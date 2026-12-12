package cli

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// studioCookie is the session cookie a Studio visit trades the login token for.
const studioCookie = "gl_studio"

// studioGate keeps Studio to the user who started it. A loopback port is open
// to every account on the machine; Studio answers only a request that holds
// the session cookie, which the per-run token (printed in the login URL and
// kept in a 0600 file) is traded for. Anything else gets 401.
type studioGate struct {
	token   string
	session string
	next    http.Handler
}

func newStudioGate(token string, next http.Handler) http.Handler {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("studio: no randomness: " + err.Error())
	}
	return &studioGate{token: token, session: hex.EncodeToString(b), next: next}
}

func (s *studioGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(studioCookie); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) == 1 {
		s.next.ServeHTTP(w, r)
		return
	}
	if t := r.URL.Query().Get("token"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: served over plain HTTP on loopback, where Secure would drop the cookie; HttpOnly and SameSite=Strict are set
			Name: studioCookie, Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		http.Redirect(w, r, withoutToken(r.URL), http.StatusSeeOther) //nolint:gosec // G710: withoutToken keeps the target a path on this server
		return
	}
	w.Header().Set("WWW-Authenticate", `Cookie realm="graphlume-studio"`)
	http.Error(w, "this Studio needs the URL 'graphlume studio' printed; it belongs to the user who started it", http.StatusUnauthorized)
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
