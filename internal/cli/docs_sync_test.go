package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// TestGateWorkflowMatchesUserGuide: the guide tells users to copy the example
// workflow the repository ships, so the guide's YAML block must contain
// docs/examples/graphlume-gate.yml verbatim.
func TestGateWorkflowMatchesUserGuide(t *testing.T) {
	parallelTest(t)
	wf, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "graphlume-gate.yml"))
	if err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "USER_GUIDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(guide), string(wf)) {
		t.Error("docs/USER_GUIDE.md does not contain docs/examples/graphlume-gate.yml verbatim; update the guide's YAML block")
	}
}

// TestGateWorkflowCanFail: a gate whose steps end in `|| true` cannot fail,
// and `impact` takes --base/--head rather than a file argument.
func TestGateWorkflowCanFail(t *testing.T) {
	parallelTest(t)
	wf, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "graphlume-gate.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := unpinActions(string(wf))
	if strings.Contains(text, "|| true") {
		t.Error("gate workflow swallows failures with '|| true'")
	}
	for _, want := range []string{
		"graphlume resolve", "--fail-on", "impact --base",
		"report sarif", "report pr", "upload-sarif", "graphlume:pr-report",
		"indexers pins", "indexers install --yes --out-dir", "scip import", "actions/cache@v6",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("gate workflow is missing %q", want)
		}
	}
	// A fork PR's token cannot write security events; an unguarded upload
	// would fail the job before the gate runs.
	i := strings.Index(text, "name: Upload SARIF to Code Scanning")
	if i < 0 {
		t.Fatal("gate workflow has no SARIF upload step")
	}
	step := text[i:]
	if j := strings.Index(step[1:], "- name:"); j >= 0 {
		step = step[:j+1]
	}
	if !strings.Contains(step, "github.event.pull_request.head.repo.full_name == github.repository") {
		t.Error("SARIF upload step must be skipped for fork pull requests")
	}
}

// stepBody returns the text of the workflow step whose "- name:" line is name,
// up to the next step.
func stepBody(t *testing.T, text, name string) string {
	t.Helper()
	i := strings.Index(text, "- name: "+name)
	if i < 0 {
		t.Fatalf("gate workflow has no step %q", name)
	}
	step := text[i:]
	if j := strings.Index(step[1:], "- name:"); j >= 0 {
		step = step[:j+1]
	}
	return step
}

// TestGateWorkflowImportsCompilerFactsBeforeImpact: compiler facts only help
// if impact reads them, the stage must be switchable off without editing
// steps, and the gate must never build the repository (that is what
// --allow-repo-build authorises for Java).
func TestGateWorkflowImportsCompilerFactsBeforeImpact(t *testing.T) {
	parallelTest(t)
	wf, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "graphlume-gate.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(wf)

	resolve := strings.Index(text, "./bin/graphlume resolve")
	imported := strings.Index(text, "./bin/graphlume scip import")
	impactAt := strings.Index(text, "impact --base")
	if resolve < 0 || imported < 0 || impactAt < 0 {
		t.Fatalf("missing a step: resolve=%d scip import=%d impact=%d", resolve, imported, impactAt)
	}
	if resolve >= imported || imported >= impactAt {
		t.Errorf("scip import must run after resolve and before impact (resolve=%d import=%d impact=%d)",
			resolve, imported, impactAt)
	}
	if !strings.Contains(text, "GRAPHLUME_ACCURACY: auto") {
		t.Error("GRAPHLUME_ACCURACY must default to auto at the workflow level")
	}
	for _, name := range []string{"Pin Compiler Indexers", "Cache Compiler Indexers", "Import Compiler Facts"} {
		if !strings.Contains(stepBody(t, text, name), "if: env.GRAPHLUME_ACCURACY == 'auto'") {
			t.Errorf("step %q is not guarded by GRAPHLUME_ACCURACY", name)
		}
	}
	if !strings.Contains(stepBody(t, text, "Cache Compiler Indexers"), "hashFiles('graphlume-out/indexer-pins.txt')") {
		t.Error("the indexer cache must be keyed on the pinned versions and digests")
	}
	imp := stepBody(t, text, "Import Compiler Facts")
	for _, want := range []string{
		"::warning::compiler indexers unavailable",
		"::warning::scip import of",
	} {
		if !strings.Contains(imp, want) {
			t.Errorf("Import Compiler Facts must degrade with %q, not fail the gate", want)
		}
	}
	if !strings.Contains(text, "steps.setup-go.outputs.go-version") {
		t.Error("the indexer cache key must include the Go version scip-go is built with")
	}
	if strings.Contains(text, "--allow-repo-build") {
		t.Error("the gate must never run the repository's own build")
	}
}

// TestInstallationPageMatchesTheToolchainAndRelease: the installation page
// must not say "Go 1.23+" against `go 1.26.0` in go.mod, name archives of an
// outdated release, or describe install locations neither installer uses.
// Each of those is a fact stated somewhere else in the repository, so the page
// is compared with where it is stated.
func TestInstallationPageMatchesTheToolchainAndRelease(t *testing.T) {
	parallelTest(t)
	read := func(parts ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	page := read("docs", "getting-started", "installation.md")

	// The Go version: `go 1.26.0` in go.mod is "Go 1.26".
	var goMinor string
	for _, line := range strings.Split(read("go.mod"), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "go" {
			if v := strings.SplitN(f[1], ".", 3); len(v) >= 2 {
				goMinor = v[0] + "." + v[1]
			}
		}
	}
	if goMinor == "" {
		t.Fatal("go.mod has no go directive")
	}
	if !strings.Contains(page, "Go "+goMinor) {
		t.Errorf("installation.md does not say Go %s, which is what go.mod requires", goMinor)
	}
	// And names no other.
	for i := 0; i < len(page); i++ {
		if !strings.HasPrefix(page[i:], "Go 1.") {
			continue
		}
		rest := page[i+len("Go "):]
		end := 0
		for end < len(rest) && (rest[end] == '.' || (rest[end] >= '0' && rest[end] <= '9')) {
			end++
		}
		if got := strings.TrimRight(rest[:end], "."); got != goMinor && !strings.HasPrefix(got, goMinor+".") {
			t.Errorf("installation.md names Go %s; go.mod requires Go %s", got, goMinor)
		}
	}

	// The release the archive names are written for is the one the package
	// manifests point at, which the release process updates.
	scoop := read("packaging", "scoop", "graphlume.json")
	_, after, ok := strings.Cut(scoop, `"version": "`)
	if !ok {
		t.Fatal("packaging/scoop/graphlume.json has no version")
	}
	release := "v" + after[:strings.Index(after, `"`)]
	for _, field := range strings.FieldsFunc(page, func(r rune) bool { return r == '`' || r == ' ' || r == '\n' || r == '/' }) {
		if !strings.HasPrefix(field, "graphlume_v") {
			continue
		}
		if !strings.HasPrefix(field, "graphlume_"+release+"_") && !strings.HasPrefix(field, "graphlume_v1.1.0_") {
			t.Errorf("installation.md names %s; the current release is %s", field, release)
		}
	}
	// v1.0.0 published .tar.gz archives; from v1.1.0 they are .tar.xz.
	xz := strings.Contains(page, "graphlume_"+release+"_linux_amd64.tar.xz") || strings.Contains(page, "graphlume_v1.1.0_linux_amd64.tar.xz")
	gz := release == "v1.0.0" && strings.Contains(page, "graphlume_"+release+"_linux_amd64.tar.gz")
	if !xz && !gz {
		t.Errorf("installation.md names no archive of the current release %s", release)
	}

	// Where each installer puts the binary.
	if sh := read("install.sh"); !strings.Contains(sh, `INSTALL_DIR="${HOME}/.local/bin"`) || !strings.Contains(page, "`~/.local/bin`") {
		t.Error("installation.md and install.sh disagree about the default install directory (~/.local/bin)")
	}
	if ps := read("install.ps1"); !strings.Contains(ps, `$env:LOCALAPPDATA\Programs\graphlume`) ||
		!strings.Contains(page, `%LOCALAPPDATA%\Programs\graphlume`) {
		t.Error(`installation.md and install.ps1 disagree about the default install directory (%LOCALAPPDATA%\Programs\graphlume)`)
	}
	for _, stale := range []string{"`graphlume.exe` and `graphlume.exe`", "alias"} {
		if strings.Contains(page, stale) {
			t.Errorf("installation.md still says %q; there is one command and one name", stale)
		}
	}
}

// TestEveryCommandIsDocumented: every command `graphlume --help` lists has a
// heading in the CLI reference, docs/CLI.md (the copy under docs/reference/
// is written from it by a sync script and is not published, so it is not
// read here), and every command a coding agent is told to run has a mention
// in the user guide. prompt, handoff and snapshot were registered
// and in --help, yet appeared in no reference page, and nothing noticed.
func TestEveryCommandIsDocumented(t *testing.T) {
	parallelTest(t)
	heads := func(rel string) []string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "#") {
				out = append(out, line)
			}
		}
		return out
	}
	documented := func(headings []string, name string) bool {
		for _, h := range headings {
			if strings.Contains(h, "`"+name+"`") || strings.Contains(h, "`"+name+" ") {
				return true
			}
		}
		return false
	}
	headings := heads("docs/CLI.md")
	for _, c := range NewRoot().Commands() {
		if c.Hidden || c.Name() == "help" {
			continue
		}
		if !documented(headings, c.Name()) {
			t.Errorf("docs/CLI.md has no heading for the %q command; add a ### `%s` section, then sync the reference copy",
				c.Name(), c.Name())
		}
	}

	guide, err := os.ReadFile(filepath.Join("..", "..", "docs", "USER_GUIDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scope", "prompt", "handoff", "snapshot"} {
		if !strings.Contains(string(guide), "graphlume "+name) {
			t.Errorf("docs/USER_GUIDE.md never shows `graphlume %s`", name)
		}
	}
}

// TestOutlineHelpPromisesNoUnmeasuredReduction: outline's help promised "up
// to 90-95%". Measured with the same pruner on this repository the saving is
// 0% for Markdown and YAML and about 58% for a Go package; a range nobody
// measured is not a claim the help may make.
func TestOutlineHelpPromisesNoUnmeasuredReduction(t *testing.T) {
	parallelTest(t)
	promise := regexp.MustCompile(`\d+\s*[-–]\s*\d+\s*%|up to \d+\s*%`)
	for _, c := range NewRoot().Commands() {
		if c.Name() != "outline" {
			continue
		}
		if m := promise.FindString(c.Short + "\n" + c.Long); m != "" {
			t.Fatalf("outline's help promises %q", m)
		}
		return
	}
	t.Fatal("no outline command")
}

func TestNoModelDownloadClaims(t *testing.T) {
	parallelTest(t)
	files := []string{
		"docs/USER_GUIDE.md",
		".github/SECURITY.md",
		"Dockerfile",
		"internal/semantic/builtin/builtin.go",
		"docs/security.md",
		"README.md",
	}
	banned := []string{
		"downloads the embedding model",
		"downloaded on consent",
		"[Y/n] defaults to yes",
		"[Y/n]` defaults to yes",
	}
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join("..", "..", rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(data)
		for _, phrase := range banned {
			if strings.Contains(text, phrase) {
				t.Errorf("%s still contains stale model-download claim %q", rel, phrase)
			}
		}
	}
}

func TestUserGuideInitFlagsMatchCLI(t *testing.T) {
	parallelTest(t)
	initCmd, _, err := NewRoot().Find([]string{"init"})
	if err != nil {
		t.Fatalf("find init: %v", err)
	}
	cliFlags := make(map[string]bool)
	initCmd.Flags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden {
			cliFlags[f.Name] = true
		}
	})

	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "USER_GUIDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	start := strings.Index(text, "## 2. Set up a project")
	if start < 0 {
		t.Fatal("USER_GUIDE.md missing section 2")
	}
	sec := text[start:]
	end := strings.Index(sec, "### Step by step")
	if end < 0 {
		t.Fatal("USER_GUIDE.md missing Step by step")
	}
	table := sec[:end]

	flagRe := regexp.MustCompile(`--([a-z0-9-]+)`)
	docFlags := make(map[string]bool)
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "| `--") {
			continue
		}
		firstCol := strings.SplitN(line, "|", 3)[1]
		for _, m := range flagRe.FindAllStringSubmatch(firstCol, -1) {
			docFlags[m[1]] = true
		}
	}

	for f := range cliFlags {
		if !docFlags[f] {
			t.Errorf("init flag --%s is in CLI but missing from USER_GUIDE.md init table", f)
		}
	}
	for f := range docFlags {
		if !cliFlags[f] {
			t.Errorf("init flag --%s is in USER_GUIDE.md init table but not in CLI", f)
		}
	}
}

func TestInstallDocNamesCurrentVersion(t *testing.T) {
	parallelTest(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "getting-started", "installation.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "zero CGO") {
		t.Error("installation.md still claims 'zero CGO' instead of 'no CGO except the _cgo Linux archives'")
	}
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "graphlume_") {
			if strings.Contains(line, "v1.0.0") {
				t.Errorf("installation.md:%d still names v1.0.0: %s", i+1, line)
			}
			if strings.Contains(line, ".tar.gz") {
				t.Errorf("installation.md:%d still names .tar.gz: %s", i+1, line)
			}
		}
	}
}
