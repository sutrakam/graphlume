package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// TestStandingConsentWithoutCacheAsksBeforeDownloading: the user config
// already consents to the pinned asset, but the cache does not hold it. With
// no terminal and no --yes, `init --all` must not dial (plan §4: "Skips,
// printing one line ... No network"); a terminal is asked; --yes and
// `semantic enable` fetch it.
func TestStandingConsentWithoutCacheAsksBeforeDownloading(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	if err := config.RecordSemanticConsent(e.userConfig, pin.ModelID, pin.SHA256); err != nil {
		t.Fatal(err)
	}

	out, err := Enable(context.Background(), Ask{}, e.opts(pin, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if out.Enabled || !strings.Contains(out.Skipped, "graphlume semantic enable") || !strings.Contains(out.Skipped, "not in the cache") {
		t.Fatalf("no terminal, no --yes, standing consent, empty cache: %+v", out)
	}
	if n := srv.requests(); n != 0 {
		t.Fatalf("%d requests with no terminal and no --yes", n)
	}

	asked := 0
	no := Ask{Interactive: true, Prompt: func(context.Context, Offer) (bool, error) { asked++; return false, nil }}
	if out, err := Enable(context.Background(), no, e.opts(pin, srv.URL)); err != nil || out.Enabled {
		t.Fatalf("a terminal that answers no: %+v, %v", out, err)
	}
	if asked != 1 || srv.requests() != 0 {
		t.Fatalf("a terminal was asked %d times and %d requests were made; want 1 and 0", asked, srv.requests())
	}

	if out, err := Enable(context.Background(), Ask{AssumeYes: true}, e.opts(pin, srv.URL)); err != nil || !out.Enabled {
		t.Fatalf("--yes with standing consent: %+v, %v", out, err)
	}
	if n := srv.requests(); n != 1 {
		t.Fatalf("--yes made %d requests, want 1", n)
	}

	// Cached now: no terminal, no --yes, and still no network.
	if out, err := Enable(context.Background(), Ask{}, e.opts(pin, srv.URL)); err != nil || !out.Enabled || out.Result.Source != SourceCache {
		t.Fatalf("standing consent with the asset cached: %+v, %v", out, err)
	}
	if n := srv.requests(); n != 1 {
		t.Fatalf("a cached asset made %d more requests", n-1)
	}
}

// TestMirrorCredentialsAreNeverShown: a mirror URL holding user:password is
// used as given, but every place a URL is shown (the offer the user is asked
// to approve, and the result that is printed and reported) redacts it.
func TestMirrorCredentialsAreNeverShown(t *testing.T) {
	e := newEnv(t)
	body := asset(2048)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("user", "s3cr3t")
	mirror := u.String()

	var offered Offer
	ask := Ask{Interactive: true, Prompt: func(_ context.Context, o Offer) (bool, error) { offered = o; return true, nil }}
	out, err := Enable(context.Background(), ask, e.opts(pin, mirror))
	if err != nil {
		t.Fatal(err)
	}
	for what, s := range map[string]string{"offer URL": offered.URL, "offer": offered.String(), "result URL": out.Result.URL} {
		if strings.Contains(s, "s3cr3t") {
			t.Errorf("%s shows the mirror's password: %s", what, s)
		}
	}
	if !strings.Contains(out.Result.URL, u.Host) || !strings.Contains(offered.URL, u.Host) {
		t.Errorf("the redacted URLs lost the host: offer %q, result %q", offered.URL, out.Result.URL)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(srv.reqs))
	}
	if user, pass, ok := srv.reqs[0].BasicAuth(); !ok || user != "user" || pass != "s3cr3t" {
		t.Errorf("the mirror's credentials were not sent: %q %q %v", user, pass, ok)
	}
}

// tinyModel is the committed tiny asset and a pin for its bytes.
func tinyModel(t *testing.T) ([]byte, semantic.Pin) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "tiny.glsm"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := semantic.Decode(data, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, semantic.Pin{
		ModelID: a.Header.ModelID, AssetName: "tiny.glsm", UpstreamRepo: "example/tiny", UpstreamCommit: strings.Repeat("a", 40),
		License: "MIT", Dim: a.Header.Dim, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data)),
	}
}

// TestOpenDecodesTheBytesItVerified: the runtime reads the cached model once,
// checks those bytes against the pin and decodes the same bytes. A different,
// self-consistent asset with the same model id and dim (what a swap between
// a check and a second read would load) is refused, although the format's
// own checks accept it.
func TestOpenDecodesTheBytesItVerified(t *testing.T) {
	data, pin := tinyModel(t)
	cache := t.TempDir()
	path := filepath.Join(cache, pin.AssetName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	c := consentFor(pin)
	m, got, err := Open(c, pin, cache)
	if err != nil || m == nil || got != path {
		t.Fatalf("Open of the pinned asset: %v, %q, %v", m, got, err)
	}
	if m.ModelID() != pin.ModelID || m.Dim() != pin.Dim {
		t.Fatalf("Open loaded %s dim %d", m.ModelID(), m.Dim())
	}

	// Another asset: same model id, same dim, same size, other weights.
	a, err := semantic.Decode(data, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	a.Rows[0] ^= 0x01
	other, err := semantic.Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != len(data) {
		t.Fatalf("the re-encoded asset is %d bytes, want %d", len(other), len(data))
	}
	if err := os.WriteFile(path, other, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := semantic.Load(path, semantic.Expect{ModelID: pin.ModelID, Dim: pin.Dim}); err != nil {
		t.Fatalf("the swapped asset should be well formed (the point of the test): %v", err)
	}
	if _, _, err := Open(c, pin, cache); !errors.Is(err, ErrModelMismatch) {
		t.Fatalf("Open of a self-consistent asset that is not the pinned one = %v, want ErrModelMismatch", err)
	}

	// No consent, no read.
	if _, _, err := Open(config.SemanticConsent{}, pin, cache); !errors.Is(err, ErrNotConsented) {
		t.Fatalf("Open without consent = %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(c, pin, cache); !errors.Is(err, ErrNotCached) {
		t.Fatalf("Open with nothing cached = %v", err)
	}
}
