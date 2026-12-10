package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// /readyz says whether the server can answer from an index and how old that
// index is, with no credential, like /healthz.
func TestReadyzReportsFreshness(t *testing.T) {
	parallelTest(t)
	indexed := time.Now().Add(-90 * time.Second).UTC().Truncate(time.Second)
	var failing bool
	opts := httpServeOptions{
		Token: testToken,
		Ready: func(context.Context) (time.Time, error) {
			if failing {
				return time.Time{}, errors.New("no index")
			}
			return indexed, nil
		},
	}
	h := newHTTPHandler(sdk.NewServer(&sdk.Implementation{Name: "t", Version: "0"}, nil), nil, opts,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	status, body := restDo(t, http.MethodGet, ts.URL+readyPath, "", nil)
	if status != http.StatusOK {
		t.Fatalf("readyz = %d %q, want 200", status, body)
	}
	var got struct {
		Status     string `json:"status"`
		IndexedAt  string `json:"indexed_at"`
		AgeSeconds int64  `json:"age_seconds"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("readyz body %q: %v", body, err)
	}
	if got.Status != "ready" || got.IndexedAt != indexed.Format(time.RFC3339) || got.AgeSeconds < 90 || got.AgeSeconds > 120 {
		t.Errorf("readyz = %+v", got)
	}

	failing = true
	status, body = restDo(t, http.MethodGet, ts.URL+readyPath, "", nil)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, `"not_ready"`) {
		t.Errorf("without an index: %d %q, want 503 not_ready", status, body)
	}
	if strings.Contains(body, "no index") {
		t.Errorf("the probe leaks the internal error: %q", body)
	}
	if status, _ := restDo(t, http.MethodPost, ts.URL+readyPath, "", nil); status != http.StatusMethodNotAllowed {
		t.Errorf("POST readyz = %d, want 405", status)
	}
}
