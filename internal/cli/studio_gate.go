package cli

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"

	"github.com/sutrakam/graphlume/internal/pagekey"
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
	page    string // the page key (see internal/pagekey)
	next    http.Handler
}

func newStudioGate(token string, next http.Handler) http.Handler {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("studio: no randomness: " + err.Error())
	}
	return &studioGate{token: token, session: hex.EncodeToString(b), page: rand.Text(), next: next}
}

func (s *studioGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(studioCookie); err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) == 1 && pagekey.OK(r, s.page) {
		s.next.ServeHTTP(w, r)
		return
	}
	if t := r.URL.Query().Get("token"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1 {
		http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: served over plain HTTP on loopback, where Secure would drop the cookie; HttpOnly and SameSite=Strict are set
			Name: studioCookie, Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
		pagekey.Login(w, withoutToken(r.URL), s.page)
		return
	}
	w.Header().Set("WWW-Authenticate", `Cookie realm="graphlume-studio"`)
	http.Error(w, "this Studio needs the URL 'graphlume studio' printed; it belongs to the user who started it", http.StatusUnauthorized)
}
