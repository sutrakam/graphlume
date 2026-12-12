package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

func TestRenderThirdPartyIsDeterministicAndSorted(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	_, err := run(t, root, "licenses")
	if err == nil || !strings.Contains(err.Error(), "licenses --json") || strings.Contains(err.Error(), "go list") {
		t.Fatalf("licenses outside a Go module: %v", err)
	}
}

// TestThirdPartyAndNoticeNameEveryPinnedModel: the model GraphLume downloads
// on request is third-party material under its own licence. The inventory
// is generated from the pins, and THIRD_PARTY.md and NOTICE must name each
// one with its upstream repository, commit, licence and asset digest, so
// adding a pin without saying whose weights it is fails the build.
func TestThirdPartyAndNoticeNameEveryPinnedModel(t *testing.T) {
	parallelTest(t)
	rendered := renderThirdParty(nil)
	committed, err := os.ReadFile(filepath.Join("..", "..", "THIRD_PARTY.md"))
	if err != nil {
		t.Fatal(err)
	}
	notice, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	pins := semantic.Pins()
	if len(pins) == 0 {
		t.Fatal("no pinned models")
	}
	for _, p := range pins {
		for name, doc := range map[string]string{"generated inventory": rendered, "THIRD_PARTY.md": string(committed)} {
			for _, want := range []string{p.ModelID, p.UpstreamRepo, p.UpstreamCommit, p.License, p.SHA256} {
				if !strings.Contains(doc, want) {
					t.Errorf("%s does not name %q for the pinned model %s", name, want, p.ModelID)
				}
			}
		}
		for _, want := range []string{p.UpstreamRepo, p.UpstreamCommit, p.License} {
			if !strings.Contains(string(notice), want) {
				t.Errorf("NOTICE does not name %q for the pinned model %s", want, p.ModelID)
			}
		}
	}
	// --check compares module rows only; the model section must not look like one.
	for _, row := range inventoryRows(rendered) {
		t.Errorf("the model section added a module row to the inventory: %q", row)
	}
	// The committed section is the generated one, byte for byte.
	section := rendered[strings.Index(rendered, "## Model weights"):]
	if !strings.Contains(string(committed), section) {
		t.Error("THIRD_PARTY.md's model section differs from what `graphlume licenses` writes; run it")
	}
}

// TestModelNoticeHasNoInventedCopyright: the blink-code-16M weights are MIT
// per their model card's metadata, but the upstream repository has no
// LICENSE file and the card names no copyright holder for them (it credits
// the Minish team, Stephan Tulkens and Thomas van Dongen; the model2vec
// library's copyright line covers the library, not the weights). Every
// shipped statement about the weights — the licence written beside the
// cached asset, the licence recorded in the asset header, THIRD_PARTY.md and
// NOTICE — must say exactly that, with the upstream URL and commit, and must
// carry no copyright line: one would be invented.
func TestModelNoticeHasNoInventedCopyright(t *testing.T) {
	parallelTest(t)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", name)) // #nosec G304 -- fixed repository file
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	section := func(doc, from string) string {
		i := strings.Index(doc, from)
		if i < 0 {
			t.Fatalf("no section starting %q", from)
		}
		return doc[i:]
	}
	invented := regexp.MustCompile(`(?im)^\s*copyright\b|copyright\s*(\(c\)|©|\d{4})|©`)
	for _, p := range semantic.Pins() {
		// The header records the licence as an SPDX identifier only.
		if p.License != "MIT" {
			t.Errorf("%s: header licence %q, want the bare identifier MIT", p.ModelID, p.License)
		}
		surfaces := map[string]string{
			"licence beside the asset": p.LicenseText,
			"generated THIRD_PARTY.md": section(renderThirdParty(nil), "## Model weights"),
			"THIRD_PARTY.md":           section(read("THIRD_PARTY.md"), "## Model weights"),
			"NOTICE":                   section(read("NOTICE"), "The optional semantic search model"),
		}
		for name, doc := range surfaces {
			if m := invented.FindString(doc); m != "" {
				t.Errorf("%s: %s has a copyright line (%q); upstream names no holder", p.ModelID, name, m)
			}
			flat := strings.Join(strings.Fields(doc), " ")
			for _, want := range []string{"declares the MIT license", "no LICENSE file", "no copyright holder",
				"the Minish team, Stephan Tulkens and Thomas van Dongen",
				"https://huggingface.co/" + p.UpstreamRepo, p.UpstreamCommit} {
				if !strings.Contains(flat, want) {
					t.Errorf("%s: %s lacks %q", p.ModelID, name, want)
				}
			}
		}
		for _, want := range []string{"MIT License", "Permission is hereby granted, free of charge",
			"THE SOFTWARE IS PROVIDED \"AS IS\""} {
			if !strings.Contains(p.LicenseText, want) {
				t.Errorf("%s: the licence beside the asset lacks the MIT text %q", p.ModelID, want)
			}
		}
	}
}

// fakeGoDeps puts a go on PATH that answers `go list -m -json all` with the
// module graph and `go list -deps` with what a target links: example.com/a
// everywhere, example.com/b only on windows, example.com/ts only in the cgo
// build, and example.com/testonly in the graph but linked nowhere.
func fakeGoDeps(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake go is a shell script")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  "list -m -json all")
    printf '{"Path":"example.com/a","Version":"v1.0.0"}{"Path":"example.com/b","Version":"v2.0.0","Indirect":true}{"Path":"example.com/testonly","Version":"v0.1.0"}{"Path":"example.com/ts","Version":"v0.3.0"}' ;;
  *cgo_parser*)
    printf 'example.com/a v1.0.0\nexample.com/ts v0.3.0\n' ;;
  list\ -deps*)
    if [ "$GOOS" = windows ]; then printf 'example.com/a v1.0.0\nexample.com/b v2.0.0\n'; else printf 'example.com/a v1.0.0\n'; fi ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil { //nolint:gosec // test stand-in must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// THIRD_PARTY.md once listed the whole module graph (176 modules, 31 with an
// unknown licence) while the binary linked 67, so it claimed test-only
// modules were "compiled into the released binary". It now lists what each
// release target links, which is exactly what `go version -m` prints.
func TestShippedModulesComeFromTheBuildNotTheGraph(t *testing.T) {
	fakeGoDeps(t)
	mods, err := listShippedModules(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]moduleInfo{}
	for _, m := range mods {
		got[m.Path] = m
	}
	if _, ok := got["example.com/testonly"]; ok {
		t.Error("a module no target links is listed")
	}
	if a := got["example.com/a"]; targetsCell(a) != "all" || a.Indirect || a.CgoOnly {
		t.Errorf("example.com/a = %+v (targets %q), want linked everywhere, direct", a, targetsCell(a))
	}
	if b := got["example.com/b"]; targetsCell(b) != "windows/386, windows/amd64, windows/arm64" || !b.Indirect {
		t.Errorf("example.com/b = %+v (targets %q), want the windows targets only, indirect", b, targetsCell(b))
	}
	if ts := got["example.com/ts"]; !ts.CgoOnly {
		t.Errorf("example.com/ts = %+v, want cgo-only", ts)
	}
	doc := renderThirdParty(mods)
	if !strings.Contains(doc, "| `example.com/b` | v2.0.0 | no | unknown | windows/386, windows/amd64, windows/arm64 |") {
		t.Errorf("windows-only row missing:\n%s", doc)
	}
	cgo := doc[strings.Index(doc, "## Linked only into the cgo builds"):]
	if !strings.Contains(cgo, "`example.com/ts`") {
		t.Errorf("cgo-only module not in its own section:\n%s", doc)
	}
	if strings.Contains(doc, "Every module below is compiled into the released binary") {
		t.Error("the old, false header is still written")
	}
}

// releaseTargets must be the builds build-release.yml runs, or the inventory
// describes binaries nobody ships.
func TestReleaseTargetsMatchTheWorkflow(t *testing.T) {
	parallelTest(t)
	wf := repoFile(t, buildWorkflow)
	re := regexp.MustCompile(`CGO_ENABLED=([01]) GOOS=([a-z0-9]+) GOARCH=([a-z0-9]+)(?: GOARM=[0-9]+)? go build( -tags cgo_parser)?`)
	var inWorkflow []string
	for _, m := range re.FindAllStringSubmatch(wf, -1) {
		inWorkflow = append(inWorkflow, releaseTarget{GOOS: m[2], GOARCH: m[3], Cgo: m[1] == "1"}.String())
	}
	var ours []string
	for _, rt := range releaseTargets {
		ours = append(ours, rt.String())
	}
	sort.Strings(inWorkflow)
	sort.Strings(ours)
	if strings.Join(inWorkflow, " ") != strings.Join(ours, " ") {
		t.Errorf("build-release.yml builds %v; releaseTargets lists %v", inWorkflow, ours)
	}
}
