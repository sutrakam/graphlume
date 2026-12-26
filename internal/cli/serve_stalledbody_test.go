package cli

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/httpx"
)

// TestAStalledBodyDoesNotKeepItsConnection: net/http waits for the rest of a
// body its handler left unread, so a refused sender that stops halfway would
// hold a connection for as long as it liked.
func TestAStalledBodyDoesNotKeepItsConnection(t *testing.T) {
	t.Cleanup(httpx.SetBodyTimeoutForTest(300 * time.Millisecond))
	hs := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hooks/sync/x" {
			read := httpx.LimitBodyTime(w)
			_, err := io.ReadAll(r.Body)
			read(err)
		}
		http.Error(w, "refused", http.StatusUnauthorized)
	}))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })
	for _, path := range []string{"/hooks/sync/x", "/mcp"} {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nx"); err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.ReadAll(c); err != nil {
			t.Errorf("%s: the connection was still open after 5 s: %v", path, err)
		}
		_ = c.Close()
	}
}
