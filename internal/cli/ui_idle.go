package cli

import (
	stdctx "context"
	"net/http"
	"sync/atomic"
	"time"
)

// hubActivity records when the hub last served a request, and how many it is
// serving now, so a hub nobody uses any more can end itself instead of running
// for weeks. A request still open is activity: an open page's events stream
// sends nothing while its tab is hidden, and the page is still there.
type hubActivity struct {
	last atomic.Int64
	open atomic.Int64
}

func newHubActivity() *hubActivity {
	a := &hubActivity{}
	a.touch()
	return a
}

func (a *hubActivity) touch() { a.last.Store(time.Now().UnixNano()) }

// Wrap marks every request to next as activity, from its start to its end.
func (a *hubActivity) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.touch()
		a.open.Add(1)
		defer func() {
			a.open.Add(-1)
			a.touch()
		}()
		next.ServeHTTP(w, r)
	})
}

// WatchIdle calls onIdle once, and returns, when no request has been open
// for idle. It checks every poll. idle <= 0 never fires: it returns when ctx ends.
func (a *hubActivity) WatchIdle(ctx stdctx.Context, idle, poll time.Duration, onIdle func()) {
	if idle <= 0 {
		<-ctx.Done()
		return
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if a.open.Load() > 0 {
				continue
			}
			if time.Since(time.Unix(0, a.last.Load())) >= idle {
				onIdle()
				return
			}
		}
	}
}
