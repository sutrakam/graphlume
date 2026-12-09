package download

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// TestLatestReleaseTagFollowsTheRedirect: the tag is read from where the
// releases/latest redirect lands, and each request is in the ledger.
func TestLatestReleaseTagFollowsTheRedirect(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/o/r/releases/latest":
			http.Redirect(w, r, "/o/r/releases/tag/v1.2.3", http.StatusFound)
		case "/o/r/releases/tag/v1.2.3":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	ledger := filepath.Join(t.TempDir(), LedgerFile)
	SetLedger(ledger)
	defer SetLedger("")

	tag, err := LatestReleaseTag(context.Background(), ts.URL+"/o/r/releases/latest", security.Restrictions{})
	if err != nil || tag != "v1.2.3" {
		t.Fatalf("LatestReleaseTag = %q, %v; want v1.2.3", tag, err)
	}
	n, err := CountRequests(ledger, time.Time{}, time.Time{})
	if err != nil || n.Total != 2 {
		t.Errorf("ledger holds %d requests (%v), want 2: the request and its redirect", n.Total, err)
	}

	if _, err := LatestReleaseTag(context.Background(), ts.URL+"/o/r/releases/missing", security.Restrictions{}); err == nil {
		t.Error("a release page that does not redirect to a tag should be an error")
	}
	if _, err := LatestReleaseTag(context.Background(), ts.URL+"/o/r/releases/latest", security.Restrictions{DownloadsForbiddenBy: "policy"}); !errors.Is(err, security.ErrRestricted) {
		t.Errorf("a restriction should refuse the lookup, got %v", err)
	}
}

// TestUnpinnedFetchesWithoutADigest: a checksum list has no digest of its
// own; Unpinned fetches it, within its cap.
func TestUnpinnedFetchesWithoutADigest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer ts.Close()
	dest := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := Unpinned(context.Background(), Request{URL: ts.URL, Dest: dest, What: "sums"}, 100); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "0123456789" {
		t.Errorf("got %q", b)
	}
	if err := Unpinned(context.Background(), Request{URL: ts.URL, Dest: dest, What: "sums"}, 5); !errors.Is(err, ErrTooLarge) {
		t.Errorf("past the cap: err = %v, want ErrTooLarge", err)
	}
}
