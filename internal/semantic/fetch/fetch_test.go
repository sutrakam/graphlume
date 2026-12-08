package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// asset is a stand-in for a model asset: fetching verifies bytes, not what
// they encode, so any pinned bytes will do.
func asset(n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(7)).Read(b)
	return b
}

func pinFor(body []byte) semantic.Pin {
	s := sha256.Sum256(body)
	return semantic.Pin{
		ModelID: "test-model", AssetName: "test-model.glsm", UpstreamRepo: "example/test", UpstreamCommit: strings.Repeat("a", 40),
		License: "MIT", Dim: 8, SHA256: hex.EncodeToString(s[:]), Size: int64(len(body)), LicenseText: "MIT License\ntest\n",
	}
}

// server serves body at /<asset name> and records every request.
type server struct {
	*httptest.Server
	mu     sync.Mutex
	reqs   []*http.Request
	calls  atomic.Int32
	cut    int  // drop the connection after cut bytes on the first request
	ranges bool // honour Range on later requests
}

func newServer(t *testing.T, name string, body []byte) *server {
	t.Helper()
	s := &server{ranges: true}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := s.calls.Add(1)
		s.mu.Lock()
		s.reqs = append(s.reqs, r.Clone(context.Background()))
		s.mu.Unlock()
		if r.URL.Path != "/"+name {
			http.NotFound(w, r)
			return
		}
		start := 0
		if rg := r.Header.Get("Range"); rg != "" && s.ranges {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		if n == 1 && s.cut > 0 {
			_, _ = w.Write(body[:s.cut])
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		_, _ = w.Write(body[start:])
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) requests() int { return int(s.calls.Load()) }

// env isolates the user config, the cache and the network settings.
type env struct {
	cache, userConfig string
}

func newEnv(t *testing.T) env {
	t.Helper()
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(MirrorEnv, "")
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	return env{cache: filepath.Join(dir, "models"), userConfig: filepath.Join(dir, "config", "config.yml")}
}

func (e env) opts(pin semantic.Pin, mirror string) Options {
	return Options{Pin: pin, CacheDir: e.cache, Mirror: mirror, UserConfig: e.userConfig}
}

func (e env) consent(t *testing.T) config.SemanticConsent {
	t.Helper()
	c, err := config.ReadSemanticConsent(e.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// cacheFiles lists the cache, leaving out the empty lock file a download
// takes (lockName): it holds nothing, and stays so that every process locks
// the same file.
func (e env) cacheFiles(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, n := range e.allCacheFiles(t) {
		if !strings.HasSuffix(n, ".lock") {
			names = append(names, n)
		}
	}
	return names
}

func (e env) allCacheFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(e.cache)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	return names
}

// TestInitNonInteractiveDefaultsOffAndMakesNoRequest: no terminal and no
// --yes means semantic search stays off, one line says how to enable it, and
// nothing is fetched, cached or recorded.
func TestInitNonInteractiveDefaultsOffAndMakesNoRequest(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	out, err := Enable(context.Background(), Ask{}, e.opts(pin, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if out.Enabled || !strings.Contains(out.Skipped, "graphlume semantic enable") || strings.Contains(out.Skipped, "\n") {
		t.Errorf("outcome %+v, want a one-line skip naming `graphlume semantic enable`", out)
	}
	if n := srv.requests(); n != 0 {
		t.Errorf("%d requests without consent", n)
	}
	if e.consent(t).Enabled || len(e.cacheFiles(t)) != 0 {
		t.Errorf("consent %+v, cache %v", e.consent(t), e.cacheFiles(t))
	}
	if _, err := os.Stat(e.userConfig); err == nil {
		t.Error("a user config was written without consent")
	}
}

// TestInitAllYesDownloadsPinnedModel: --yes downloads the pinned asset,
// verifies it, renames it into the cache with its licence, and records the
// consent in the user config only; a second run is a cache hit.
func TestInitAllYesDownloadsPinnedModel(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	out, err := Enable(context.Background(), Ask{AssumeYes: true}, e.opts(pin, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(e.cache, pin.AssetName)
	if !out.Enabled || out.Result.Path != want || out.Result.Source != SourceMirror {
		t.Errorf("outcome %+v", out)
	}
	if got, _ := os.ReadFile(want); !bytes.Equal(got, body) {
		t.Error("cached asset differs from the pinned bytes")
	}
	if lic, _ := os.ReadFile(want + ".LICENSE"); string(lic) != pin.LicenseText {
		t.Errorf("licence beside the asset is %q", lic)
	}
	if files := e.cacheFiles(t); len(files) != 2 {
		t.Errorf("cache holds %v, want the asset and its licence only", files)
	}
	if !e.consent(t).Covers(pin.ModelID, pin.SHA256) {
		t.Errorf("consent not recorded: %+v", e.consent(t))
	}
	again, err := Enable(context.Background(), Ask{}, e.opts(pin, srv.URL))
	if err != nil || !again.Enabled || again.Result.Source != SourceCache {
		t.Errorf("second enable: %+v, %v", again, err)
	}
	if n := srv.requests(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// TestInitAllNoSemanticSkipsModel: --no-semantic wins over --yes.
func TestInitAllNoSemanticSkipsModel(t *testing.T) {
	e := newEnv(t)
	body := asset(64)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	out, err := Enable(context.Background(), Ask{Decline: true, AssumeYes: true, Explicit: true}, e.opts(pin, srv.URL))
	if err != nil || out.Enabled || out.Skipped == "" || srv.requests() != 0 {
		t.Errorf("outcome %+v, %v after %d requests", out, err, srv.requests())
	}
}

// TestSemanticRejectsBadChecksum: one corrupt byte. The temporary file is
// removed, nothing is cached, consent is not recorded, and the error is a
// checksum mismatch.
func TestSemanticRejectsBadChecksum(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	bad := bytes.Clone(body)
	bad[1000] ^= 0x01
	srv := newServer(t, pin.AssetName, bad)
	out, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL))
	if !errors.Is(err, download.ErrChecksumMismatch) || out.Enabled {
		t.Fatalf("outcome %+v, err %v; want ErrChecksumMismatch", out, err)
	}
	if files := e.cacheFiles(t); len(files) != 0 {
		t.Errorf("left %v in the cache", files)
	}
	if c := e.consent(t); c.Enabled || c.ConsentedSHA256 != "" {
		t.Errorf("consent recorded for a bad download: %+v", c)
	}
}

// TestSemanticDownloadResumesAfterCut: a connection reset part way is
// resumed with a Range request and the whole file is still verified.
func TestSemanticDownloadResumesAfterCut(t *testing.T) {
	e := newEnv(t)
	body := asset(300_000)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	srv.cut = 100_000
	res, err := Ensure(context.Background(), e.opts(pin, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(res.Path); !bytes.Equal(got, body) {
		t.Fatal("resumed asset differs")
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.reqs) < 2 || srv.reqs[1].Header.Get("Range") == "" {
		t.Errorf("no resumed range request among %d requests", len(srv.reqs))
	}
}

// TestSemanticDownloadCancelledLeavesNoPartial: cancelling mid-body leaves
// neither a partial file nor consent.
func TestSemanticDownloadCancelledLeavesNoPartial(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	pin.Size = 4_000_000
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "4000000")
		_, _ = w.Write(body)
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
	_, err := Enable(ctx, Ask{Explicit: true}, e.opts(pin, ts.URL))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if files := e.cacheFiles(t); len(files) != 0 {
		t.Errorf("left %v in the cache after a cancel", files)
	}
	if e.consent(t).Enabled {
		t.Error("consent recorded for a cancelled download")
	}
}

// seed puts a verified asset in the cache the way a download would.
func seed(t *testing.T, e env, pin semantic.Pin, body []byte) {
	t.Helper()
	srv := newServer(t, pin.AssetName, body)
	if _, err := Ensure(context.Background(), e.opts(pin, srv.URL)); err != nil {
		t.Fatal(err)
	}
}

// TestOfflineUsesCacheAndNeverDials: with the asset cached, offline is a
// cache hit and no request is made.
func TestOfflineUsesCacheAndNeverDials(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	seed(t, e, pin, body)
	t.Setenv(download.OfflineEnv, "1")
	srv := newServer(t, pin.AssetName, body)
	out, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL))
	if err != nil || !out.Enabled || out.Result.Source != SourceCache {
		t.Fatalf("offline enable: %+v, %v", out, err)
	}
	if path, err := Locate(e.consent(t), pin, e.cache); err != nil || path != out.Result.Path {
		t.Errorf("Locate = %q, %v", path, err)
	}
	if n := srv.requests(); n != 0 {
		t.Errorf("%d requests while offline", n)
	}
}

// TestOfflineWithoutCacheFailsClearly: offline and not cached is an
// ErrOffline that says what to do, with no request and no consent. The
// mirror is a network host (it is never dialled): a loopback one is not the
// network, see TestOfflinePermitsALoopbackMirror.
func TestOfflineWithoutCacheFailsClearly(t *testing.T) {
	e := newEnv(t)
	body := asset(64)
	pin := pinFor(body)
	const remote = "https://models.invalid/"
	t.Setenv(download.OfflineEnv, "1")
	_, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, remote))
	if !errors.Is(err, download.ErrOffline) {
		t.Fatalf("err = %v, want ErrOffline", err)
	}
	for _, s := range []string{download.OfflineEnv, "--model-dir", pin.AssetName, e.cache} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %q", err, s)
		}
	}
	if e.consent(t).Enabled || len(e.cacheFiles(t)) != 0 {
		t.Errorf("consent %+v, cache %v", e.consent(t), e.cacheFiles(t))
	}
	// Options.Offline forbids the network on its own as well.
	t.Setenv(download.OfflineEnv, "")
	o := e.opts(pin, remote)
	o.Offline = true
	if _, err := Ensure(context.Background(), o); !errors.Is(err, download.ErrOffline) {
		t.Errorf("Options.Offline: %v, want ErrOffline", err)
	}
}

// TestOfflinePermitsALoopbackMirror: GRAPHLUME_OFFLINE forbids the network,
// and plain http to a loopback address is this machine, as download.Verified
// treats it. A mirror served there installs offline, checksum still applied.
func TestOfflinePermitsALoopbackMirror(t *testing.T) {
	e := newEnv(t)
	body := asset(256)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	t.Setenv(download.OfflineEnv, "1")
	res, err := Ensure(context.Background(), e.opts(pin, srv.URL))
	if err != nil || res.Source != SourceMirror {
		t.Fatalf("offline Ensure from a loopback mirror: %+v, %v", res, err)
	}
	if srv.requests() == 0 {
		t.Error("the loopback mirror was not asked")
	}

	// The CLI also loads GRAPHLUME_OFFLINE as the environment's restriction
	// layer (allow_network_downloads: false), which forbids every download,
	// a loopback mirror included: the cache or --model-dir only.
	e2 := newEnv(t)
	t.Setenv(download.OfflineEnv, "1")
	o := e2.opts(pin, srv.URL)
	o.Restrictions = restricted(t, security.Layer{Name: "environment (GRAPHLUME_OFFLINE=1)", AllowNetworkDownloads: no(), Environment: true})
	before := srv.requests()
	if _, err := Ensure(context.Background(), o); !errors.Is(err, security.ErrRestricted) {
		t.Errorf("offline with the environment's restriction: %v, want ErrRestricted", err)
	}
	if srv.requests() != before {
		t.Error("a request was made under the environment's restriction")
	}
}

// TestMirrorOverrideStillVerifiesChecksum: GRAPHLUME_MODEL_MIRROR changes
// where the asset comes from, never what is accepted.
func TestMirrorOverrideStillVerifiesChecksum(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	evil := newServer(t, pin.AssetName, asset(4095))
	t.Setenv(MirrorEnv, evil.URL+"/")
	if _, err := Ensure(context.Background(), e.opts(pin, "")); !errors.Is(err, download.ErrChecksumMismatch) {
		t.Fatalf("a mirror's wrong bytes were accepted: %v", err)
	}
	if len(e.cacheFiles(t)) != 0 {
		t.Errorf("cache after a rejected mirror: %v", e.cacheFiles(t))
	}
	good := newServer(t, pin.AssetName, body)
	t.Setenv(MirrorEnv, good.URL)
	res, err := Ensure(context.Background(), e.opts(pin, ""))
	if err != nil || res.Source != SourceMirror || res.URL != good.URL+"/"+pin.AssetName {
		t.Fatalf("mirror: %+v, %v", res, err)
	}
	t.Setenv(MirrorEnv, "http://mirror.example.com/models")
	if _, err := Ensure(context.Background(), Options{Pin: pin, CacheDir: t.TempDir()}); !errors.Is(err, download.ErrInsecureURL) {
		t.Errorf("a plain-http remote mirror was used: %v", err)
	}
}

// TestModelDirAirGapped: --model-dir installs pre-seeded weights after
// verifying them, without the network even when offline.
func TestModelDirAirGapped(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	t.Setenv(download.OfflineEnv, "1")
	srv := newServer(t, pin.AssetName, body)

	dir := t.TempDir()
	o := e.opts(pin, srv.URL)
	o.ModelDir = dir
	if _, err := Ensure(context.Background(), o); err == nil || !strings.Contains(err.Error(), filepath.Join(dir, pin.AssetName)) {
		t.Errorf("an empty --model-dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, pin.AssetName), append(bytes.Clone(body[:4095]), body[4095]^1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(context.Background(), o); !errors.Is(err, ErrModelMismatch) {
		t.Errorf("a corrupt pre-seeded asset: %v", err)
	}
	if len(e.cacheFiles(t)) != 0 {
		t.Errorf("cache after a rejected --model-dir: %v", e.cacheFiles(t))
	}
	if err := os.WriteFile(filepath.Join(dir, pin.AssetName), body, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Enable(context.Background(), Ask{Explicit: true}, o)
	if err != nil || !out.Enabled || out.Result.Source != SourceModelDir {
		t.Fatalf("model-dir enable: %+v, %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(e.cache, pin.AssetName)); !bytes.Equal(got, body) {
		t.Error("the pre-seeded asset was not installed in the cache")
	}
	if srv.requests() != 0 || !e.consent(t).Covers(pin.ModelID, pin.SHA256) {
		t.Errorf("%d requests, consent %+v", srv.requests(), e.consent(t))
	}
}

// TestPinnedShaChangeAsksAgain: consent for an older asset does not cover
// the new pin. A terminal is asked again; without one nothing happens and the
// old consent is left as it was.
func TestPinnedShaChangeAsksAgain(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	old := strings.Repeat("0", 64)
	if err := config.RecordSemanticConsent(e.userConfig, pin.ModelID, old); err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, pin.AssetName, body)

	out, err := Enable(context.Background(), Ask{}, e.opts(pin, srv.URL))
	if err != nil || out.Enabled || srv.requests() != 0 || e.consent(t).ConsentedSHA256 != old {
		t.Fatalf("non-interactive after a pin change: %+v, %v, %d requests, consent %+v", out, err, srv.requests(), e.consent(t))
	}
	if _, err := Locate(e.consent(t), pin, e.cache); !errors.Is(err, ErrNotConsented) {
		t.Errorf("Locate under stale consent: %v", err)
	}

	var offers []Offer
	ask := Ask{Interactive: true, Prompt: func(_ context.Context, o Offer) (bool, error) {
		offers = append(offers, o)
		return false, nil
	}}
	out, err = Enable(context.Background(), ask, e.opts(pin, srv.URL))
	if err != nil || out.Enabled || len(offers) != 1 || srv.requests() != 0 {
		t.Fatalf("declined prompt: %+v, %v, %d offers, %d requests", out, err, len(offers), srv.requests())
	}
	for _, s := range []string{pin.ModelID, pin.SHA256, pin.UpstreamRepo, "MIT", srv.URL} {
		if !strings.Contains(offers[0].String(), s) {
			t.Errorf("offer %q does not name %q", offers[0], s)
		}
	}

	ask.Prompt = func(_ context.Context, o Offer) (bool, error) { offers = append(offers, o); return true, nil }
	out, err = Enable(context.Background(), ask, e.opts(pin, srv.URL))
	if err != nil || !out.Enabled || len(offers) != 2 || !e.consent(t).Covers(pin.ModelID, pin.SHA256) {
		t.Fatalf("accepted prompt: %+v, %v, %d offers, consent %+v", out, err, len(offers), e.consent(t))
	}
	// Consent now covers the pin: no further question.
	if _, err := Enable(context.Background(), ask, e.opts(pin, srv.URL)); err != nil || len(offers) != 2 {
		t.Errorf("asked again under current consent (%d offers, %v)", len(offers), err)
	}
}

// TestLocateNeverDialsAndChecksTheCache: the runtime path reads only the
// user's consent and the cache.
func TestLocateNeverDialsAndChecksTheCache(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	consented := config.SemanticConsent{Enabled: true, Model: pin.ModelID, ConsentedSHA256: pin.SHA256}
	if _, err := Locate(config.SemanticConsent{}, pin, e.cache); !errors.Is(err, ErrNotConsented) {
		t.Errorf("no consent: %v", err)
	}
	if _, err := Locate(consented, pin, e.cache); !errors.Is(err, ErrNotCached) {
		t.Errorf("not cached: %v", err)
	}
	seed(t, e, pin, body)
	path, err := Locate(consented, pin, e.cache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(consented, pin, e.cache); !errors.Is(err, ErrModelMismatch) {
		t.Errorf("corrupt cache: %v", err)
	}
	// A download replaces a corrupt cached asset.
	srv := newServer(t, pin.AssetName, body)
	if res, err := Ensure(context.Background(), e.opts(pin, srv.URL)); err != nil || res.Source != SourceMirror {
		t.Errorf("re-download over a corrupt cache: %+v, %v", res, err)
	}
	// Offline, a corrupt cache fails clearly instead of being used.
	if err := os.WriteFile(path, body[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(download.OfflineEnv, "1")
	if _, err := Ensure(context.Background(), e.opts(pin, "https://models.invalid/")); !errors.Is(err, download.ErrOffline) {
		t.Errorf("offline over a corrupt cache: %v", err)
	}
}

// TestDisableAndPurge: disable clears consent; --purge-model also removes
// every pinned asset, licence and leftover download from the cache, and
// nothing else.
func TestDisableAndPurge(t *testing.T) {
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL)); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(e.cache, "keep.txt")
	leftover := filepath.Join(e.cache, "."+pin.AssetName+".123.download")
	for _, f := range []string{other, leftover} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Disable(e.opts(pin, ""), false); err != nil {
		t.Fatal(err)
	}
	if e.consent(t).Enabled || len(e.cacheFiles(t)) != 4 {
		t.Errorf("disable: consent %+v, cache %v", e.consent(t), e.cacheFiles(t))
	}
	if err := Disable(e.opts(pin, ""), true); err != nil {
		t.Fatal(err)
	}
	if files := e.allCacheFiles(t); len(files) != 1 || files[0] != "keep.txt" {
		t.Errorf("purge left %v", files)
	}
}

// TestDefaultCacheIsTheIndexerCache: the model lives beside provisioned
// indexers, under ~/.graphlume.
func TestDefaultCacheIsTheIndexerCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(MirrorEnv, "")
	if got, want := DefaultCacheDir(), filepath.Join(home, ".graphlume", "models"); got != want {
		t.Errorf("DefaultCacheDir = %q, want %q", got, want)
	}
	if got := (Options{Pin: semantic.Pin{AssetName: "x.glsm"}}).url(); got != "" {
		t.Errorf("default URL %q, want none: there is no default download location", got)
	}
}
