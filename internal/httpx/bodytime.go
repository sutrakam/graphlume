package httpx

import (
	"net/http"
	"time"
)

// unauthenticatedBodyTimeout is how long a request whose sender is not yet
// known has to send its body.
var unauthenticatedBodyTimeout = 10 * time.Second

// LimitBodyTime gives the request unauthenticatedBodyTimeout to send its body,
// for a handler that must read it before it can check who sent it (a signed
// webhook). Call the returned function with the error of that read. After a
// whole body it lifts the deadline, which would cancel the request while it is
// handled; after an error it leaves it, so that the server does not wait for
// the rest of the body, and closes the connection.
func LimitBodyTime(w http.ResponseWriter) (read func(error)) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(unauthenticatedBodyTimeout))
	return func(err error) {
		if err != nil {
			w.Header().Set("Connection", "close")
			return
		}
		_ = rc.SetReadDeadline(time.Time{})
	}
}

// LimitUnreadBody gives a request whose handler has returned the same time to
// send what the handler left unread, which the server waits for before it
// reuses the connection.
func LimitUnreadBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(unauthenticatedBodyTimeout))
	})
}

// SetBodyTimeoutForTest shortens the timeout and returns what restores it.
func SetBodyTimeoutForTest(d time.Duration) (restore func()) {
	old := unauthenticatedBodyTimeout
	unauthenticatedBodyTimeout = d
	return func() { unauthenticatedBodyTimeout = old }
}
