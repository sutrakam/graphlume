package download

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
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
