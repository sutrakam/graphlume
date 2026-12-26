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
// webhook). Call the returned function once the body is read: the deadline
// left in place would cancel the request while it is handled.
func LimitBodyTime(w http.ResponseWriter) (read func()) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(unauthenticatedBodyTimeout))
	return func() { _ = rc.SetReadDeadline(time.Time{}) }
}
