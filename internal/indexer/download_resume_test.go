package indexer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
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
			if err := fetchVerified(context.Background(), "http://127.0.0.1"+strings.TrimPrefix(ts.URL, "http://127.0.0.1"), digest(body), dest, 0o700, "tool"); err != nil {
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
	err := fetchVerified(context.Background(), ts.URL, digest([]byte("something else")), dest, 0o700, "tool")
	if err == nil {
		t.Fatal("a wrong digest was accepted after a resume")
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
	err := fetchVerified(context.Background(), ts.URL, digest(nil), filepath.Join(t.TempDir(), "x"), 0o700, "x")
	if err == nil || atomic.LoadInt32(&calls) != 1 {
		t.Errorf("err %v after %d requests, want one failed request", err, calls)
	}
}
