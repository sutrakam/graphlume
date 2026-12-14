package portal

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/httpx"
)

// fetchEncoded sends one request with the Accept-Encoding given (which also
// stops the client from decompressing for itself) and returns the response
// and its body as sent.
func fetchEncoded(t *testing.T, ts *httptest.Server, method, path, encoding string, more map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", encoding)
	for k, v := range more {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// varyNamesAcceptEncodingOnce reports whether the Vary values name
// Accept-Encoding exactly once (httpx.Gzip adds it too; it must not repeat).
func varyNamesAcceptEncodingOnce(h http.Header) bool {
	n := 0
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				n++
			}
		}
	}
	return n == 1
}

// servedPaths are the page and the hashed script and stylesheet it names.
func servedPaths(t *testing.T, ts *httptest.Server) []string {
	t.Helper()
	page := get(t, ts, "/", nil)
	refs := hashedRef.FindAllStringSubmatch(page.body, -1)
	if len(refs) != 2 {
		t.Fatalf("the page names %d hashed assets, want its script and stylesheet", len(refs))
	}
	return []string{"/", "/" + refs[0][1], "/" + refs[1][1]}
}

func TestPageScriptAndStylesAreSentGzipped(t *testing.T) {
	ts := serve(t)
	for _, p := range servedPaths(t, ts) {
		plainResp, plain := fetchEncoded(t, ts, http.MethodGet, p, "identity", nil) //nolint:bodyclose // fetchEncoded reads and closes the body
		zipResp, zipped := fetchEncoded(t, ts, http.MethodGet, p, "gzip", nil)      //nolint:bodyclose // fetchEncoded reads and closes the body
		if got := zipResp.Header.Get("Content-Encoding"); got != "gzip" {
			t.Errorf("GET %s accepting gzip: Content-Encoding %q, want gzip", p, got)
			continue
		}
		if got := plainResp.Header.Get("Content-Encoding"); got != "" {
			t.Errorf("GET %s accepting identity: Content-Encoding %q, want none", p, got)
		}
		if !bytes.Equal(gunzip(t, zipped), plain) {
			t.Errorf("GET %s: the gzip body does not decompress to the plain body", p)
		}
		if len(zipped) >= len(plain) {
			t.Errorf("GET %s: gzip %d bytes, plain %d: not smaller", p, len(zipped), len(plain))
		}
		if zipResp.ContentLength != int64(len(zipped)) {
			t.Errorf("GET %s gzip: Content-Length %d, body %d", p, zipResp.ContentLength, len(zipped))
		}
		if plainResp.ContentLength != int64(len(plain)) {
			t.Errorf("GET %s plain: Content-Length %d, body %d", p, plainResp.ContentLength, len(plain))
		}
		for _, r := range []*http.Response{plainResp, zipResp} {
			if !varyNamesAcceptEncodingOnce(r.Header) {
				t.Errorf("GET %s: Vary %q, want Accept-Encoding named once", p, r.Header.Values("Vary"))
			}
			if r.Header.Get("Content-Security-Policy") == "" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("GET %s: the Guard headers are missing: %v", p, r.Header)
			}
		}
		if a, b := zipResp.Header.Get("Content-Type"), plainResp.Header.Get("Content-Type"); a != b || a == "" {
			t.Errorf("GET %s: Content-Type gzip %q, plain %q", p, a, b)
		}
		if a, b := zipResp.Header.Get("Cache-Control"), plainResp.Header.Get("Cache-Control"); a != b {
			t.Errorf("GET %s: Cache-Control gzip %q, plain %q", p, a, b)
		}
	}
}

func TestHeadNamesTheGzippedLength(t *testing.T) {
	ts := serve(t)
	p := servedPaths(t, ts)[1]
	_, zipped := fetchEncoded(t, ts, http.MethodGet, p, "gzip", nil)   //nolint:bodyclose // fetchEncoded reads and closes the body
	head, body := fetchEncoded(t, ts, http.MethodHead, p, "gzip", nil) //nolint:bodyclose // fetchEncoded reads and closes the body
	if head.Header.Get("Content-Encoding") != "gzip" || head.ContentLength != int64(len(zipped)) || len(body) != 0 {
		t.Errorf("HEAD %s: Content-Encoding %q, Content-Length %d (GET sent %d), body %d bytes",
			p, head.Header.Get("Content-Encoding"), head.ContentLength, len(zipped), len(body))
	}
}

func TestARangeIsAnsweredFromThePlainBytes(t *testing.T) {
	ts := serve(t)
	p := servedPaths(t, ts)[1]
	resp, body := fetchEncoded(t, ts, http.MethodGet, p, "gzip", map[string]string{"Range": "bytes=0-9"}) //nolint:bodyclose // fetchEncoded reads and closes the body
	if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Encoding") != "" || len(body) != 10 {
		t.Errorf("ranged GET %s: status %d, Content-Encoding %q, %d bytes; want 206, none, 10",
			p, resp.StatusCode, resp.Header.Get("Content-Encoding"), len(body))
	}
}

func TestGzipRefusedOrSmallStaysPlain(t *testing.T) {
	ts := serve(t)
	p := servedPaths(t, ts)[1]
	if resp, _ := fetchEncoded(t, ts, http.MethodGet, p, "gzip;q=0", nil); resp.Header.Get("Content-Encoding") != "" { //nolint:bodyclose // fetchEncoded reads and closes the body
		t.Errorf("GET %s with gzip;q=0: Content-Encoding %q, want none", p, resp.Header.Get("Content-Encoding"))
	}
	// favicon.svg is 823 bytes: not worth compressing.
	if resp, _ := fetchEncoded(t, ts, http.MethodGet, "/favicon.svg", "gzip", nil); resp.Header.Get("Content-Encoding") != "" { //nolint:bodyclose // fetchEncoded reads and closes the body
		t.Errorf("GET /favicon.svg: Content-Encoding %q, want none", resp.Header.Get("Content-Encoding"))
	}
}

// The UI hub mounts Assets() behind Guard(httpx.Gzip(...)) with no
// portal.Handler around it (internal/uihub/server.go); the precompressed
// copies are Assets()'s own, so the hub serves them too.
func TestAssetsAloneServeGzipAsTheHubMountsThem(t *testing.T) {
	ts := httptest.NewServer(Guard(httpx.Gzip(Assets())))
	t.Cleanup(ts.Close)
	p := servedPaths(t, ts)[1]
	resp, zipped := fetchEncoded(t, ts, http.MethodGet, p, "gzip", nil) //nolint:bodyclose // fetchEncoded reads and closes the body
	if resp.Header.Get("Content-Encoding") != "gzip" || resp.ContentLength != int64(len(zipped)) {
		t.Errorf("GET %s through the hub's stack: Content-Encoding %q, Content-Length %d, body %d",
			p, resp.Header.Get("Content-Encoding"), resp.ContentLength, len(zipped))
	}
}
