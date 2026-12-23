package indexer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A semver release, or a dated one (rust-analyzer tags its weekly releases
// YYYY-MM-DD, and each tag names one immutable build).
var exactVersion = regexp.MustCompile(`^(v?\d+\.\d+\.\d+|\d{4}-\d{2}-\d{2})$`)

// Every pin and every peer names one release: no range, no tag, no "latest".
// A range is a decision to run whatever was published last.
func TestPinsNameExactVersions(t *testing.T) {
	for _, p := range pins {
		if !exactVersion.MatchString(p.Version) {
			t.Errorf("%s: version %q is not an exact release", p.Indexer, p.Version)
		}
		for _, peer := range p.Peers {
			if !exactVersion.MatchString(peer.Version) {
				t.Errorf("%s: peer %s version %q is not an exact release", p.Indexer, peer.Package, peer.Version)
			}
			if len(peer.TarballSHA256) != 64 {
				t.Errorf("%s: peer %s has no recorded tarball digest", p.Indexer, peer.Package)
			}
		}
		for _, arg := range p.DockerEntry {
			if i := strings.LastIndex(arg, "@"); i > 0 && !exactVersion.MatchString(arg[i+1:]) {
				t.Errorf("%s: docker entry %q does not name an exact release", p.Indexer, arg)
			}
		}
	}
}

func scipTypeScriptPin(t *testing.T) Pin {
	t.Helper()
	for _, p := range pins {
		if p.Indexer == SCIPTypeScript {
			return p
		}
	}
	t.Fatal("no scip-typescript pin")
	return Pin{}
}

// scip-typescript's analysis depends on the TypeScript compiler it loads.
func TestSCIPTypeScriptPinsTheTypeScriptCompiler(t *testing.T) {
	want := NPMPeer{Package: "typescript", Version: "5.9.3",
		TarballSHA256: "10e108c9cf7d5f2879053dff18515fb405abf2ccef63eaaf017d9c571687a1d3"}
	for _, peer := range scipTypeScriptPin(t).Peers {
		if peer == want {
			return
		}
	}
	t.Fatalf("scip-typescript peers = %+v, want %+v among them", scipTypeScriptPin(t).Peers, want)
}

// After a global install, a peer's copy nested under the package (npm's
// answer to the package's own semver range) is removed, so Node resolves the
// pinned top-level copy.
func TestDropNestedPeersLeavesOnlyThePinnedCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := scipTypeScriptPin(t)
	nested := filepath.Join(NPMModuleDir(pin.NPMPackage), "node_modules", "typescript")
	top := NPMModuleDir("typescript")
	for _, d := range []string{nested, top} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "package.json"), []byte(`{"name":"typescript"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := dropNestedPeers(pin); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Errorf("the nested typescript survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(top, "package.json")); err != nil {
		t.Errorf("the pinned top-level typescript was removed: %v", err)
	}
	// Nothing nested is fine too.
	if err := dropNestedPeers(pin); err != nil {
		t.Errorf("second call: %v", err)
	}
}
