package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/download"
	"github.com/sutrakam/graphlume/internal/semantic"
)

// Edge, negative and multi-process cases of the model fetch (plan §9,
// concurrency and edge). The multi-process cases re-run this test binary as a
// child that calls Enable, so two real processes race on one cache and a
// child can be killed or given a file-size limit.
//

const edgeHelperEnv = "GRAPHLUME_FETCH_EDGE_HELPER"

// edgeJob is what a child process is told to do.
type edgeJob struct {
	Opts Options `json:"opts"`
	// FileLimit, when positive, is the child's RLIMIT_FSIZE in bytes: every
	// write past it fails as on a full disk.
	FileLimit uint64 `json:"file_limit"`
}

// TestEdgeHelperProcess is the child. It does nothing in a normal run.
func TestEdgeHelperProcess(t *testing.T) {
	raw := os.Getenv(edgeHelperEnv)
	if raw == "" {
		t.Skip("helper process only")
	}
	var job edgeJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		fmt.Printf("RESULT bad job: %v\n", err)
		os.Exit(3)
	}
	if job.FileLimit > 0 {
		if err := setFileLimit(job.FileLimit); err != nil {
			fmt.Printf("RESULT setrlimit: %v\n", err)
			os.Exit(3)
		}
	}
	out, err := Enable(context.Background(), Ask{Explicit: true}, job.Opts)
	if err != nil {
		fmt.Printf("RESULT error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("RESULT enabled=%v source=%s\n", out.Enabled, out.Result.Source)
	os.Exit(0)
}

func edgeChild(t *testing.T, job edgeJob) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX processes and rlimits")
	}
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestEdgeHelperProcess$", "-test.count=1") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), edgeHelperEnv+"="+string(raw), download.OfflineEnv+"=")
	return cmd
}

// slowServer serves body in chunks with a pause between them, so two
// downloads overlap and a child can be killed part way.
func slowServer(t *testing.T, name string, body []byte, chunk int, pause time.Duration) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/"+name {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		fl, _ := w.(http.Flusher)
		for off := 0; off < len(body); off += chunk {
			end := min(off+chunk, len(body))
			if _, err := w.Write(body[off:end]); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(pause):
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func consentFor(pin semantic.Pin) config.SemanticConsent {
	return config.SemanticConsent{Enabled: true, Model: pin.ModelID, ConsentedSHA256: pin.SHA256}
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".download") || strings.HasSuffix(e.Name(), ".tmp") {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestEdgeConcurrentEnableFromTwoProcesses: two `semantic enable` processes
// start at once on an empty cache. Neither may leave a corrupt or partial
// asset, both must end with consent recorded for the verified asset, and
// neither may fail because the other one was running.
func TestEdgeConcurrentEnableFromTwoProcesses(t *testing.T) {
	e := newEnv(t)
	body := asset(256 << 10)
	pin := pinFor(body)
	srv, calls := slowServer(t, pin.AssetName, body, 16<<10, 5*time.Millisecond)
	job := edgeJob{Opts: e.opts(pin, srv.URL)}

	const n = 3
	outs := make([]bytes.Buffer, n)
	cmds := make([]*exec.Cmd, n)
	for i := range cmds {
		cmds[i] = edgeChild(t, job)
		cmds[i].Stdout, cmds[i].Stderr = &outs[i], &outs[i]
	}
	for _, c := range cmds {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	var failed []string
	for i, c := range cmds {
		if err := c.Wait(); err != nil {
			failed = append(failed, fmt.Sprintf("process %d: %v\n%s", i, err, outs[i].String()))
		}
	}
	if err := Verify(filepath.Join(e.cache, pin.AssetName), pin); err != nil {
		t.Fatalf("the cache does not hold the verified asset after concurrent enables: %v", err)
	}
	if c := e.consent(t); !c.Covers(pin.ModelID, pin.SHA256) {
		t.Fatalf("consent after concurrent enables = %+v", c)
	}
	if l := leftovers(t, e.cache); len(l) != 0 {
		t.Errorf("temporary files left in the cache: %v", l)
	}
	if len(failed) > 0 {
		t.Fatalf("%d of %d concurrent enables failed:\n%s", len(failed), n, strings.Join(failed, "\n"))
	}
	t.Logf("%d processes made %d download requests", n, calls.Load())
	if calls.Load() != 1 {
		t.Errorf("%d processes downloaded the asset %d times; one should download and the others wait for it and reuse it", n, calls.Load())
	}
}

// TestEdgeConcurrentLicenseWritesRace: several writers of the same licence
// at once, as several enabling processes are, all succeed and leave the one
// text and no temporary file. Each writes through a temporary file of its
// own; one shared temporary name made a second writer's rename fail.
func TestEdgeConcurrentLicenseWritesRace(t *testing.T) {
	pin := pinFor(asset(64))
	pin.LicenseText = strings.Repeat("MIT License\n", 4096)
	var failures atomic.Int32
	for round := 0; round < 200; round++ {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := writeLicense(dir, pin); err != nil {
					failures.Add(1)
				}
			}()
		}
		wg.Wait()
		if b, err := os.ReadFile(filepath.Join(dir, pin.AssetName+".LICENSE")); err != nil || string(b) != pin.LicenseText {
			t.Fatalf("round %d: the licence is not the pinned text after concurrent writes: %v", round, err)
		}
		if l := leftovers(t, dir); len(l) != 0 {
			t.Fatalf("round %d: temporary licence files left: %v", round, l)
		}
	}
	if n := failures.Load(); n > 0 {
		t.Fatalf("%d concurrent licence writes failed; a second enabling process fails the same way", n)
	}
}

// TestEdgeDiskFullDuringDownload: a write that fails part way (RLIMIT_FSIZE,
// as on a full disk) fails the enable clearly and at once (a local write
// error is not retried as if the network had failed), records no consent and
// leaves neither the asset nor a partial file in the cache.
func TestEdgeDiskFullDuringDownload(t *testing.T) {
	e := newEnv(t)
	body := asset(1 << 20)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	cmd := edgeChild(t, edgeJob{Opts: e.opts(pin, srv.URL), FileLimit: 128 << 10})
	start := time.Now()
	out, err := cmd.CombinedOutput()
	took := time.Since(start)
	if err == nil {
		t.Fatalf("enable succeeded with a 128 KiB file-size limit for a 1 MiB asset:\n%s", out)
	}
	if !strings.Contains(string(out), "RESULT error") {
		t.Fatalf("the child did not fail through Enable (killed by SIGXFSZ?): %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "file too large") && !strings.Contains(string(out), "no space") {
		t.Errorf("the error does not say the disk (file size) is the problem:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(e.cache, pin.AssetName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an asset is in the cache after a failed download: %v", err)
	}
	if l := leftovers(t, e.cache); len(l) != 0 {
		t.Errorf("partial files left in the cache: %v", l)
	}
	if c := e.consent(t); c.Enabled {
		t.Errorf("consent recorded after a failed download: %+v", c)
	}
	if n := srv.requests(); n != 1 {
		t.Errorf("a full disk made %d download requests; a local write error must not be retried", n)
	}
	// One request above is the proof that nothing was retried; the time also
	// counts starting a child process, seconds on a loaded machine under the
	// race detector, so it only guards against a hang.
	if took > time.Minute {
		t.Errorf("disk-full enable took %s; a local write error must fail at once", took.Round(time.Millisecond))
	}
	t.Logf("disk-full enable failed after %s: %s", took.Round(time.Millisecond), strings.TrimSpace(string(out)))
}

// TestEdgeKill9DuringDownload: a process killed mid-download leaves no asset
// at the final name and no consent, and the next enable succeeds and removes
// the partial file the killed process left.
func TestEdgeKill9DuringDownload(t *testing.T) {
	e := newEnv(t)
	body := asset(512 << 10)
	pin := pinFor(body)
	srv, _ := slowServer(t, pin.AssetName, body, 8<<10, 20*time.Millisecond)
	cmd := edgeChild(t, edgeJob{Opts: e.opts(pin, srv.URL)})
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for len(leftovers(t, e.cache)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if _, err := os.Stat(filepath.Join(e.cache, pin.AssetName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a killed download left a file at the asset's name: %v", err)
	}
	if c := e.consent(t); c.Enabled {
		t.Fatalf("a killed download recorded consent: %+v", c)
	}
	orphans := leftovers(t, e.cache)
	if len(orphans) == 0 {
		t.Fatal("the child was killed before it started writing; the test did not exercise a partial download")
	}

	fast := newServer(t, pin.AssetName, body)
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, fast.URL)); err != nil {
		t.Fatalf("enable after a killed download: %v", err)
	}
	if err := Verify(filepath.Join(e.cache, pin.AssetName), pin); err != nil {
		t.Fatal(err)
	}
	if l := leftovers(t, e.cache); len(l) != 0 {
		t.Fatalf("the killed process's partial download is still in the cache after a successful enable: %v", l)
	}
}

// TestEdgeReadOnlyCacheDir: a cache directory that cannot be written fails
// the enable before anything is fetched, names the cache, and records no
// consent.
func TestEdgeReadOnlyCacheDir(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX permissions, not as root")
	}
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	if err := os.MkdirAll(e.cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.cache, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.cache, 0o700) })

	_, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL))
	if err == nil {
		t.Fatal("enable succeeded into a read-only cache")
	}
	if !errors.Is(err, os.ErrPermission) && !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("the error does not say permission: %v", err)
	}
	if !strings.Contains(err.Error(), e.cache) {
		t.Errorf("the error does not name the cache directory %s: %v", e.cache, err)
	}
	if srv.requests() != 0 {
		t.Errorf("%d requests made although nothing could be written", srv.requests())
	}
	if c := e.consent(t); c.Enabled {
		t.Errorf("consent recorded: %+v", c)
	}
}

// TestEdgeReadOnlyCacheWithVerifiedAsset: a read-only cache (an
// administrator's pre-seeded one) that already holds the verified asset but
// not its licence. The asset needs no write, so enabling should succeed.
func TestEdgeReadOnlyCacheWithVerifiedAsset(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX permissions, not as root")
	}
	e := newEnv(t)
	body := asset(4096)
	pin := pinFor(body)
	seed(t, e, pin, body)
	_ = os.Remove(filepath.Join(e.cache, pin.AssetName+".LICENSE"))
	if err := os.Chmod(e.cache, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.cache, 0o700) })
	t.Setenv(download.OfflineEnv, "1")

	// The runtime path never writes, so it works.
	if _, err := Locate(consentFor(pin), pin, e.cache); err != nil {
		t.Fatalf("Locate on a read-only cache: %v", err)
	}
	out, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, ""))
	if err != nil {
		t.Fatalf("enable fails on a read-only cache that holds the verified asset, only because the licence cannot be written: %v", err)
	}
	if !out.Enabled || out.Result.Source != SourceCache {
		t.Fatalf("enable on a read-only cache = %+v", out)
	}
	if len(out.Result.Notes) != 1 || !strings.Contains(out.Result.Notes[0], "licence") {
		t.Errorf("the missing licence is not reported: %q", out.Result.Notes)
	}
	if !e.consent(t).Covers(pin.ModelID, pin.SHA256) {
		t.Error("consent not recorded")
	}
}

// TestEdgeCacheSwappedAfterVerification: the cached file replaced after it
// was verified (same size, other bytes) is refused at the next Locate, and
// the next enable replaces it with the pinned bytes.
func TestEdgeCacheSwappedAfterVerification(t *testing.T) {
	e := newEnv(t)
	body := asset(8192)
	pin := pinFor(body)
	srv := newServer(t, pin.AssetName, body)
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.cache, pin.AssetName)
	if _, err := Locate(consentFor(pin), pin, e.cache); err != nil {
		t.Fatal(err)
	}
	swapped := append([]byte(nil), body...)
	swapped[100] ^= 0x01
	if err := os.WriteFile(path, swapped, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(consentFor(pin), pin, e.cache); !errors.Is(err, ErrModelMismatch) {
		t.Fatalf("Locate after a swap = %v, want ErrModelMismatch", err)
	}
	// Truncated, too.
	if err := os.WriteFile(path, body[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(consentFor(pin), pin, e.cache); !errors.Is(err, ErrModelMismatch) {
		t.Fatalf("Locate after truncation = %v, want ErrModelMismatch", err)
	}
	before := srv.requests()
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(pin, srv.URL)); err != nil {
		t.Fatalf("enable over a swapped cache: %v", err)
	}
	if srv.requests() != before+1 {
		t.Errorf("enable over a corrupt cache made %d requests, want 1", srv.requests()-before)
	}
	if err := Verify(path, pin); err != nil {
		t.Fatal(err)
	}
}

// TestEdgeOfflineWithStaleConsent: consent recorded for an asset this build
// no longer pins, GRAPHLUME_OFFLINE=1. The runtime treats it as no consent
// and dials nothing; enable fails clearly when the new asset is not cached
// and succeeds from the cache when it is, never touching the network.
func TestEdgeOfflineWithStaleConsent(t *testing.T) {
	e := newEnv(t)
	oldBody, newBody := asset(4096), asset(4097)
	oldPin, newPin := pinFor(oldBody), pinFor(newBody)
	srv := newServer(t, newPin.AssetName, newBody)
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(oldPin, srv.URL)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.cache, oldPin.AssetName)); err != nil {
		t.Fatal(err)
	}
	before := srv.requests()
	t.Setenv(download.OfflineEnv, "1")

	if _, err := Locate(e.consent(t), newPin, e.cache); !errors.Is(err, ErrNotConsented) {
		t.Fatalf("Locate with consent for another asset = %v, want ErrNotConsented", err)
	}
	// A network mirror: a loopback one is this machine, which offline allows.
	_, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(newPin, "https://models.invalid/"))
	if !errors.Is(err, download.ErrOffline) || !strings.Contains(err.Error(), "--model-dir") {
		t.Fatalf("offline enable of an uncached asset = %v; want ErrOffline naming --model-dir", err)
	}
	if c := e.consent(t); c.Covers(newPin.ModelID, newPin.SHA256) {
		t.Fatalf("consent for the new asset recorded although nothing was fetched: %+v", c)
	}
	if err := os.WriteFile(filepath.Join(e.cache, newPin.AssetName), newBody, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(context.Background(), Ask{Explicit: true}, e.opts(newPin, srv.URL)); err != nil {
		t.Fatalf("offline enable from the cache: %v", err)
	}
	if !e.consent(t).Covers(newPin.ModelID, newPin.SHA256) {
		t.Fatal("offline enable from the cache did not record consent")
	}
	if n := srv.requests() - before; n != 0 {
		t.Fatalf("%d requests while offline", n)
	}
}
