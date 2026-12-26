package httpx

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLimitBodyTimeEndsAStalledBody: a sender that stops halfway is dropped,
// and one that finished is not cut off while its request is handled.
func TestLimitBodyTimeEndsAStalledBody(t *testing.T) {
	old := unauthenticatedBodyTimeout
	unauthenticatedBodyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { unauthenticatedBodyTimeout = old })
	got := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read := LimitBodyTime(w)
		_, err := io.ReadAll(r.Body)
		read(err)
		if err == nil {
			select {
			case <-r.Context().Done():
				err = r.Context().Err()
			case <-time.After(3 * unauthenticatedBodyTimeout):
			}
		}
		got <- err
	}))
	defer srv.Close()

	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := io.WriteString(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err == nil {
			t.Error("a stalled body was read without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled body still held the handler after 5 s")
	}

	res, err := http.Post(srv.URL, "text/plain", strings.NewReader("whole"))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if err := <-got; err != nil {
		t.Errorf("a whole body: %v", err)
	}
}
