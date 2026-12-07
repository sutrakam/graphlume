package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// An npm indexer installs into a prefix GraphLume owns, so it neither needs
// write access to npm's global prefix nor depends on that prefix being on PATH.
func TestNPMInstallUsesAPrefixGraphLumeOwns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	const payload = "the expected package"
	r := newFakeRunner("npm")
	fakeNPM(r, payload)
	pin := npmPin(sha256Of(payload))
	r.handle("npm", withInstallSideEffect(r, payload, pin))
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, NPMInstall: config.NPMInstallNPM, Audit: &MemoryAudit{}}
	if _, err := p.Ensure(context.Background(), pin); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	for _, c := range r.calls() {
		if !contains(c.Args, "install") {
			continue
		}
		i := indexOf(c.Args, "--prefix")
		if i < 0 || i+1 >= len(c.Args) || c.Args[i+1] != NPMPrefixDir() {
			t.Fatalf("npm install was not given GraphLume's prefix: %v", c.Argv())
		}
		if !strings.HasSuffix(NPMPrefixDir(), filepath.Join(".graphlume", "npm")) {
			t.Fatalf("unexpected prefix %q", NPMPrefixDir())
		}
		return
	}
	t.Fatal("no npm install call recorded")
}

func indexOf(args []string, want string) int {
	for i, a := range args {
		if a == want {
			return i
		}
	}
	return -1
}

// A binary in the npm prefix is found even though that directory is not on
// PATH: it is what makes "installed but not on PATH" impossible.
func TestLookPathFindsAnIndexerInTheNPMPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix layout")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	bin := npmBinDir()
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(bin, "scip-python")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // test fixture
		t.Fatal(err)
	}
	got, err := (ExecRunner{}).LookPath("scip-python")
	if err != nil || got != want {
		t.Fatalf("LookPath = %q, %v; want %q", got, err, want)
	}
}

// The plan names each download once, with the exact artifact and its source,
// and leaves out Go, which the built-in type checker proves.
func TestPlanInstallsNamesWhatWillBeFetched(t *testing.T) {
	plan := Plan{Steps: []Step{
		{Project: Project{Language: LangPython}, Indexer: SCIPPython, Pin: mustPin(t, LangPython), NeedsProvision: true},
		{Project: Project{Language: LangPython, Dir: "b"}, Indexer: SCIPPython, Pin: mustPin(t, LangPython), NeedsProvision: true},
		{Project: Project{Language: LangGo}, Indexer: SCIPGo, Pin: mustPin(t, LangGo), NeedsProvision: true},
		{Project: Project{Language: LangTypeScript}, Indexer: SCIPTypeScript, Pin: mustPin(t, LangTypeScript)},
		{Project: Project{Language: LangJava}, Indexer: SCIPJava, Pin: mustPin(t, LangJava), NeedsProvision: true, Blocked: true},
	}}
	got := plan.Installs(true)
	if len(got) != 1 || got[0].Indexer != SCIPPython {
		t.Fatalf("Installs(skipGo) = %+v, want only scip-python once", got)
	}
	line := got[0].String()
	for _, want := range []string{"scip-python", "@sourcegraph/scip-python@", "npm registry"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q does not mention %q", line, want)
		}
	}
	if all := plan.Installs(false); len(all) != 2 {
		t.Errorf("Installs(false) = %d entries, want python and go", len(all))
	}
}

func mustPin(t *testing.T, l Language) Pin {
	t.Helper()
	p, ok := PinFor(l)
	if !ok {
		t.Fatalf("no pin for %s", l)
	}
	return p
}

// A failed install is reported and the others still run: an indexer that
// cannot be fetched never stops the onboarding.
func TestProvisionReportsFailuresAndContinues(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("GRAPHLUME_OFFLINE", "1") // no network: the native npm route fails too
	r := newFakeRunner()               // no npm, no go: every install fails
	plan := Plan{ProvisionPolicy: config.ProvisionAuto}
	installs := []Install{
		{Indexer: SCIPPython, Language: LangPython, Pin: mustPin(t, LangPython)},
		{Indexer: SCIPTypeScript, Language: LangTypeScript, Pin: mustPin(t, LangTypeScript)},
	}
	done, failed := Provision(context.Background(), plan, installs, Options{Runner: r})
	if len(done) != 0 || len(failed) != 2 {
		t.Fatalf("done=%d failed=%d, want 0 and 2", len(done), len(failed))
	}
	for _, f := range failed {
		if f.Err == nil {
			t.Errorf("%s failure has no reason", f.Install.Indexer)
		}
	}
}

// With no npm on the machine (GraphLume's managed Node keeps only the node
// binary), a pin with an embedded closure is installed natively rather than
// refused for want of npm.
func TestNPMPinWithoutNPMFallsBackToTheVerifiedClosure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("GRAPHLUME_OFFLINE", "1") // the download is refused; the route is what is tested
	r := newFakeRunner()
	pin, ok := PinFor(LangPython)
	if !ok {
		t.Fatal("no python pin")
	}
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, NPMInstall: config.NPMInstallNPM}
	_, err := p.Ensure(context.Background(), pin)
	if err != nil && strings.Contains(err.Error(), "npm is required") {
		t.Fatalf("refused for want of npm instead of installing the closure: %v", err)
	}
	for _, c := range r.calls() {
		if strings.HasSuffix(c.Path, "npm") {
			t.Fatalf("ran npm: %v", c.Argv())
		}
	}
}

// The source and destination lines say what the install actually does: an
// npm pin with an embedded closure (the default, native install) unpacks
// every package after checking its pinned SHA-512, with no npm and into
// GraphLume's toolchain directory; one without a closure still goes through
// npm.
func TestInstallWordingFollowsTheInstallChannel(t *testing.T) {
	for _, ix := range npmClosures {
		var pin Pin
		for _, p := range pins {
			if p.Indexer == ix {
				pin = p
			}
		}
		if pin.Channel != ChannelNPM {
			t.Fatalf("%s: no npm pin", ix)
		}
		src, where := pin.Source(), Install{Pin: pin}.Where()
		if !strings.Contains(src, "SHA-512") || !strings.Contains(src, "registry.npmjs.org") {
			t.Errorf("%s Source() = %q, want the registry and each package's SHA-512", ix, src)
		}
		if strings.Contains(where, "npm prefix") || !strings.Contains(where, "toolchain directory") || !strings.Contains(where, "without npm") {
			t.Errorf("%s Where() = %q, want GraphLume's toolchain directory, without npm", ix, where)
		}
	}
	bare := Pin{Indexer: "no-closure", Channel: ChannelNPM}
	if src := bare.Source(); !strings.Contains(src, "SHA-256") || strings.Contains(src, "SHA-512") {
		t.Errorf("closure-less npm Source() = %q, want the tarball's SHA-256", src)
	}
	if where := (Install{Pin: bare}).Where(); !strings.Contains(where, "npm prefix") {
		t.Errorf("closure-less npm Where() = %q, want GraphLume's npm prefix", where)
	}
}
