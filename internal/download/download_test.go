package download

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// cuttingServer serves body, dropping the connection after cut bytes on the
// first request. honourRange decides whether later requests get 206 for a
// Range header or the whole file again.
func cuttingServer(t *testing.T, body []byte, cut int, honourRange bool) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		start := 0
		if rg := r.Header.Get("Range"); rg != "" && honourRange {
			v := strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-")
			start, _ = strconv.Atoi(v)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusOK)
		}
		if n == 1 {
			_, _ = w.Write(body[:cut])
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		_, _ = w.Write(body[start:])
	}))
	t.Cleanup(ts.Close)
	return ts, &calls
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// TestADownloadCutPartWayResumes: an 85 MB release was reset twice over an
// ordinary connection; the download picks up where it stopped and is checked
// as a whole.
func TestADownloadCutPartWayResumes(t *testing.T) {
	body := bytes.Repeat([]byte("graphlume-"), 50_000)
	for _, honour := range []bool{true, false} {
		t.Run(fmt.Sprintf("range=%v", honour), func(t *testing.T) {
			ts, calls := cuttingServer(t, body, len(body)/3, honour)
			dest := filepath.Join(t.TempDir(), "tool")
			if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Dest: dest, Mode: 0o700, What: "tool"}); err != nil {
				t.Fatalf("download: %v", err)
			}
			got, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, body) {
				t.Fatalf("got %d bytes, want %d intact", len(got), len(body))
			}
			if atomic.LoadInt32(calls) < 2 {
				t.Errorf("no retry happened (%d requests)", *calls)
			}
		})
	}
}

// TestAResumedDownloadIsStillVerified: resuming never skips the digest.
func TestAResumedDownloadIsStillVerified(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 300_000)
	ts, _ := cuttingServer(t, body, 1000, true)
	dest := filepath.Join(t.TempDir(), "tool")
	err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest([]byte("something else")), Dest: dest, Mode: 0o700, What: "tool"})
	if err == nil {
		t.Fatal("a wrong digest was accepted after a resume")
	}
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("the rejected download was left on disk")
	}
}

// TestANotFoundIsNotRetried: a 404 will not change on retry.
func TestANotFoundIsNotRetried(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.NotFound(w, nil)
	}))
	defer ts.Close()
	err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(nil), Dest: filepath.Join(t.TempDir(), "x"), Mode: 0o700, What: "x"})
	if err == nil || atomic.LoadInt32(&calls) != 1 {
		t.Errorf("err %v after %d requests, want one failed request", err, calls)
	}
}

// countingServer answers every request with body and counts them.
func countingServer(t *testing.T, body []byte) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write(body)
	}))
	t.Cleanup(ts.Close)
	return ts, &calls
}

// TestOfflineNeverDials: GRAPHLUME_OFFLINE=1 refuses before any request,
// with an error that names the variable.
func TestOfflineNeverDials(t *testing.T) {
	for _, v := range []string{"1", "true", "YES", " on "} {
		t.Run(v, func(t *testing.T) {
			t.Setenv(OfflineEnv, v)
			ts, calls := countingServer(t, []byte("x"))
			dest := filepath.Join(t.TempDir(), "x")
			// A non-loopback URL: loopback is not the network, so an offline
			// bundle may be served from it (TestOfflinePermitsLoopback).
			_ = ts
			err := Verified(context.Background(), Request{URL: "https://example.invalid/x", SHA256: digest([]byte("x")), Dest: dest, What: "x"})
			if !errors.Is(err, ErrOffline) || !strings.Contains(err.Error(), OfflineEnv) {
				t.Fatalf("err = %v, want ErrOffline naming %s", err, OfflineEnv)
			}
			if n := atomic.LoadInt32(calls); n != 0 {
				t.Errorf("%d requests made while offline", n)
			}
			if _, statErr := os.Stat(dest); statErr == nil {
				t.Error("a file was created while offline")
			}
		})
	}
	for _, v := range []string{"", "0", "false", "no"} {
		t.Setenv(OfflineEnv, v)
		if Offline() {
			t.Errorf("%s=%q reads as offline", OfflineEnv, v)
		}
	}
}

// TestOnlyHTTPSOrLoopbackIsFetched: plain http is refused unless the host is
// exactly a loopback name, so http://127.0.0.1.example.com is not "local".
func TestOnlyHTTPSOrLoopbackIsFetched(t *testing.T) {
	for _, u := range []string{
		"http://example.com/x", "http://127.0.0.1.example.com/x", "http://localhost.example.com/x",
		"ftp://127.0.0.1/x", "file:///etc/passwd", "://bad", "",
	} {
		if AllowedURL(u) {
			t.Errorf("AllowedURL(%q) = true", u)
		}
		err := Verified(context.Background(), Request{URL: u, SHA256: digest(nil), Dest: filepath.Join(t.TempDir(), "x")})
		if err == nil || !errors.Is(err, ErrInsecureURL) {
			t.Errorf("Verified(%q) = %v, want ErrInsecureURL", u, err)
		}
	}
	for _, u := range []string{"https://example.com/x", "http://127.0.0.1:8080/x", "http://localhost/x", "http://[::1]:9/x"} {
		if !AllowedURL(u) {
			t.Errorf("AllowedURL(%q) = false", u)
		}
	}
}

// TestAKnownSizeIsEnforced: a body shorter or longer than the pinned size
// is not the pinned file, and nothing is left behind.
func TestAKnownSizeIsEnforced(t *testing.T) {
	body := []byte("pinned-bytes")
	ts, _ := countingServer(t, append(append([]byte{}, body...), "-and-more"...))
	dest := filepath.Join(t.TempDir(), "x")
	err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Size: int64(len(body)) - 1, Dest: dest})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("a wrong-size download was left on disk")
	}
	// The exact size and digest pass even though the server sends more.
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Size: int64(len(body)), Dest: dest}); err != nil {
		t.Fatalf("exact size: %v", err)
	}
}

// TestACancelledDownloadLeavesNoPartial: cancelling part way removes the
// partial file.
func TestACancelledDownloadLeavesNoPartial(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "2000000")
		_, _ = w.Write(bytes.Repeat([]byte("p"), 100_000))
		w.(http.Flusher).Flush()
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	defer ts.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()
	dir := t.TempDir()
	dest := filepath.Join(dir, "partial")
	err := Verified(ctx, Request{URL: ts.URL, SHA256: digest(nil), Dest: dest})
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left %d files behind after a cancel", len(entries))
	}
}

func sri512(b []byte) string {
	h := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(h[:])
}

func TestVerifiedAcceptsSHA512Alone(t *testing.T) {
	body := []byte("tarball bytes")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	dest := filepath.Join(t.TempDir(), "f")
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA512: sri512(body), Dest: dest, What: "f"}); err != nil {
		t.Fatalf("Verified: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "g")
	err := Verified(context.Background(), Request{URL: ts.URL, SHA512: sri512([]byte("other")), Dest: bad, What: "g"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, statErr := os.Stat(bad); !os.IsNotExist(statErr) {
		t.Fatal("mismatched file left on disk")
	}
}

func TestVerifiedRefusesWithNoDigest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer ts.Close()
	err := Verified(context.Background(), Request{URL: ts.URL, Dest: filepath.Join(t.TempDir(), "f"), What: "f"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch for an unpinned download", err)
	}
}

func TestVerifiedChecksBothDigestsWhenBothPinned(t *testing.T) {
	body := []byte("both")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), SHA512: sri512([]byte("not it")),
		Dest: filepath.Join(t.TempDir(), "f"), What: "f"})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("a wrong SHA-512 was ignored because the SHA-256 matched: %v", err)
	}
}

func TestOfflinePermitsLoopback(t *testing.T) {
	body := []byte("local")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer ts.Close()
	t.Setenv(OfflineEnv, "1")
	if err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Dest: filepath.Join(t.TempDir(), "f"), What: "f"}); err != nil {
		t.Fatalf("a loopback fetch was refused offline: %v", err)
	}
	err := Verified(context.Background(), Request{URL: "https://example.invalid/x", SHA256: digest(body), Dest: filepath.Join(t.TempDir(), "g"), What: "g"})
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("a network fetch was allowed offline: %v", err)
	}
}

// TestAClientErrorIsNotTransient: a 4xx answer will not change on retry, so
// it is not reported as transient. 404 and 410 are not_found; another 4xx is
// invalid. 408 and 429 do change on retry, and are retried.
func TestAClientErrorIsNotTransient(t *testing.T) {
	for _, c := range []struct {
		status int
		kind   errs.Kind
		calls  int32
	}{
		{http.StatusNotFound, errs.KindNotFound, 1},
		{http.StatusGone, errs.KindNotFound, 1},
		{http.StatusForbidden, errs.KindInvalid, 1},
		{http.StatusTooManyRequests, errs.KindTransient, attempts},
	} {
		t.Run(strconv.Itoa(c.status), func(t *testing.T) {
			var calls int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&calls, 1)
				w.WriteHeader(c.status)
			}))
			defer ts.Close()
			dest := filepath.Join(t.TempDir(), "x")
			err := Verified(context.Background(), Request{URL: ts.URL, SHA256: digest(nil), Dest: dest, What: "x"})
			if got := errs.KindOf(err); got != c.kind {
				t.Errorf("HTTP %d: kind %q (%v), want %q", c.status, got, err, c.kind)
			}
			if errors.Is(err, ErrChecksumMismatch) {
				t.Errorf("HTTP %d reported as a checksum mismatch: %v", c.status, err)
			}
			if n := atomic.LoadInt32(&calls); n != c.calls {
				t.Errorf("HTTP %d: %d requests, want %d", c.status, n, c.calls)
			}
		})
	}
}

// TestAnUnpinnedSizeOverTheCapIsTooLarge: with no pinned size, a body over
// the cap is refused as too large, not cut at the cap and then reported as
// a checksum mismatch.
func TestAnUnpinnedSizeOverTheCapIsTooLarge(t *testing.T) {
	body := []byte("0123456789")
	ts, _ := countingServer(t, body)
	dest := filepath.Join(t.TempDir(), "x")
	err := verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Dest: dest, What: "x"}, int64(len(body))-1)
	if !errors.Is(err, ErrTooLarge) || errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if got := errs.KindOf(err); got != errs.KindUnsupported {
		t.Errorf("kind %q, want unsupported", got)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("an oversize download was left on disk")
	}
	// Exactly the cap is accepted.
	if err := verified(context.Background(), Request{URL: ts.URL, SHA256: digest(body), Dest: dest, What: "x"}, int64(len(body))); err != nil {
		t.Fatalf("a body of exactly the cap: %v", err)
	}
}
