package indexer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

func sri(b []byte) string {
	h := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(h[:])
}

type fakeRegistry struct {
	srv   *httptest.Server
	blobs map[string][]byte
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	r := &fakeRegistry{blobs: map[string][]byte{}}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, ok := r.blobs[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *fakeRegistry) url(p NPMPackage) string {
	return r.srv.URL + "/" + p.Name + "-" + p.Version + ".tgz"
}

func (r *fakeRegistry) add(p *NPMPackage, files map[string]string) []byte {
	b := npmTarballBytes(files)
	p.Integrity = sri(b)
	r.blobs["/"+p.Name+"-"+p.Version+".tgz"] = b
	return b
}

func npmTarballBytes(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: "package/" + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func TestNativeInstallLaysOutAFlatClosureAndALauncher(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"package.json": `{"name":"tool"}`,
		"main.js": "const d=require('dep');console.log('tool '+d.v)"})
	dep := NPMPackage{Name: "dep", Version: "2.0.0", License: "MIT"}
	reg.add(&dep, map[string]string{"package.json": `{"name":"dep"}`, "index.js": "module.exports={v:'2'}"})
	m := NPMManifest{Top: top, Deps: []NPMPackage{dep}, Entry: "main.js"}
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, NPMPackage: "tool", TarballSHA256: hex.EncodeToString(sum[:])}

	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.nativeInstallManifest(context.Background(), pin, m, reg.url)
	if err != nil {
		t.Fatalf("nativeInstallManifest: %v", err)
	}
	dir := ToolchainDir("tool", "1.0.0")
	for _, f := range []string{"node_modules/tool/main.js", "node_modules/dep/index.js", npmInstalledMarker} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	wantLauncher := filepath.Join(dir, "bin", "tool")
	if runtime.GOOS == "windows" {
		wantLauncher += ".cmd"
	}
	if inst.Path != wantLauncher {
		t.Fatalf("path = %q, want %q", inst.Path, wantLauncher)
	}
	if node, err := exec.LookPath("node"); err == nil && runtime.GOOS != "windows" {
		out, err := exec.Command(inst.Path).CombinedOutput() //nolint:gosec // test launcher
		if err != nil || strings.TrimSpace(string(out)) != "tool 2" {
			t.Fatalf("launcher via %s: %q %v", node, out, err)
		}
	}
}

func TestNativeInstallRefusesATamperedDependency(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"main.js": "1"})
	dep := NPMPackage{Name: "dep", Version: "2.0.0", License: "MIT"}
	reg.add(&dep, map[string]string{"index.js": "2"})
	dep.Integrity = sri([]byte("something else"))
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, TarballSHA256: hex.EncodeToString(sum[:])}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := p.nativeInstallManifest(context.Background(), pin, NPMManifest{Top: top, Deps: []NPMPackage{dep}, Entry: "main.js"}, reg.url)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	if _, err := os.Stat(ToolchainDir("tool", "1.0.0")); !os.IsNotExist(err) {
		t.Fatal("a failed install left a toolchain directory")
	}
}

func TestLauncherQuotesItsPath(t *testing.T) {
	sh := launcherScript("node_modules/it's/main.js", false)
	if !strings.HasPrefix(sh, "#!/bin/sh\n") || !strings.Contains(sh, `exec node "$here"/'../node_modules/it'\''s/main.js' "$@"`) {
		t.Fatalf("sh launcher = %q", sh)
	}
	cmd := launcherScript("node_modules/a 100%/main.js", true)
	if !strings.Contains(cmd, `node "%~dp0..\node_modules\a 100%%\main.js" %*`) {
		t.Fatalf("cmd launcher = %q", cmd)
	}
}

// The full edition is unpacked wherever the user puts it, so a launcher must
// not name the directory it was written in.
func TestLauncherRunsAfterItsToolchainMoves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sh launcher")
	}
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "node"), []byte("#!/bin/sh\necho \"$1\"\n"), 0o755); err != nil { //nolint:gosec // test stand-in
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+"/usr/bin:/bin")
	stage := filepath.Join(t.TempDir(), "tool@1")
	if _, err := writeLauncher(stage, "/nowhere/tool@1", "tool", "node_modules/tool/main.js", false); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(stage, moved); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join(moved, "bin", "tool")).Output() //nolint:gosec // test launcher
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(moved)
	if want := filepath.Join(real, "bin") + "/../node_modules/tool/main.js"; strings.TrimSpace(string(out)) != want {
		t.Fatalf("node got %q, want %q", out, want)
	}
}

// A full edition for Windows is built on Linux: the launcher follows the
// target, not the builder.
func TestNativeInstallWritesTheTargetsLauncher(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"package.json": `{"name":"tool"}`, "main.js": "1"})
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, NPMPackage: "tool", TarballSHA256: hex.EncodeToString(sum[:])}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, Platform: "windows/amd64"}
	inst, err := p.nativeInstallManifest(context.Background(), pin, NPMManifest{Top: top, Entry: "main.js"}, reg.url)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(inst.Path)
	if err != nil || !strings.HasSuffix(inst.Path, "tool.cmd") || !strings.Contains(string(b), `%~dp0..\node_modules\tool\main.js`) {
		t.Fatalf("launcher %s = %q, %v", inst.Path, b, err)
	}
}

func TestNPMCILockfileNamesEveryPackageWithItsIntegrity(t *testing.T) {
	m, _ := NPMManifestFor(SCIPTypeScript)
	pkgJSON, lock, err := npmCIFiles(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pkgJSON), `"@sourcegraph/scip-typescript": "0.3.14"`) {
		t.Fatalf("package.json = %s", pkgJSON)
	}
	for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		if !strings.Contains(string(lock), `"node_modules/`+pk.Name+`"`) || !strings.Contains(string(lock), pk.Integrity) {
			t.Errorf("lock lacks %s", pk.Name)
		}
	}
}

func TestNPMPackageDirDefaultsToNodeModules(t *testing.T) {
	if got := (NPMPackage{Name: "@scope/a"}).Dir(); got != "node_modules/@scope/a" {
		t.Fatalf("Dir() = %q", got)
	}
	nested := NPMPackage{Name: "c", InstallDir: "node_modules/b/node_modules/c"}
	if got := nested.Dir(); got != "node_modules/b/node_modules/c" {
		t.Fatalf("Dir() = %q", got)
	}
}

// A package whose version conflicts with the hoisted one is unpacked under
// the package that needs it, where Node's resolution finds it first.
func TestNativeInstallNestsAPackageAtItsInstallDir(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"main.js": "1"})
	hoisted := NPMPackage{Name: "c", Version: "1.0.0", License: "MIT"}
	reg.add(&hoisted, map[string]string{"package.json": `{"name":"c","version":"1.0.0"}`})
	nested := NPMPackage{Name: "c", Version: "2.0.0", License: "MIT", InstallDir: "node_modules/tool/node_modules/c"}
	reg.add(&nested, map[string]string{"package.json": `{"name":"c","version":"2.0.0"}`})
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, TarballSHA256: hex.EncodeToString(sum[:])}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	m := NPMManifest{Top: top, Deps: []NPMPackage{hoisted, nested}, Entry: "main.js"}
	if _, err := p.nativeInstallManifest(context.Background(), pin, m, reg.url); err != nil {
		t.Fatal(err)
	}
	dir := ToolchainDir("tool", "1.0.0")
	for f, want := range map[string]string{
		"node_modules/c/package.json":                   `"version":"1.0.0"`,
		"node_modules/tool/node_modules/c/package.json": `"version":"2.0.0"`,
	} {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil || !strings.Contains(string(b), want) {
			t.Errorf("%s = %q, %v; want %s", f, b, err, want)
		}
	}
}

func TestNPMCILockfileKeysEachPackageByItsInstallDir(t *testing.T) {
	m := NPMManifest{
		Top:  NPMPackage{Name: "tool", Version: "1.0.0", Integrity: "sha512-top"},
		Deps: []NPMPackage{{Name: "c", Version: "1.0.0", Integrity: "sha512-c1"}, {Name: "c", Version: "2.0.0", Integrity: "sha512-c2", InstallDir: "node_modules/tool/node_modules/c"}},
	}
	_, lock, err := npmCIFiles(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"node_modules/c"`, `"node_modules/tool/node_modules/c"`, "sha512-c1", "sha512-c2"} {
		if !strings.Contains(string(lock), want) {
			t.Errorf("lock lacks %s:\n%s", want, lock)
		}
	}
}

// A Provisioner built without an install method installs natively: npm on
// PATH is never run for a pin with a closure.
func TestAnUnsetInstallMethodIsNative(t *testing.T) {
	t.Setenv(download.OfflineEnv, "1")
	r := newFakeRunner("npm")
	ran := false
	r.handle("npm", func(Command) (Result, error) { ran = true; return Result{}, nil })
	var pin Pin
	for _, pp := range Pins() {
		if pp.Indexer == SCIPPython {
			pin = pp
		}
	}
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := p.installNPMPin(context.Background(), pin)
	if ran {
		t.Fatal("npm ran for an unset install method")
	}
	if !errors.Is(err, download.ErrOffline) {
		t.Fatalf("err = %v, want the native download refused offline", err)
	}
}

// M2: a package with a hoisted and a nested version gives the top package
// the hoisted one, whichever is listed last.
func TestNPMCILockfileTopDependsOnTheHoistedVersion(t *testing.T) {
	m := NPMManifest{
		Top: NPMPackage{Name: "tool", Version: "1.0.0"},
		Deps: []NPMPackage{
			{Name: "a", Version: "1.0.0"},
			{Name: "b", Version: "1.0.0"},
			{Name: "a", Version: "2.0.0", InstallDir: "node_modules/b/node_modules/a"},
		},
	}
	_, lock, err := npmCIFiles(m)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Packages map[string]struct {
			Dependencies map[string]string `json:"dependencies"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(lock, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Packages["node_modules/tool"].Dependencies["a"]; got != "1.0.0" {
		t.Fatalf("tool depends on a@%s, want the hoisted 1.0.0", got)
	}
}
