package indexer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// writeLibrary puts a package.json where npm leaves pkg in GraphLume's
// prefix under home.
func writeLibrary(t *testing.T, home, pkg, version string) string {
	t.Helper()
	dir := filepath.Join(home, ".graphlume", "npm", "lib", "node_modules", pkg)
	if runtime.GOOS == "windows" {
		dir = filepath.Join(home, ".graphlume", "npm", "node_modules", pkg)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"` + pkg + `","version":"` + version + `"}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLibraryPinIsFoundByItsPackageDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	if !pin.Library || pin.Binary != "" || len(pin.VersionArgs) != 0 || pin.NPMPackage != "svelte2tsx" {
		t.Fatalf("pin %+v: want a library pin with no binary", pin)
	}
	p := &Provisioner{Runner: newFakeRunner(), Audit: &MemoryAudit{}}
	ctx := context.Background()
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("found %+v before anything was installed", inst)
	}
	writeLibrary(t, home, "svelte2tsx", "0.7.62")
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("another version was taken for the pinned one: %+v", inst)
	}
	dir := writeLibrary(t, home, "svelte2tsx", pin.Version)
	if len(pin.peerPackages()) == 0 {
		t.Fatal("svelte2tsx pins no peers")
	}
	// A peer missing: svelte2tsx alone is not ready.
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("found %+v with its peers missing", inst)
	}
	// A peer at another version (an install from before a re-pin) is not
	// the pinned one either, so the re-pinned peer gets installed.
	for _, peer := range pin.peerPackages() {
		writeLibrary(t, home, peer.Package, peer.Version)
	}
	writeLibrary(t, home, pin.peerPackages()[0].Package, "0.0.1")
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("found %+v with %s at another version", inst, pin.peerPackages()[0].Package)
	}
	writeLibrary(t, home, pin.peerPackages()[0].Package, pin.peerPackages()[0].Version)
	inst, ok := p.Available(ctx, pin)
	if !ok || inst.Path != dir || inst.Version != pin.Version || !inst.Preexisting {
		t.Fatalf("Available = %+v, %v; want the package directory %s at %s", inst, ok, dir, pin.Version)
	}
}

// Ref is what the consent prompt and the setup offer show: a pin with peers
// names every package it installs.
func TestRefNamesThePeers(t *testing.T) {
	pin := Svelte2TSXPin()
	if len(pin.Peers) != 0 {
		t.Fatalf("svelte2tsx still pins SHA-256 peers: %+v", pin.Peers)
	}
	if got, want := pin.Ref(), "svelte2tsx@0.7.63 (with svelte@5.57.3, typescript@5.9.3)"; got != want {
		t.Errorf("Ref() = %q, want %q", got, want)
	}
	if got := (Pin{Channel: ChannelNPM, NPMPackage: "x", Version: "1"}).Ref(); got != "x@1" {
		t.Errorf("Ref() without peers = %q", got)
	}
	if indexerSize[Svelte2TSX] == "" {
		t.Error("no installed size recorded for svelte2tsx")
	}
}

// A pin's peers are packed, checked against their own digests and installed in
// the same npm call, with npm told not to fetch peers itself.
func TestNPMInstallVerifiesAndInstallsPeers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	pin.TarballSHA256 = sha256Of("main")
	pin.Peers = []NPMPeer{
		{Package: "svelte", Version: "5.0.0", TarballSHA256: sha256Of("svelte")},
		{Package: "typescript", Version: "5.0.0", TarballSHA256: sha256Of("typescript")},
	}
	var installArgs []string
	r := newFakeRunner("npm")
	r.handle("npm", func(c Command) (Result, error) {
		switch {
		case contains(c.Args, "pack"):
			dest := flagValue(c.Args, "--pack-destination")
			name, body := "svelte2tsx-0.7.63.tgz", "main"
			switch {
			case contains(c.Args, "svelte@5.0.0"):
				name, body = "svelte-5.0.0.tgz", "svelte"
			case contains(c.Args, "typescript@5.0.0"):
				name, body = "typescript-5.0.0.tgz", "typescript"
			}
			if err := os.WriteFile(filepath.Join(dest, name), []byte(body), 0o600); err != nil {
				return Result{ExitCode: 1}, err
			}
		case contains(c.Args, "install"):
			installArgs = c.Args
			writeLibrary(t, home, "svelte2tsx", pin.Version)
			for _, peer := range pin.Peers {
				writeLibrary(t, home, peer.Package, peer.Version)
			}
		}
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Audit: &MemoryAudit{}}
	if _, err := p.npmInstall(context.Background(), pin); err != nil {
		t.Fatal(err)
	}
	if !contains(installArgs, "--legacy-peer-deps") {
		t.Errorf("npm may fetch peers itself: %v", installArgs)
	}
	tgz := 0
	for _, a := range installArgs {
		if filepath.Ext(a) == ".tgz" {
			tgz++
		}
	}
	if tgz != 3 {
		t.Errorf("want svelte2tsx and both peers installed from verified tarballs, got %v", installArgs)
	}

	// A peer whose bytes differ from its digest stops the install.
	pin.Peers[1].TarballSHA256 = sha256Of("something else")
	installArgs = nil
	if _, err := p.npmInstall(context.Background(), pin); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("a tampered peer was installed: %v", err)
	}
	if installArgs != nil {
		t.Fatalf("npm install ran after a peer failed its digest: %v", installArgs)
	}
}

// writeClosure lays out m under dir as an install would, package.json only.
func writeClosure(t *testing.T, dir string, m NPMManifest) {
	t.Helper()
	for _, pk := range append([]NPMPackage{m.Top}, m.Deps...) {
		d := filepath.Join(dir, filepath.FromSlash(pk.Dir()))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "package.json"), []byte(`{"name":"`+pk.Name+`","version":"`+pk.Version+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// svelte2tsx, svelte and typescript come from verified tarballs into the
// toolchain directory, with no npm on the machine and no launcher.
func TestLibraryPinInstallsNativelyIntoItsToolchainDir(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "svelte2tsx", Version: "0.7.63", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"package.json": `{"name":"svelte2tsx","version":"0.7.63"}`})
	svelte := NPMPackage{Name: "svelte", Version: "5.57.3", License: "MIT"}
	reg.add(&svelte, map[string]string{"package.json": `{"name":"svelte","version":"5.57.3"}`})
	m := NPMManifest{Top: top, Deps: []NPMPackage{svelte}, Peers: []string{"svelte"}}
	pin := Svelte2TSXPin()
	pin.TarballSHA256 = sha256Of(string(topBytes))
	p := &Provisioner{Runner: newFakeRunner(), Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.nativeInstallManifest(context.Background(), pin, m, reg.url)
	if err != nil {
		t.Fatal(err)
	}
	dir := ToolchainDir(Svelte2TSX, pin.Version)
	if inst.Path != filepath.Join(dir, "node_modules", "svelte2tsx") {
		t.Fatalf("path = %q", inst.Path)
	}
	if _, err := os.Stat(filepath.Join(dir, "bin")); !os.IsNotExist(err) {
		t.Error("a library got a launcher")
	}
}

func TestLibraryPinIsFoundInItsToolchainDir(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	m, _ := NPMManifestFor(Svelte2TSX)
	dir := ToolchainDir(Svelte2TSX, pin.Version)
	writeClosure(t, dir, NPMManifest{Top: m.Top, Deps: m.Deps[:len(m.Deps)-1]})
	if _, ok := libraryAvailable(pin); ok {
		t.Fatal("a closure missing a package was taken as installed")
	}
	writeClosure(t, dir, m)
	inst, ok := libraryAvailable(pin)
	if !ok || inst.Path != filepath.Join(dir, "node_modules", "svelte2tsx") || inst.Version != pin.Version {
		t.Fatalf("libraryAvailable = %+v, %v", inst, ok)
	}
}

func TestLibraryPinIsStillFoundInTheLegacyNPMPrefix(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	writeLibrary(t, home, "svelte2tsx", pin.Version)
	writeLibrary(t, home, "svelte", "5.57.3")
	if _, ok := libraryAvailable(pin); ok {
		t.Fatal("found without typescript beside it")
	}
	writeLibrary(t, home, "typescript", "5.9.3")
	if inst, ok := libraryAvailable(pin); !ok || inst.Path != NPMModuleDir("svelte2tsx") {
		t.Fatalf("1.0 install not found: %+v %v", inst, ok)
	}
}

func TestLibraryPinUnderNPMInstallsTheClosureWithNPMCI(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	pin := Svelte2TSXPin()
	m, _ := NPMManifestFor(Svelte2TSX)
	var args []string
	r := newFakeRunner("npm")
	r.handle("npm", func(c Command) (Result, error) {
		args = c.Args
		writeClosure(t, c.Dir, m)
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, NPMInstall: config.NPMInstallNPM}
	inst, err := p.installNPMPin(context.Background(), pin)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(args, "ci") || !contains(args, "--ignore-scripts") {
		t.Fatalf("npm ran %v, want npm ci --ignore-scripts", args)
	}
	if inst.Path != filepath.Join(ToolchainDir(Svelte2TSX, pin.Version), "node_modules", "svelte2tsx") {
		t.Fatalf("path = %q", inst.Path)
	}
}
