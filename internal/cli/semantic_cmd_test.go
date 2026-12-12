package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/fetch"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// The CLI-level opt-in and opt-out cases of the semantic plan (section 9):
// consent, the network, and what each command leaves on disk. The model is the
// committed 16-dimension test asset, pinned the way a real one is, served by
// httptest through GRAPHLUME_MODEL_MIRROR, so nothing here needs the network,
// Python or a multi-megabyte file.

const semanticTestSource = `package main

// capturePayment charges the card once.
func capturePayment() { refund() }

func refund() {}

func settleBatch() {}
`

// semFixture is one isolated machine: its own home (so its own model cache),
// user config, and a server that stands in for the release.
type semFixture struct {
	t    *testing.T
	srv  *httptest.Server
	home string

	mu       sync.Mutex
	body     []byte
	requests []string
	pin      semantic.Pin
}

// newSemFixture builds the machine and pins the tiny model. With corrupt, the
// server returns one flipped byte: same size, wrong SHA-256.
func newSemFixture(t *testing.T, corrupt bool) *semFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the setup stand-ins are shell based")
	}
	newSetupHarness(t, false)
	f := &semFixture{t: t, home: os.Getenv("HOME")}
	t.Setenv("USERPROFILE", f.home)
	t.Setenv(download.OfflineEnv, "")
	data, pin := tinyAsset(t)
	f.pin = pin
	f.pin.UpstreamRepo, f.pin.UpstreamCommit, f.pin.License = "example/tiny", strings.Repeat("a", 40), "MIT"
	f.pin.LicenseText = "MIT License\ntiny test model\n"
	f.body = data
	if corrupt {
		f.body = append([]byte(nil), data...)
		f.body[len(f.body)/2] ^= 0xff
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		body := f.body
		f.mu.Unlock()
		if r.URL.Path != "/"+f.currentPin().AssetName {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}))
	t.Cleanup(f.srv.Close)
	t.Setenv(fetch.MirrorEnv, f.srv.URL)

	oldLookup, oldDefault := lookupSemanticPin, semanticDefaultName
	t.Cleanup(func() { lookupSemanticPin, semanticDefaultName = oldLookup, oldDefault })
	semanticDefaultName = f.pin.ModelID
	lookupSemanticPin = func(id string) (semantic.Pin, bool) {
		p := f.currentPin()
		return p, id == p.ModelID
	}
	return f
}

func (f *semFixture) currentPin() semantic.Pin {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pin
}

// publish makes the server hand out other bytes under the same model id, and
// the binary pin them: a newer GraphLume that pins a different asset.
func (f *semFixture) publish(body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256(body)
	f.body = body
	f.pin.SHA256 = hex.EncodeToString(sum[:])
	f.pin.Size = int64(len(body))
}

func (f *semFixture) requestPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *semFixture) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *semFixture) cacheFile() string {
	return filepath.Join(fetch.DefaultCacheDir(), f.currentPin().AssetName)
}

func (f *semFixture) consent() config.SemanticConsent {
	f.t.Helper()
	p, err := config.UserConfigPath()
	if err != nil {
		f.t.Fatal(err)
	}
	c, err := config.ReadSemanticConsent(p)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// cacheLeftovers lists temporary files in the model cache. The empty lock
// file a download takes (.<asset>.lock) is not one: it holds nothing and
// stays, so that every process locks the same file.
func (f *semFixture) cacheLeftovers() []string {
	entries, _ := os.ReadDir(fetch.DefaultCacheDir())
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") || strings.HasSuffix(e.Name(), ".download") || strings.HasSuffix(e.Name(), ".tmp") {
			out = append(out, e.Name())
		}
	}
	return out
}

// project writes the test repository.
func (f *semFixture) project() string {
	f.t.Helper()
	root := f.t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(semanticTestSource), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return root
}

// indexed is a project initialised and indexed with semantic search off.
func (f *semFixture) indexed() string {
	f.t.Helper()
	root := f.project()
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(f.t, root, args...); err != nil {
			f.t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func committedRun(t *testing.T, root string) int64 {
	t.Helper()
	_, meta := vectorCount(t, root)
	id, err := strconv.ParseInt(meta["committed"], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// vectorDigest hashes every stored vector row, to compare two states byte for
// byte.
func vectorDigest(t *testing.T, root string) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT symbol_id, text_hash, scale, vec_int8, vec_bin FROM symbol_embeddings ORDER BY symbol_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	h := sha256.New()
	for rows.Next() {
		var id int64
		var th, q, bits []byte
		var scale float64
		if err := rows.Scan(&id, &th, &scale, &q, &bits); err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(h, "%d %x %v %x %x;", id, th, scale, q, bits)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func semStatusJSON(t *testing.T, root string) semanticStatus {
	t.Helper()
	out, err := run(t, root, "--json", "semantic", "status")
	if err != nil {
		t.Fatalf("semantic status: %v\n%s", err, out)
	}
	var st semanticStatus
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("semantic status JSON: %v\n%s", err, out)
	}
	return st
}

// withTerminal makes the setup report whether a person is at the keyboard.
func withTerminal(t *testing.T, interactive bool) {
	t.Helper()
	old := setupInteractive
	t.Cleanup(func() { setupInteractive = old })
	setupInteractive = func() bool { return interactive }
}

// TestInitNonInteractiveDefaultsOffAndMakesNoRequest: no terminal, no --yes.
func TestInitNonInteractiveDefaultsOffAndMakesNoRequest(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	if n := f.requestCount(); n != 0 {
		t.Fatalf("init --all without a terminal or --yes made %d request(s)", n)
	}
	if !strings.Contains(out, "graphlume semantic enable") {
		t.Errorf("the one line saying how to enable it is missing:\n%s", out)
	}
	if c := f.consent(); c.Enabled {
		t.Errorf("consent recorded without anyone saying yes: %+v", c)
	}
	if _, err := os.Stat(f.cacheFile()); err == nil {
		t.Error("the model reached the cache without consent")
	}
	if n, _ := vectorCount(t, root); n != 0 {
		t.Errorf("%d vectors without consent", n)
	}
}

// TestInitAllYesDownloadsPinnedModel: verify, atomic rename, consent in the
// user config only, and the index it builds is embedded.
func TestInitAllYesDownloadsPinnedModel(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--all", "--yes", "--local")
	if err != nil {
		t.Fatalf("init --all --yes: %v\n%s%s", err, out, errOut)
	}
	if got := f.requestPaths(); len(got) != 1 || got[0] != "/"+f.pin.AssetName {
		t.Fatalf("requests = %v, want exactly the pinned asset", got)
	}
	if err := fetch.Verify(f.cacheFile(), f.pin); err != nil {
		t.Errorf("the cached model is not the pinned asset: %v", err)
	}
	if left := f.cacheLeftovers(); len(left) != 0 {
		t.Errorf("temporary files left in the cache: %v", left)
	}
	if c := f.consent(); !c.Covers(f.pin.ModelID, f.pin.SHA256) {
		t.Errorf("consent = %+v, want it to cover the pinned asset", c)
	}
	for _, name := range []string{".graphlume.yml", ".graphlume/config.yml"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err == nil && strings.Contains(string(b), "semantic") {
			t.Errorf("consent leaked into the repository's %s:\n%s", name, b)
		}
	}
	if n, meta := vectorCount(t, root); n != 3 || meta["run_id"] != meta["committed"] {
		t.Errorf("after init --all --yes: %d vectors, meta %v; want the 3 functions of the published run", n, meta)
	}
	for _, want := range []string{f.pin.ModelID, "Semantic search is on", f.pin.SHA256} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not mention %q:\n%s", want, out)
		}
	}
}

func TestInitAllNoSemanticSkipsModel(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--all", "--yes", "--no-semantic", "--local")
	if err != nil {
		t.Fatalf("init --all --yes --no-semantic: %v\n%s%s", err, out, errOut)
	}
	if n := f.requestCount(); n != 0 {
		t.Fatalf("--no-semantic still made %d request(s)", n)
	}
	if f.consent().Enabled {
		t.Error("--no-semantic recorded consent")
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir, IndexFile)); err != nil {
		t.Errorf("--no-semantic skipped more than the model: %v", err)
	}
	if strings.Contains(out, "emantic search") {
		t.Errorf("--no-semantic still talked about semantic search:\n%s", out)
	}
	if _, _, err := runHook(t, root, strings.NewReader(""), "init", "--semantic", "--no-semantic"); err == nil {
		t.Error("--semantic with --no-semantic was accepted")
	}
}

// TestInitSemanticFlagIsTheConsent: no prompt, no --yes, no terminal.
func TestInitSemanticFlagIsTheConsent(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--semantic")
	if err != nil {
		t.Fatalf("init --semantic: %v\n%s%s", err, out, errOut)
	}
	if n := f.requestCount(); n != 1 {
		t.Fatalf("init --semantic made %d request(s), want 1", n)
	}
	if !f.consent().Covers(f.pin.ModelID, f.pin.SHA256) {
		t.Error("init --semantic did not record consent")
	}
	if !strings.Contains(out, "no index here yet") {
		t.Errorf("a fresh init --semantic should say vectors come with the first index:\n%s", out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Errorf("the first index after init --semantic wrote %d vectors, want 3", n)
	}
}

// TestInitSemanticRejectsBadChecksum: one corrupt byte. The temporary file is
// removed, consent is not recorded, and the exit is non-zero for --semantic
// but zero for --all (warn and carry on).
func TestInitSemanticRejectsBadChecksum(t *testing.T) {
	f := newSemFixture(t, true)

	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--semantic")
	if err == nil {
		t.Fatalf("init --semantic accepted a corrupt model:\n%s%s", out, errOut)
	}
	if !strings.Contains(err.Error(), "nothing was recorded") {
		t.Errorf("the error does not say nothing was recorded: %v", err)
	}
	if f.consent().Enabled {
		t.Error("consent recorded for a model that failed its checksum")
	}
	if _, err := os.Stat(f.cacheFile()); err == nil {
		t.Error("a corrupt model was kept in the cache")
	}
	if left := f.cacheLeftovers(); len(left) != 0 {
		t.Errorf("temporary files left in the cache: %v", left)
	}

	root2 := f.project()
	out, errOut, err = runHook(t, root2, strings.NewReader(""), "init", "--all", "--yes", "--local")
	if err != nil {
		t.Fatalf("init --all must warn and carry on when the model fails its checksum, got %v\n%s%s", err, out, errOut)
	}
	if !strings.Contains(out+errOut, "Semantic search was not enabled") {
		t.Errorf("--all did not warn:\n%s%s", out, errOut)
	}
	if _, err := os.Stat(filepath.Join(root2, IndexDir, IndexFile)); err != nil {
		t.Errorf("the rest of --all did not run: %v", err)
	}
	if f.consent().Enabled {
		t.Error("consent recorded after a failed --all download")
	}
	if left := f.cacheLeftovers(); len(left) != 0 {
		t.Errorf("temporary files left in the cache: %v", left)
	}
}

// TestInitAllAtATerminalAsksAndDefaultsToYes: the wizard names the model, its
// size, its source and its SHA-256, and Enter accepts.
func TestInitAllAtATerminalAsksAndDefaultsToYes(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader("\n"), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	for _, want := range []string{f.pin.ModelID, "MB", f.srv.URL, f.pin.SHA256, "[Y/n]"} {
		if !strings.Contains(out, want) {
			t.Errorf("the question does not name %q:\n%s", want, out)
		}
	}
	if f.requestCount() != 1 || !f.consent().Covers(f.pin.ModelID, f.pin.SHA256) {
		t.Errorf("Enter did not accept the default: %d request(s), consent %+v", f.requestCount(), f.consent())
	}
}

// TestInitAllAtATerminalNoDownloadsNothing: an explicit no.
func TestInitAllAtATerminalNoDownloadsNothing(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	root := f.project()
	out, errOut, err := runHook(t, root, strings.NewReader("n\n"), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	if f.requestCount() != 0 || f.consent().Enabled {
		t.Errorf("a no still downloaded or recorded: %d request(s), consent %+v", f.requestCount(), f.consent())
	}
	if !strings.Contains(out, "graphlume semantic enable") {
		t.Errorf("a no should say how to enable it later:\n%s", out)
	}
}

// TestInitRemembersASemanticNo: a no at init's terminal question is
// remembered for that pinned asset (release checklist C2: declined offers
// stay declined), so a plain re-run does not ask again. An init that sets up
// again (--indexers) asks with no as the default, as for a declined indexer,
// so Enter keeps it off; without a terminal it is not asked; and `semantic
// enable` still turns it on and forgets the no.
func TestInitRemembersASemanticNo(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	root := f.project()
	if out, errOut, err := runHook(t, root, strings.NewReader("n\n"), "init", "--all", "--local"); err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	if c := f.consent(); !c.Declined(f.pin.SHA256) || c.Enabled {
		t.Fatalf("the no was not remembered: %+v", c)
	}
	out, errOut, err := runHook(t, root, strings.NewReader("y\n"), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("second init --all: %v\n%s%s", err, out, errOut)
	}
	if strings.Contains(out, f.pin.SHA256) || !strings.Contains(out, "declined it before") {
		t.Errorf("a plain re-run at a terminal asked again, or did not say why it did not:\n%s", out)
	}
	out, errOut, err = runHook(t, root, strings.NewReader("\n"), "init", "--all", "--local", "--indexers")
	if err != nil {
		t.Fatalf("init --all --indexers: %v\n%s%s", err, out, errOut)
	}
	if !strings.Contains(out, "You declined this before; Enter keeps it off.") || !strings.Contains(out, "[y/N]") {
		t.Errorf("init --indexers at a terminal did not ask again with no as the default:\n%s", out)
	}
	if c := f.consent(); f.requestCount() != 0 || !c.Declined(f.pin.SHA256) || c.Enabled {
		t.Fatalf("Enter after a no: %d request(s), consent %+v", f.requestCount(), c)
	}
	withTerminal(t, false)
	out, errOut, err = runHook(t, root, strings.NewReader("y\n"), "init", "--all", "--local")
	if err != nil {
		t.Fatalf("init --all without a terminal: %v\n%s%s", err, out, errOut)
	}
	if strings.Contains(out, f.pin.SHA256) || !strings.Contains(out, "declined it before") {
		t.Errorf("init without a terminal asked again, or did not say why it did not:\n%s", out)
	}
	if f.requestCount() != 0 {
		t.Fatalf("%d request(s) after a no", f.requestCount())
	}
	mustRun(t, root, "semantic", "enable")
	if c := f.consent(); !c.Covers(f.pin.ModelID, f.pin.SHA256) || c.Declined(f.pin.SHA256) {
		t.Errorf("semantic enable after a no: %+v", c)
	}
}

// TestInitSemanticNoThenTypedYes: a typed yes at the re-asked question
// downloads the model and forgets the earlier no.
func TestInitSemanticNoThenTypedYes(t *testing.T) {
	f := newSemFixture(t, false)
	withTerminal(t, true)
	root := f.project()
	if out, errOut, err := runHook(t, root, strings.NewReader("n\n"), "init", "--all", "--local"); err != nil {
		t.Fatalf("init --all: %v\n%s%s", err, out, errOut)
	}
	out, errOut, err := runHook(t, root, strings.NewReader("y\n"), "init", "--all", "--local", "--indexers")
	if err != nil {
		t.Fatalf("init --all --indexers: %v\n%s%s", err, out, errOut)
	}
	if c := f.consent(); !c.Covers(f.pin.ModelID, f.pin.SHA256) || c.Declined(f.pin.SHA256) || f.requestCount() == 0 {
		t.Errorf("a typed yes after a no: %d request(s), consent %+v\n%s", f.requestCount(), c, out)
	}
}

// TestSemanticEnableOnExistingIndexEmbedsWithoutReindex: the run id is
// unchanged and the counts match the eligible symbols.
func TestSemanticEnableOnExistingIndexEmbedsWithoutReindex(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	before := committedRun(t, root)
	if n, _ := vectorCount(t, root); n != 0 {
		t.Fatalf("%d vectors before enable", n)
	}
	out, err := run(t, root, "semantic", "enable")
	if err != nil {
		t.Fatalf("semantic enable: %v\n%s", err, out)
	}
	if after := committedRun(t, root); after != before {
		t.Errorf("enable re-indexed: run %d became %d", before, after)
	}
	n, meta := vectorCount(t, root)
	if n != 3 || meta["run_id"] != meta["committed"] {
		t.Errorf("after enable: %d vectors, meta %v; want 3 written for the existing run", n, meta)
	}
	st := semStatusJSON(t, root)
	if !st.Enabled || !st.Active || st.Embedded != st.Eligible || st.Eligible != 3 || !st.Current {
		t.Errorf("status after enable = %+v", st)
	}
	if st.BytesEach == 0 || st.VectorBytes == 0 {
		t.Errorf("status reports no vector bytes: %+v", st)
	}
	for _, want := range []string{"Semantic search is on", "3 of 3 eligible symbols embedded", "index run"} {
		if !strings.Contains(out, want) {
			t.Errorf("enable output lacks %q:\n%s", want, out)
		}
	}
}

// TestInitSemanticOnExistingRepoIsSemanticEnable.
func TestInitSemanticOnExistingRepoIsSemanticEnable(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	before := committedRun(t, root)
	if out, err := run(t, root, "init", "--semantic"); err != nil {
		t.Fatalf("init --semantic: %v\n%s", err, out)
	}
	if after := committedRun(t, root); after != before {
		t.Errorf("init --semantic re-indexed: run %d became %d", before, after)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Errorf("%d vectors after init --semantic on an indexed repository, want 3", n)
	}
}

// TestEnableTwiceIsIdempotent: no second download, no vector rewritten.
func TestEnableTwiceIsIdempotent(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("first enable: %v\n%s", err, out)
	}
	digest := vectorDigest(t, root)
	_, metaBefore := vectorCount(t, root)

	out, err := run(t, root, "--json", "semantic", "enable")
	if err != nil {
		t.Fatalf("second enable: %v\n%s", err, out)
	}
	var rep semanticReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("enable JSON: %v\n%s", err, out)
	}
	if n := f.requestCount(); n != 1 {
		t.Errorf("the second enable made another request (%d total)", n)
	}
	if !rep.AlreadyOn || rep.Source != string(fetch.SourceCache) || rep.Changed != 0 || rep.Embedded != 3 {
		t.Errorf("second enable report = %+v, want already on, from the cache, 0 changed, 3 embedded", rep)
	}
	if got := vectorDigest(t, root); got != digest {
		t.Error("the second enable rewrote the vectors")
	}
	if _, metaAfter := vectorCount(t, root); metaAfter["generation"] != metaBefore["generation"] {
		t.Errorf("generation %s became %s with nothing to embed", metaBefore["generation"], metaAfter["generation"])
	}
}

// TestSemanticDisableDropsVectorsAndConsent, with --purge-model removing the
// cache.
func TestSemanticDisableDropsVectorsAndConsent(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Fatalf("%d vectors after enable", n)
	}

	out, err := run(t, root, "semantic", "disable")
	if err != nil {
		t.Fatalf("disable: %v\n%s", err, out)
	}
	if n, meta := vectorCount(t, root); n != 0 || len(meta) != 1 {
		t.Errorf("after disable: %d vectors, meta %v; want none", n, meta)
	}
	if f.consent().Enabled {
		t.Error("disable left the consent on")
	}
	if _, err := os.Stat(f.cacheFile()); err != nil {
		t.Errorf("disable without --purge-model removed the cached model: %v", err)
	}
	if !strings.Contains(out, "--purge-model") {
		t.Errorf("disable does not say how to remove the cached model:\n%s", out)
	}
	if st := semStatusJSON(t, root); st.Enabled || st.Embedded != 0 {
		t.Errorf("status after disable = %+v", st)
	}
	// Off means off: the next index writes no vectors and says nothing.
	if out, err := run(t, root, "index"); err != nil || vectorTotal(t, root) != 0 {
		t.Errorf("index after disable: %v, %d vectors\n%s", err, vectorTotal(t, root), out)
	}

	if out, err := run(t, root, "semantic", "disable", "--purge-model"); err != nil {
		t.Fatalf("disable --purge-model: %v\n%s", err, out)
	}
	for _, p := range []string{f.cacheFile(), f.cacheFile() + ".LICENSE"} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("--purge-model left %s", p)
		}
	}

	// Enabling again is a fresh opt-in: it downloads again.
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable again: %v\n%s", err, out)
	}
	if got := f.requestCount(); got != 2 {
		t.Errorf("%d request(s) in all, want 2 (one per download)", got)
	}
	if n, _ := vectorCount(t, root); n != 3 {
		t.Errorf("%d vectors after enabling again, want 3", n)
	}
}

// variantAsset is a valid asset with other bytes than data: the same model
// with a different recorded upstream commit, the way a new GraphLume pins a
// rebuilt file.
func variantAsset(t *testing.T, data []byte, hex1 string) []byte {
	t.Helper()
	a, err := semantic.Decode(data, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	a.Header.UpstreamCommit = strings.Repeat(hex1, 40)
	out, err := semantic.Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func vectorTotal(t *testing.T, root string) int {
	t.Helper()
	c, _ := vectorCount(t, root)
	return c
}

// TestSemanticStatusReportsStaleVectors: after an index change before
// re-embedding, status says so and `semantic enable` repairs it.
func TestSemanticStatusReportsStaleVectors(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	if st := semStatusJSON(t, root); !st.Current {
		t.Fatalf("vectors are not current right after enable: %+v", st)
	}

	// An index pass that does not have the model (another tool, or a model
	// that was missing at that moment) changes a file and so drops its
	// vectors.
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(semanticTestSource+"\nfunc chargeBack() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	off := newSemanticRuntime(config.SemanticConsent{}, t.TempDir(), nil)
	if out, err := runWithRuntime(t, off, root, "index"); err != nil {
		t.Fatalf("index without the model: %v\n%s", err, out)
	}

	st := semStatusJSON(t, root)
	if st.Current || st.Embedded >= st.Eligible || !strings.Contains(st.Note, "semantic enable") {
		t.Errorf("status of stale vectors = %+v", st)
	}
	text, err := run(t, root, "semantic", "status")
	if err != nil || !strings.Contains(text, "NO") {
		t.Errorf("semantic status text does not say the vectors are not current (%v):\n%s", err, text)
	}
	line, err := run(t, root, "status")
	if err != nil || !strings.Contains(line, "Semantic search:") || !strings.Contains(line, "STALE") {
		t.Errorf("`graphlume status` does not carry the stale line (%v):\n%s", err, line)
	}

	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable to repair: %v\n%s", err, out)
	}
	if st := semStatusJSON(t, root); !st.Current || st.Embedded != 4 {
		t.Errorf("status after repair = %+v, want current with 4 vectors", st)
	}
	if got := f.requestCount(); got != 1 {
		t.Errorf("repairing downloaded again (%d requests)", got)
	}
}

// TestStatusLineWhenOffAndOn: `graphlume status` carries one line either way,
// and the JSON carries the same object.
func TestStatusLineWhenOffAndOn(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	text, err := run(t, root, "status")
	if err != nil || !strings.Contains(text, "Semantic search:") || !strings.Contains(text, "off (opt-in: graphlume semantic enable)") {
		t.Fatalf("status when off (%v):\n%s", err, text)
	}
	if _, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatal(err)
	}
	text, _ = run(t, root, "status")
	if !strings.Contains(text, "3 of 3 eligible symbols embedded") || !strings.Contains(text, "current with the index") {
		t.Errorf("status when on:\n%s", text)
	}
	raw, err := run(t, root, "--json", "status")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Semantic *semanticStatus `json:"semantic"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || doc.Semantic == nil || !doc.Semantic.Enabled || !doc.Semantic.Current {
		t.Errorf("status JSON semantic = %+v (%v)", doc.Semantic, err)
	}
}

// TestSemanticStatusWhenOffMakesNoRequest.
func TestSemanticStatusWhenOffMakesNoRequest(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	out, err := run(t, root, "semantic", "status")
	if err != nil || !strings.Contains(out, "off") || !strings.Contains(out, "graphlume semantic enable") {
		t.Errorf("status when off (%v):\n%s", err, out)
	}
	if f.requestCount() != 0 {
		t.Error("status dialled")
	}
	if st := semStatusJSON(t, root); st.Enabled || st.Active {
		t.Errorf("JSON status when off = %+v", st)
	}
}

// TestPinnedShaChangeAsksAgain: a GraphLume that pins a different asset is
// not covered by the earlier yes.
func TestPinnedShaChangeAsksAgain(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	old := f.pin
	data, _ := tinyAsset(t)
	changed := variantAsset(t, data, "b")
	f.publish(changed)

	// Not covered any more: search is off until the user agrees.
	if st := semStatusJSON(t, root); st.Active || !strings.Contains(st.Note, "different model file") {
		t.Errorf("status after the pin moved = %+v", st)
	}

	// No terminal and no --yes: it stops, and downloads nothing.
	out, errOut, err := runHook(t, root, strings.NewReader(""), "semantic", "enable")
	if err == nil {
		t.Fatalf("a changed pin was accepted without a terminal or --yes:\n%s%s", out, errOut)
	}
	if f.requestCount() != 1 || f.consent().ConsentedSHA256 != old.SHA256 {
		t.Errorf("a refused change still moved: %d request(s), consent %+v", f.requestCount(), f.consent())
	}

	// At a terminal, a no leaves things as they are.
	withTerminal(t, true)
	if _, _, err := runHook(t, root, strings.NewReader("n\n"), "semantic", "enable"); err == nil {
		t.Error("answering no to the changed pin still enabled it")
	}
	if f.requestCount() != 1 {
		t.Errorf("a no downloaded (%d requests)", f.requestCount())
	}

	// A yes at the terminal accepts the new asset.
	out, errOut, err = runHook(t, root, strings.NewReader("y\n"), "semantic", "enable")
	if err != nil {
		t.Fatalf("yes to the changed pin: %v\n%s%s", err, out, errOut)
	}
	if f.requestCount() != 2 || f.consent().ConsentedSHA256 != f.pin.SHA256 {
		t.Errorf("after yes: %d request(s), consent %+v", f.requestCount(), f.consent())
	}

	// And --yes does the same without a terminal.
	withTerminal(t, false)
	f.publish(variantAsset(t, data, "c")) // another pin
	if out, err := run(t, root, "semantic", "enable", "--yes"); err != nil {
		t.Fatalf("--yes to a changed pin: %v\n%s", err, out)
	}
	if f.requestCount() != 3 || f.consent().ConsentedSHA256 != f.pin.SHA256 {
		t.Errorf("after --yes: %d request(s), consent %+v", f.requestCount(), f.consent())
	}
}

// TestModelDirAirGapped: pre-seeded weights, and the network is not touched
// even though it is reachable.
func TestModelDirAirGapped(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, f.pin.AssetName), f.body, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(download.OfflineEnv, "1")
	out, err := run(t, root, "semantic", "enable", "--model-dir", dir)
	if err != nil {
		t.Fatalf("enable --model-dir: %v\n%s", err, out)
	}
	if f.requestCount() != 0 {
		t.Errorf("--model-dir made %d request(s)", f.requestCount())
	}
	if !strings.Contains(out, "installed from --model-dir") {
		t.Errorf("enable does not say where the model came from:\n%s", out)
	}
	if vectorTotal(t, root) != 3 || !f.consent().Covers(f.pin.ModelID, f.pin.SHA256) {
		t.Error("--model-dir did not enable and embed")
	}

	// A file that is not the pinned asset is refused, and nothing is recorded.
	if out, err := run(t, root, "semantic", "disable", "--purge-model"); err != nil {
		t.Fatalf("disable: %v\n%s", err, out)
	}
	bad := t.TempDir()
	corrupt := append([]byte(nil), f.body...)
	corrupt[10] ^= 0xff
	if err := os.WriteFile(filepath.Join(bad, f.pin.AssetName), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "semantic", "enable", "--model-dir", bad); err == nil {
		t.Errorf("a corrupt --model-dir file was accepted:\n%s", out)
	}
	if f.consent().Enabled {
		t.Error("consent recorded for a corrupt --model-dir file")
	}
}

// TestOfflineEnableFailsClearly: GRAPHLUME_OFFLINE forbids the download, and
// the failure leaves no consent behind.
func TestOfflineEnableFailsClearly(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	t.Setenv(download.OfflineEnv, "1")
	out, err := run(t, root, "semantic", "enable")
	if err == nil || !strings.Contains(err.Error(), download.OfflineEnv) {
		t.Fatalf("offline enable: err = %v, want it to name %s\n%s", err, download.OfflineEnv, out)
	}
	if f.requestCount() != 0 || f.consent().Enabled {
		t.Errorf("offline enable dialled or recorded consent: %d request(s), %+v", f.requestCount(), f.consent())
	}
}

// TestMirrorOverrideStillVerifiesChecksum is TestInitSemanticRejectsBadChecksum
// seen from `semantic enable`.
func TestSemanticEnableRejectsBadChecksum(t *testing.T) {
	f := newSemFixture(t, true)
	root := f.indexed()
	out, err := run(t, root, "semantic", "enable")
	if err == nil {
		t.Fatalf("enable accepted a corrupt model:\n%s", out)
	}
	if f.consent().Enabled || len(f.cacheLeftovers()) != 0 {
		t.Errorf("a failed enable left state behind: consent %+v, leftovers %v", f.consent(), f.cacheLeftovers())
	}
	if _, err := os.Stat(f.cacheFile()); err == nil {
		t.Error("a corrupt model was cached")
	}
	if vectorTotal(t, root) != 0 {
		t.Error("vectors written without a verified model")
	}
}

// TestEnableWithoutAnIndexSaysSo: consent and the model are in place and the
// first index embeds.
func TestEnableWithoutAnIndexSaysSo(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	out, err := run(t, root, "semantic", "enable")
	if err != nil {
		t.Fatalf("enable without an index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "no index here yet") {
		t.Errorf("the output does not say there is no index:\n%s", out)
	}
	if !f.consent().Enabled {
		t.Error("consent not recorded")
	}
	if st := semStatusJSON(t, root); !st.Enabled || st.Indexed {
		t.Errorf("status = %+v", st)
	}
}

// TestDisableTakesTheIndexLock: a writer holds the lock, so disable stops
// with nothing changed.
func TestDisableTakesTheIndexLock(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	old := indexLockWait
	indexLockWait = 50_000_000 // 50ms
	t.Cleanup(func() { indexLockWait = old })
	unlock, err := lockIndex(context.Background(), filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "semantic", "disable")
	unlock()
	if err == nil || !strings.Contains(err.Error(), "another index is running") {
		t.Fatalf("disable under a held lock: err = %v\n%s", err, out)
	}
	if !f.consent().Enabled || vectorTotal(t, root) != 3 {
		t.Error("a disable that could not take the lock still changed something")
	}
}

// TestRegistryDropAndCountEmbeddable covers the two registry methods the
// commands rely on.
func TestRegistryDropAndCountEmbeddable(t *testing.T) {
	data, pin := tinyAsset(t)
	rt, _ := tinyRuntime(t, data, pin)
	reg, db := embedFixture(t)
	ctx := context.Background()
	if _, ok := rt.embed(ctx, reg, 1); !ok {
		t.Fatal("embed failed")
	}
	got, err := reg.CountEmbeddable(ctx, 1, []string{"function"})
	if err != nil || got != 2 {
		t.Errorf("CountEmbeddable = %d, %v; want 2", got, err)
	}
	if got, _ := reg.CountEmbeddable(ctx, 1, []string{"class"}); got != 0 {
		t.Errorf("CountEmbeddable(class) = %d", got)
	}
	if got, _ := reg.CountEmbeddable(ctx, 1, nil); got != 0 {
		t.Errorf("CountEmbeddable(no kinds) = %d", got)
	}
	dropped, err := reg.DropEmbeddings(ctx)
	if err != nil || dropped != 2 {
		t.Fatalf("DropEmbeddings = %d, %v; want 2", dropped, err)
	}
	if c, _, _ := reg.EmbeddingStats(ctx, 1); c != 0 {
		t.Errorf("%d vectors after the drop", c)
	}
	if meta, _ := reg.SemanticMeta(ctx); len(meta) != 0 {
		t.Errorf("semantic_meta survived the drop: %v", meta)
	}
	var left int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM symbols`).Scan(&left); err != nil || left != 2 {
		t.Errorf("the drop touched symbols: %d, %v", left, err)
	}
}

// TestEnableJSONIsOnlyJSON: under --json stdout is one document, even on the
// first enable that downloads.
func TestEnableJSONIsOnlyJSON(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	out, err := run(t, root, "--json", "semantic", "enable")
	if err != nil {
		t.Fatalf("enable --json: %v\n%s", err, out)
	}
	var rep semanticReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	if !rep.Enabled || rep.AlreadyOn || rep.Source != string(fetch.SourceMirror) || rep.Embedded != 3 || rep.IndexRun == 0 {
		t.Errorf("report = %+v", rep)
	}
}

// TestDisableClearsConsentEvenWhenTheIndexCannotBeOpened: turning the feature
// off does not depend on the index being healthy.
func TestDisableClearsConsentEvenWhenTheIndexCannotBeOpened(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	db := filepath.Join(root, IndexDir, IndexFile)
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Remove(db + ext)
	}
	if err := os.WriteFile(db, bytes.Repeat([]byte("not a database "), 400), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "semantic", "disable")
	if err != nil {
		t.Fatalf("disable with an unreadable index: %v\n%s", err, out)
	}
	if f.consent().Enabled {
		t.Error("the consent survived a disable because the index could not be opened")
	}
	if !strings.Contains(out, "could not be removed") {
		t.Errorf("disable does not say the vectors were left:\n%s", out)
	}
}

// TestEnableWhoseEmbeddingCannotTakeTheLockSaysConsentIsRecorded: the model is
// fetched and verified and consent is recorded before the index is touched,
// so a writer holding the index lock must not be reported as "nothing was
// recorded". Running enable again finishes the job without a second download.
func TestEnableWhoseEmbeddingCannotTakeTheLockSaysConsentIsRecorded(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	old := indexLockWait
	indexLockWait = 50_000_000 // 50ms
	t.Cleanup(func() { indexLockWait = old })
	unlock, err := lockIndex(context.Background(), filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "semantic", "enable")
	unlock()
	if err == nil || !strings.Contains(err.Error(), "consent is recorded") || strings.Contains(err.Error(), "nothing was recorded") {
		t.Fatalf("enable under a held lock: err = %v\n%s", err, out)
	}
	if !f.consent().Covers(f.pin.ModelID, f.pin.SHA256) || vectorTotal(t, root) != 0 {
		t.Errorf("state after the failed embedding: consent %+v, %d vectors", f.consent(), vectorTotal(t, root))
	}
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable again: %v\n%s", err, out)
	}
	if vectorTotal(t, root) != 3 || f.requestCount() != 1 {
		t.Errorf("after the retry: %d vectors, %d request(s); want 3 and 1", vectorTotal(t, root), f.requestCount())
	}
}

// TestTraceFileShowsTheEmbeddingPass: with semantic search on, the embedding
// pass of an index is a phase of its own in --trace-file, so its share of
// index time can be read off a trace.
func TestTraceFileShowsTheEmbeddingPass(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("semantic enable: %v\n%s", err, out)
	}
	trace := filepath.Join(t.TempDir(), "t.json")
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--project", root, "--quiet", "--trace-file", trace, "index", "--full"})
	if code := executeRoot(context.Background(), cmd, &out, &out); code != 0 {
		t.Fatalf("index exited %d\n%s", code, out.String())
	}
	b, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []struct {
			Name string `json:"name"`
			Cat  string `json:"cat"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	for _, e := range doc.TraceEvents {
		if e.Cat == "semantic" && e.Name == "embed vectors" {
			return
		}
	}
	t.Fatalf("no embedding phase in the trace: %s", b)
}

// TestInitAllLeavesTheIndexCurrent: init --agents-md writes AGENTS.md (and the agent
// configs of any agent found) after its index pass, and indexes them too, so the next index has nothing to do
// (release checklist D4: `--quiet index` after init prints one line).
func TestInitAllLeavesTheIndexCurrent(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.project()
	if out, errOut, err := runHook(t, root, strings.NewReader(""), "init", "--all", "--agents-md", "--yes", "--local"); err != nil {
		t.Fatalf("init --all --agents-md --yes: %v\n%s%s", err, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatalf("init did not write AGENTS.md: %v", err)
	}
	if out := mustRun(t, root, "index"); !strings.Contains(out, "is up to date") {
		t.Errorf("the index after init --all is not current:\n%s", out)
	}
}
