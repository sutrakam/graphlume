package download

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// A test that reaches for the network is refused before a byte is sent, so a
// test that should have been offline fails loudly instead of downloading.
func TestATestCannotDownloadFromTheNetwork(t *testing.T) {
	t.Setenv(TestNetworkEnv, "")
	t.Setenv(OfflineEnv, "")
	err := Verified(context.Background(), Request{
		URL:    "https://example.com/tool.tar.gz",
		SHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		Dest:   filepath.Join(t.TempDir(), "tool"),
		What:   "a tool",
	})
	if !errors.Is(err, ErrNetworkInTest) {
		t.Fatalf("err = %v, want ErrNetworkInTest", err)
	}
}

func TestLoopbackIsAllowedInTests(t *testing.T) {
	if networkBlockedInTest("http://127.0.0.1:8080/x") || networkBlockedInTest("https://localhost/x") {
		t.Fatal("a loopback test server was refused")
	}
}

func TestTheOptInAllowsTheNetwork(t *testing.T) {
	t.Setenv(TestNetworkEnv, "1")
	if networkBlockedInTest("https://example.com/x") {
		t.Fatal("GRAPHLUME_TEST_NETWORK=1 did not allow the network")
	}
}

// A loopback server is allowed, but where it redirects is not: the guard
// holds for every hop, so a fixture that bounces to a real host is refused.
func TestARedirectOutOfLoopbackIsRefusedInTests(t *testing.T) {
	t.Setenv(TestNetworkEnv, "")
	t.Setenv(OfflineEnv, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.invalid/tool.tar.gz", http.StatusFound)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := Verified(ctx, Request{
		URL:    srv.URL + "/tool.tar.gz",
		SHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		Dest:   filepath.Join(t.TempDir(), "tool"),
		What:   "a tool",
	})
	if !errors.Is(err, ErrNetworkInTest) {
		t.Fatalf("err = %v, want ErrNetworkInTest", err)
	}
}
