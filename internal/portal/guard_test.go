package portal

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// guarded wraps a handler that records whether it was reached.
func guarded(reached *bool) http.Handler {
	return Guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*reached = true
		w.WriteHeader(http.StatusOK)
	}))
}

func guardRequest(remote, fetchSite string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7777/p/demo/api/v1", nil)
	req.RemoteAddr = remote
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	return req
}

func TestGuardRefusesCrossSiteFetch(t *testing.T) {
	t.Parallel()
	var reached bool
	rr := httptest.NewRecorder()
	guarded(&reached).ServeHTTP(rr, guardRequest("127.0.0.1:50000", "cross-site"))
	if rr.Code != http.StatusForbidden || reached {
		t.Fatalf("cross-site fetch: got %d, reached=%v; want 403 and not reached", rr.Code, reached)
	}
}

func TestGuardRefusesNonLoopbackRemote(t *testing.T) {
	t.Parallel()
	var reached bool
	rr := httptest.NewRecorder()
	guarded(&reached).ServeHTTP(rr, guardRequest("10.0.0.5:1234", ""))
	if rr.Code != http.StatusForbidden || reached {
		t.Fatalf("non-loopback remote: got %d, reached=%v; want 403 and not reached", rr.Code, reached)
	}
}

func TestGuardAllowsSameOrigin(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{"127.0.0.1:50000", "[::1]:50000"} {
		var reached bool
		rr := httptest.NewRecorder()
		guarded(&reached).ServeHTTP(rr, guardRequest(remote, "same-origin"))
		if rr.Code != http.StatusOK || !reached {
			t.Fatalf("%s same-origin: got %d, reached=%v; want 200 and reached", remote, rr.Code, reached)
		}
	}
}
