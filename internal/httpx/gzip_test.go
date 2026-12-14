package httpx

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fetched is the part of a response these tests read: its headers and its
// body as the recorder kept it.
type fetched struct {
	Header http.Header
	Body   io.Reader
}

func fetch(t *testing.T, h http.Handler, acceptGzip bool) fetched {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if acceptGzip {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	return fetched{Header: res.Header, Body: rec.Body}
}

func body(t *testing.T, resp fetched) string {
	t.Helper()
	r := resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		r = zr
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGzipNegotiated(t *testing.T) {
	big := `{"v":"` + strings.Repeat("x", 2000) + `"}`
	small := `{"v":1}`
	handler := func(payload, ct string) http.Handler {
		return Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = io.WriteString(w, payload)
		}))
	}

	resp := fetch(t, handler(big, "application/json"), true)
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("a 2 KB JSON body was not compressed: %v", resp.Header)
	}
	if got := body(t, resp); got != big {
		t.Errorf("compressed body does not round-trip")
	}
	if resp = fetch(t, handler(big, "application/json"), false); resp.Header.Get("Content-Encoding") != "" || body(t, resp) != big {
		t.Errorf("a client that did not accept gzip got an encoded body")
	}
	if resp = fetch(t, handler(small, "application/json"), true); resp.Header.Get("Content-Encoding") != "" || body(t, resp) != small {
		t.Errorf("a body under 1 KB was compressed")
	}
	if resp = fetch(t, handler(big, "text/plain"), true); resp.Header.Get("Content-Encoding") != "" {
		t.Errorf("a non-JSON body was compressed")
	}

	sse := "event: m\ndata: {}\n\n"
	resp = fetch(t, handler(sse, "text/event-stream"), true)
	if resp.Header.Get("Content-Encoding") != "gzip" || body(t, resp) != sse {
		t.Errorf("an event stream was not compressed and round-tripped: %v", resp.Header)
	}
}

func TestGzipStreamFlushesEachEvent(t *testing.T) {
	h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
	}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	if !rec.Flushed {
		t.Error("Flush did not reach the underlying writer")
	}
}

// An event stream that flushes its headers before writing (as the hub's
// events route does) is still compressed.
func TestGzipStreamFlushedBeforeWriting(t *testing.T) {
	sse := "event: m\ndata: {}\n\n"
	h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, sse)
		w.(http.Flusher).Flush()
	}))
	resp := fetch(t, h, true)
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("a stream flushed before its first write was not compressed: %v", resp.Header)
	}
	if got := body(t, resp); got != sse {
		t.Errorf("body %q, want %q", got, sse)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"":            false,
		"gzip":        true,
		"br, gzip":    true,
		"GZIP;q=0.5":  true,
		"gzip;q=0":    false,
		"identity":    false,
		"deflate, br": false,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if header != "" {
			r.Header.Set("Accept-Encoding", header)
		}
		if got := AcceptsGzip(r); got != want {
			t.Errorf("Accept-Encoding %q: AcceptsGzip = %v, want %v", header, got, want)
		}
	}
}
