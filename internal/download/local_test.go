package download

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestLocalWriteFailureIsNotANetworkFailure: a write to the temporary file
// that fails (here a file open for reading only; in life a full disk or a
// file-size limit) is reported as this machine's failure, which no retry of
// the network fixes, and not as a transient error of the connection.
func TestLocalWriteFailureIsNotANetworkFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "dest")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) // read-only: every write fails
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	_, done, err := fetchPart(context.Background(), srv.Client(), srv.URL, f, 0, 4096, false)
	if done || err == nil {
		t.Fatalf("a failed write reported done=%v err=%v", done, err)
	}
	var local *localError
	if !errors.As(err, &local) {
		t.Fatalf("a failed local write is %T (%v), want a localError", err, err)
	}
	var perm *permanentError
	if errors.As(err, &perm) {
		t.Fatalf("a local write error is a permanentError: %v", err)
	}
}
