package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRenderThirdPartyIsDeterministicAndSorted(t *testing.T) {
	mods := []moduleInfo{
		{Path: "github.com/spf13/cobra", Version: "v1.8.0"},
		{Path: "github.com/odvcencio/gotreesitter", Version: "v0.1.0"},
	}

	got := renderThirdParty(mods)

	if !strings.Contains(got, "| `github.com/odvcencio/gotreesitter` | v0.1.0 |") {
		t.Fatalf("gotreesitter row missing from:\n%s", got)
	}
	iGot := strings.Index(got, "gotreesitter")
	iCobra := strings.Index(got, "cobra")
	if iGot > iCobra {
		t.Fatalf("rows are not sorted by module path:\n%s", got)
	}
	if strings.Contains(got, "TODO") || strings.Contains(got, "TBD") {
		t.Fatal("generated inventory contains a placeholder")
	}
	if renderThirdParty(mods) != got {
		t.Fatal("renderThirdParty is not deterministic")
	}
}

// fakeGo puts a go on PATH that reports the GOTOOLCHAIN it was given as a
// module version, so a test can see the environment listModules chose.
func fakeGo(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake go is a shell script")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"Path\":\"example.com/m\",\"Version\":\"%s\"}' \"${GOTOOLCHAIN:-unset}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// TestLicensesUseTheInstalledGo: with GOTOOLCHAIN unset, a go.mod asking for a
// newer Go made `licenses` download a toolchain without a word.
func TestLicensesUseTheInstalledGo(t *testing.T) {
	fakeGo(t)
	t.Setenv("GOTOOLCHAIN", "")
	mods, err := listModules(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 1 || mods[0].Version != "local" {
		t.Fatalf("go list ran with GOTOOLCHAIN=%v, want local", mods)
	}
}

// TestLicensesHonourTheUsersToolchainChoice: GOTOOLCHAIN=auto is how a user
// lets the go command fetch the Go a go.mod needs; it is not overridden.
func TestLicensesHonourTheUsersToolchainChoice(t *testing.T) {
	fakeGo(t)
	t.Setenv("GOTOOLCHAIN", "auto")
	mods, err := listModules(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) != 1 || mods[0].Version != "auto" {
		t.Fatalf("go list ran with GOTOOLCHAIN=%v, want auto", mods)
	}
}

// Outside a Go module the inventory cannot be built, and the error says
// what to run instead rather than relaying go list's.
func TestLicensesOutsideAGoModuleNamesTheAlternative(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	_, err := run(t, root, "licenses")
	if err == nil || !strings.Contains(err.Error(), "licenses --json") || strings.Contains(err.Error(), "go list") {
		t.Fatalf("licenses outside a Go module: %v", err)
	}
}
