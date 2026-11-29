package indexer

import (
	"context"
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
	inst, ok := p.Available(ctx, pin)
	if !ok || inst.Path != dir || inst.Version != pin.Version || !inst.Preexisting {
		t.Fatalf("Available = %+v, %v; want the package directory %s at %s", inst, ok, dir, pin.Version)
	}
}

func TestLibraryPinInstallsIntoTheNPMPrefix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const payload = "the svelte2tsx tarball"
	pin := Svelte2TSXPin()
	pin.TarballSHA256 = sha256Of(payload)
	r := newFakeRunner("npm")
	r.handle("npm", func(c Command) (Result, error) {
		switch {
		case contains(c.Args, "pack"):
			dest := flagValue(c.Args, "--pack-destination")
			if err := os.WriteFile(filepath.Join(dest, "svelte2tsx-0.7.63.tgz"), []byte(payload), 0o600); err != nil {
				return Result{ExitCode: 1}, err
			}
		case contains(c.Args, "install"):
			writeLibrary(t, home, "svelte2tsx", pin.Version)
		}
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.Ensure(context.Background(), pin)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if inst.Preexisting || inst.Path != NPMModuleDir("svelte2tsx") || inst.Version != pin.Version {
		t.Fatalf("installed %+v; want a fresh install in %s", inst, NPMModuleDir("svelte2tsx"))
	}
}
