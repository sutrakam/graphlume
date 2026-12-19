package cli

// The dependency inventory is generated, not written. A hand-maintained list
// is wrong within a month and nobody notices, because nothing checks it. This
// makes the file a build output and `--check` makes CI the thing that notices.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/analyze/licenses"
	"github.com/sutrakam/graphlume/internal/grammarset"
	"github.com/sutrakam/graphlume/internal/semantic"

	"github.com/spf13/cobra"
)

// thirdPartyFile is the inventory's path, relative to the repository root.
const thirdPartyFile = "THIRD_PARTY.md"

// moduleInfo is the slice of `go list -m -json all` this inventory needs.
type moduleInfo struct {
	Path    string `json:"Path"`
	Version string `json:"Version"`
	Main    bool   `json:"Main"`
	// Indirect modules are still shipped in the binary, so they are listed.
	Indirect bool `json:"Indirect"`
	// License is the SPDX expression found in the local module cache, or
	// empty. Not part of `go list` output.
	License string `json:"-"`
	// Targets are the release builds that link the module, as
	// releaseTarget.String() spells them. Not part of `go list` output.
	Targets []string `json:"-"`
	// CgoOnly is a module linked only into the cgo builds.
	CgoOnly bool `json:"-"`
}

// listModules returns every module in the build graph except the main module.
func listModules(root string) ([]moduleInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-json", "all")
	cmd.Dir = root
	// The installed Go answers, unless the user chose otherwise: with the
	// default (auto), a go.mod asking for a newer Go made this download a
	// whole toolchain without a word.
	if strings.TrimSpace(os.Getenv("GOTOOLCHAIN")) == "" {
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "requires go >=") {
			msg += " — install that Go, or set GOTOOLCHAIN=auto to let the go command download it"
		}
		return nil, fmt.Errorf("go list -m: %w: %s", err, msg)
	}

	var mods []moduleInfo
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for dec.More() {
		var m moduleInfo
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if m.Main || m.Version == "" {
			continue
		}
		mods = append(mods, m)
	}
	return mods, nil
}

// releaseTarget is one binary .github/workflows/release.yml builds.
type releaseTarget struct {
	GOOS, GOARCH string
	Cgo          bool // CGO_ENABLED=1 -tags cgo_parser: the *_cgo archives
}

func (t releaseTarget) String() string {
	s := t.GOOS + "/" + t.GOARCH
	if t.Cgo {
		s += "+cgo"
	}
	return s
}

// releaseTargets mirrors the go build lines of build-release.yml;
// TestReleaseTargetsMatchTheWorkflow keeps the two in step.
var releaseTargets = []releaseTarget{
	{GOOS: "darwin", GOARCH: "amd64"}, {GOOS: "darwin", GOARCH: "arm64"},
	{GOOS: "linux", GOARCH: "amd64"}, {GOOS: "linux", GOARCH: "arm64"},
	{GOOS: "linux", GOARCH: "arm"}, {GOOS: "linux", GOARCH: "386"},
	{GOOS: "freebsd", GOARCH: "amd64"},
	{GOOS: "freebsd", GOARCH: "arm64"},
	{GOOS: "windows", GOARCH: "amd64"}, {GOOS: "windows", GOARCH: "arm64"},
	{GOOS: "windows", GOARCH: "386"},
	{GOOS: "linux", GOARCH: "amd64", Cgo: true}, {GOOS: "linux", GOARCH: "arm64", Cgo: true},
}

// goCommandEnv is the environment go is run with: the installed Go answers
// unless the user chose otherwise (see listModules).
func goCommandEnv() []string {
	env := os.Environ()
	if strings.TrimSpace(os.Getenv("GOTOOLCHAIN")) == "" {
		env = append(env, "GOTOOLCHAIN=local")
	}
	return env
}

// linkedModulesFormat prints one "path version" line per linked module, and
// for a module replaced by a directory in this tree (a replace with no
// version) that directory as a third field: "path version dir".
const linkedModulesFormat = "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{if and .Replace (not .Replace.Version)}} {{.Replace.Path}}{{end}}{{end}}{{end}}"

// inTreeFork is a third-party module go.mod replaces with a directory in this
// tree: GraphLume's fork of it, still under the upstream's licence, whose
// notice the directory's LICENSE file carries.
type inTreeFork struct {
	Dir     string // the replace directive's directory, as go.mod spells it
	License string // the upstream's SPDX licence
}

// inTreeForks is every in-tree fork the inventory accepts. A fork stays in
// the inventory under its upstream path, the version go.mod requires and the
// upstream licence; a directory replacement not named here fails listing and
// the release gate, so a new fork cannot leave the inventory unchecked.
var inTreeForks = map[string]inTreeFork{
	"github.com/mattn/go-pointer": {Dir: "./internal/thirdparty/gopointer", License: "MIT"},
}

// parseLinkedModules reads linkedModulesFormat's output into path → version.
func parseLinkedModules(out string) (map[string]string, error) {
	mods := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if len(f) > 2 {
			if fork, ok := inTreeForks[f[0]]; !ok || fork.Dir != f[2] {
				return nil, fmt.Errorf("go.mod replaces %s with the directory %s, which is not a known in-tree fork: add it to inTreeForks with its upstream licence", f[0], f[2])
			}
		}
		mods[f[0]] = f[1]
	}
	return mods, nil
}

// applyInTreeForkLicences sets each in-tree fork's licence to its upstream's:
// the fork's source is not in the module cache the detection reads.
func applyInTreeForkLicences(mods []moduleInfo) {
	for i := range mods {
		if fork, ok := inTreeForks[mods[i].Path]; ok {
			mods[i].License = fork.License
		}
	}
}

// linkedModules lists the modules whose packages ./cmd/graphlume links for
// one target: exactly the `dep` lines `go version -m` prints for that
// binary, computed without building it.
func linkedModules(ctx context.Context, root string, t releaseTarget) (map[string]string, error) {
	args := []string{"list", "-deps"}
	cgo := "0"
	if t.Cgo {
		args = append(args, "-tags", "cgo_parser")
		cgo = "1"
	}
	args = append(args, "-f", linkedModulesFormat, "./cmd/graphlume")
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	cmd.Env = append(goCommandEnv(), "GOOS="+t.GOOS, "GOARCH="+t.GOARCH, "CGO_ENABLED="+cgo)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -deps for %s: %w: %s", t, err, strings.TrimSpace(stderr.String()))
	}
	return parseLinkedModules(string(out))
}

// listShippedModules returns every module linked into at least one release
// binary, with the targets that link it. Direct or indirect comes from the
// module graph.
func listShippedModules(root string) ([]moduleInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	graph, err := listModules(root)
	if err != nil {
		return nil, err
	}
	indirect := map[string]bool{}
	for _, m := range graph {
		indirect[m.Path] = m.Indirect
	}
	byPath := map[string]*moduleInfo{}
	pure := map[string]bool{}
	for _, t := range releaseTargets {
		mods, err := linkedModules(ctx, root, t)
		if err != nil {
			return nil, err
		}
		for p, v := range mods {
			m := byPath[p]
			if m == nil {
				m = &moduleInfo{Path: p, Version: v, Indirect: indirect[p]}
				byPath[p] = m
			}
			if m.Version != v {
				return nil, fmt.Errorf("the release targets link %s at two versions, %s and %s", p, m.Version, v)
			}
			m.Targets = append(m.Targets, t.String())
			if !t.Cgo {
				pure[p] = true
			}
		}
	}
	out := make([]moduleInfo, 0, len(byPath))
	for p, m := range byPath {
		m.CgoOnly = !pure[p]
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// targetsCell is the Targets column: "all" for a module every CGO_ENABLED=0
// target links, else the targets by name.
func targetsCell(m moduleInfo) string {
	var plain []string
	for _, t := range m.Targets {
		if !strings.HasSuffix(t, "+cgo") {
			plain = append(plain, t)
		}
	}
	n := 0
	for _, t := range releaseTargets {
		if !t.Cgo {
			n++
		}
	}
	if len(plain) == n {
		return "all"
	}
	if len(plain) == 0 {
		plain = m.Targets
	}
	s := append([]string(nil), plain...)
	sort.Strings(s)
	return strings.Join(s, ", ")
}

// renderThirdParty produces the inventory. Sorted by module path so the output
// is byte-identical across runs and a diff means a real dependency change.
func renderThirdParty(mods []moduleInfo) string {
	sorted := make([]moduleInfo, len(mods))
	copy(sorted, mods)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	var b strings.Builder
	b.WriteString("# Third-party dependencies\n\n")
	b.WriteString("Generated by `graphlume licenses`. Do not edit by hand —\n")
	b.WriteString("CI asserts this file matches what the release binaries link.\n\n")
	b.WriteString("Each module below is linked into at least one released binary: the\n")
	b.WriteString("five `CGO_ENABLED=0` targets in the first table, and the two Linux `_cgo`\n")
	b.WriteString("builds in the second. Test-only and unbuilt modules are not listed.\n")
	b.WriteString("\"Targets\" names the binaries that link a module; \"all\" is every\n")
	b.WriteString("`CGO_ENABLED=0` target. Licences are read from the Go module cache; the\n")
	b.WriteString("release job runs `go mod download` and then `graphlume licenses --gate`,\n")
	b.WriteString("which fails on an unknown licence or one outside the allowlist.\n\n")
	row := func(m moduleInfo) {
		direct := "yes"
		if m.Indirect {
			direct = "no"
		}
		lic := m.License
		if lic == "" {
			lic = "unknown"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s |\n", m.Path, m.Version, direct, lic, targetsCell(m))
	}
	b.WriteString("| Module | Version | Direct | Licence | Targets |\n")
	b.WriteString("|---|---|---|---|---|\n")
	var cgoOnly []moduleInfo
	for _, m := range sorted {
		if m.CgoOnly {
			cgoOnly = append(cgoOnly, m)
			continue
		}
		row(m)
	}
	if len(cgoOnly) > 0 {
		b.WriteString("\n## Linked only into the cgo builds\n\n")
		b.WriteString("The `graphlume_<tag>_linux_<arch>_cgo.tar.gz` archives add these.\n\n")
		b.WriteString("| Module | Version | Direct | Licence | Targets |\n")
		b.WriteString("|---|---|---|---|---|\n")
		for _, m := range cgoOnly {
			row(m)
		}
	}
	if offers := mplSourceOffers(sorted); len(offers) > 0 {
		b.WriteString("\n## Source offers (MPL-2.0)\n\n")
		b.WriteString("MPL-2.0 §3.2: the source of each module below is available at the Go\n")
		b.WriteString("module proxy, at the exact version linked.\n\n")
		b.WriteString(strings.Join(offers, "\n") + "\n")
	}
	b.WriteString(grammarsSection())
	b.WriteString(modelWeightsSection())
	return b.String()
}

// grammarsSection names the tree-sitter grammars a release binary links. They
// are not Go modules: gotreesitter, one MIT module, carries the tables of some
// two hundred grammars, each from its own repository under its own licence, so
// the module's row above says nothing about them. Written from
// internal/grammarset, which is also what the build tags are made from, so the
// list here is the list compiled in. Bullets, not table rows: --check compares
// module rows only.
func grammarsSection() string {
	shipped := grammarset.Shipped()
	byLicence := map[string][]string{}
	for _, g := range shipped {
		byLicence[g.Licence] = append(byLicence[g.Licence], "`"+g.Name+"`")
	}
	licences := make([]string, 0, len(byLicence))
	for l := range byLicence {
		licences = append(licences, l)
	}
	// The licence most grammars carry first; a tie by name.
	sort.Slice(licences, func(i, j int) bool {
		if len(byLicence[licences[i]]) != len(byLicence[licences[j]]) {
			return len(byLicence[licences[i]]) > len(byLicence[licences[j]])
		}
		return licences[i] < licences[j]
	})
	var left []string
	for _, name := range grammarset.Excluded() {
		licence, _ := grammarset.ExcludedLicence(name)
		left = append(left, fmt.Sprintf("`%s` (%s)", name, licence))
	}

	var b strings.Builder
	b.WriteString("\n## Tree-sitter grammars\n\n")
	fmt.Fprintf(&b, "`github.com/odvcencio/gotreesitter` (MIT, above) carries the parse tables of %d\n", len(shipped)+len(left))
	b.WriteString("tree-sitter grammars, each from its own repository under its own licence.\n")
	fmt.Fprintf(&b, "Release binaries link the %d listed here and no other: every build passes the\n", len(shipped))
	b.WriteString("tags `scripts/grammar-tags.sh` prints, and the release runs\n")
	b.WriteString("`scripts/release/checkgrammars` on each binary. The licences are the ones\n")
	b.WriteString("gotreesitter records in its `licenses/grammars.json`; its `THIRD_PARTY_NOTICES`\n")
	b.WriteString("holds each grammar's copyright notice and licence text.\n\n")
	for _, l := range licences {
		fmt.Fprintf(&b, "- %s (%d): %s\n", l, len(byLicence[l]), strings.Join(byLicence[l], ", "))
	}
	b.WriteString("\nNot included, because their repositories are under a copyleft licence: ")
	b.WriteString(strings.Join(left, ", "))
	b.WriteString(".\nNeither the table nor the scanner of any of them is compiled into a release\n")
	b.WriteString("binary, and GraphLume does not read those languages. A build made without the\n")
	b.WriteString("tags above (a bare `go build`, `go install`) still embeds every table\n")
	b.WriteString("gotreesitter carries, these among them, though GraphLume never loads them;\n")
	b.WriteString("such a binary is a development build, not one to redistribute.\n")
	return b.String()
}

// modelWeightsSection names the model weights release binaries carry for
// semantic search (and that a build without them downloads when the user
// opts in). They are not Go modules, so they have no row above; but they are
// third-party material under their own licence, generated here from the same
// pins the binary verifies against, with the licence text in full because
// the weights travel inside the binary. Bullets, not table rows: --check
// compares module rows only.
func modelWeightsSection() string {
	var b strings.Builder
	b.WriteString("\n## Model weights\n\n")
	b.WriteString("Release binaries carry this converted model (compiled in with `-tags\n")
	b.WriteString("embedmodel`), so semantic search downloads nothing. A build without it\n")
	b.WriteString("(`go install`, a source build) downloads the same file after the user opts in\n")
	b.WriteString("and writes the licence beside it (`<asset>.LICENSE`). Either way the bytes are\n")
	b.WriteString("checked against the SHA-256 below.\n\n")
	for _, p := range semantic.Pins() {
		fmt.Fprintf(&b, "- `%s`: converted by GraphLume from [%s](%s) at commit `%s` (%s license). License: %s. Attribution: the model card credits %s. Asset `%s`, %d bytes, SHA-256 `%s`.\n",
			p.ModelID, p.UpstreamRepo, p.UpstreamURL(), p.UpstreamCommit, p.License, p.Declaration, p.Attribution, p.AssetName, p.Size, p.SHA256)
		fmt.Fprintf(&b, "\n```text\n%s```\n", p.LicenseText)
	}
	return b.String()
}

// detectModuleLicenses fills in each module's licence from the local module
// cache. Nothing is downloaded and no toolchain is run for it.
func detectModuleLicenses(ctx context.Context, root string, mods []moduleInfo) {
	in := make([]licenses.Dependency, len(mods))
	for i, m := range mods {
		in[i] = licenses.Dependency{Name: m.Path, Version: m.Version, Ecosystem: "go", Manifest: "go.mod"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rs, _ := licenses.Resolve(ctx, licenses.EnvFromOS(root), in)
	for i := range mods {
		if rs[i].Source != licenses.SourceUnknown {
			mods[i].License = rs[i].License
		}
	}
	applyInTreeForkLicences(mods)
}

// inventoryRows reduces an inventory to its module, version, direct and
// targets columns. The licence column depends on what the local module cache
// holds, which differs between a laptop and CI, so --check never compares it.
func inventoryRows(doc string) []string {
	var rows []string
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 5 {
			continue
		}
		r := strings.TrimSpace(cells[1]) + "|" + strings.TrimSpace(cells[2]) + "|" + strings.TrimSpace(cells[3])
		if len(cells) >= 7 {
			if tg := strings.TrimSpace(cells[5]); tg != "" {
				r += "|" + tg
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// graphLumeModule is the module path of GraphLume's own source tree.
const graphLumeModule = "github.com/sutrakam/graphlume"

// isGraphLumeSourceTree reports whether root is a checkout of GraphLume
// itself: its go.mod names graphLumeModule and it has cmd/graphlume, the
// package the third-party inventory is computed for.
func isGraphLumeSourceTree(root string) bool {
	b, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // G304, G703: a fixed name under the project root
	if err != nil {
		return false
	}
	module := ""
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			module = strings.Trim(f[1], `"`)
			break
		}
	}
	if module != graphLumeModule {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, "cmd", "graphlume")) //nolint:gosec // G703: a fixed name under the project root
	return err == nil && fi.IsDir()
}

func newLicensesCmd(g *Global) *cobra.Command {
	var check, gate, notice bool
	var policy string
	var binaries []string
	cmd := &cobra.Command{
		Use:   "licenses",
		Short: "Report dependency licences (--json), or regenerate GraphLume's third-party inventory",
		Long: `For any project, --json prints the licence of every declared dependency (see
below). Without --json the command is for building GraphLume itself and runs
only in the GraphLume source tree.

Writes THIRD_PARTY.md: every module the release binaries link (computed with
'go list -deps' for each release target, which is what 'go version -m' prints
for the built binary), with the licence of each as found in the local Go
module cache.

With --check, verifies the committed file lists what the release targets link and
exits non-zero if it does not. That is the form CI runs. The licence column is
not compared: it depends on what this machine's module cache holds.

With --gate --policy <file>, in any project, checks every declared dependency
against a policy (conventionally .graphlume/licenses.yml): allow, deny and
review lists of SPDX ids, and exceptions that each need a package and a reason.
It exits non-zero when a licence is denied or needs review (an unknown licence
always does). With --notice, writes THIRD_PARTY_NOTICES.md for the project.

With --json, writes nothing and runs no toolchain: it prints the licence of
every dependency the index declares (go.mod, package.json, requirements.txt,
pyproject.toml, Cargo.toml, pom.xml, build.gradle) as JSON.

LICENCES ARE READ ONLY FROM FILES ALREADY ON THIS MACHINE. In order of trust:
the dependency's own metadata (an installed node_modules package.json, a
package-lock.json licence field, a project virtualenv's METADATA, a crate's
Cargo.toml in the Cargo registry cache, a POM in the Maven or Gradle cache),
then licence files (Go module cache, vendor/, node_modules), identified by a
built-in classifier and graded exact, high, medium or low. Nothing is
downloaded and no package manager is run. A licence not found locally is
"unknown", with the reason.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := g.Config().RepoRoot
			if policy != "" && !gate {
				return fmt.Errorf("%w: --policy needs --gate", errInvalidArgument)
			}
			if notice && (gate || check) {
				return fmt.Errorf("%w: --notice cannot be combined with --gate or --check", errInvalidArgument)
			}
			if gate && policy != "" {
				// The policy gate reads the project's declared dependencies
				// and prints text: a binary check, JSON and --check belong to
				// GraphLume's own inventory gate, and are refused rather than
				// silently skipped.
				switch {
				case len(binaries) > 0:
					return fmt.Errorf("%w: --binary cannot be combined with --policy; it checks GraphLume's own inventory", errInvalidArgument)
				case g.JSON:
					return fmt.Errorf("%w: --json cannot be combined with --gate --policy; the policy gate prints text", errInvalidArgument)
				case check:
					return fmt.Errorf("%w: --check cannot be combined with --policy; --gate --policy already only checks", errInvalidArgument)
				}
				return licenseGate(cmd, g, policy)
			}
			if notice {
				if g.JSON {
					return exitUsage(fmt.Errorf("%w: --json cannot be combined with --notice, which writes %s and prints text",
						errInvalidArgument, "THIRD_PARTY_NOTICES.md"))
				}
				return licenseNotice(cmd, g)
			}
			if g.JSON && !check {
				return licenseReport(cmd, g)
			}
			if !isGraphLumeSourceTree(root) {
				// The inventory is GraphLume's own: the modules
				// ./cmd/graphlume links. In any other project go list's
				// error ("stat .../cmd/graphlume: directory not found") was
				// all the user saw.
				return fmt.Errorf("%w: graphlume licenses without --json builds GraphLume's own %s and runs only in the GraphLume source tree, "+
					"which %s is not; for the licences of this project's dependencies in any ecosystem, run: graphlume licenses --json",
					errInvalidArgument, thirdPartyFile, root)
			}
			mods, err := listShippedModules(root)
			if err != nil {
				return err
			}
			path := filepath.Join(root, thirdPartyFile)
			if gate {
				detectModuleLicenses(cmd.Context(), root, mods)
				have, err := os.ReadFile(path) // #nosec G304 -- path is repo-root relative and constant
				if err != nil {
					return fmt.Errorf("read %s: %w", thirdPartyFile, err)
				}
				var problems []string
				if !slices.Equal(inventoryRows(string(have)), inventoryRows(renderThirdParty(mods))) {
					problems = append(problems, thirdPartyFile+" is stale; run: graphlume licenses")
				}
				problems = append(problems, gateProblems(mods)...)
				problems = append(problems, gateProblems(npmGateModules())...)
				drift, err := binaryDrift(binaries, mods)
				if err != nil {
					return err
				}
				problems = append(problems, drift...)
				if len(problems) > 0 {
					return fmt.Errorf("licence gate failed:\n  %s", strings.Join(problems, "\n  "))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s%s passes the licence gate (%d modules, %d binaries checked, %d MPL-2.0 source offers)\n",
					donePrefix(cmd.OutOrStdout()), thirdPartyFile, len(mods), len(binaries), len(mplSourceOffers(mods)))
				return nil
			}

			if check {
				want := renderThirdParty(mods)
				have, err := os.ReadFile(path) // #nosec G304 -- path is repo-root relative and constant
				if err != nil {
					return fmt.Errorf("read %s: %w", thirdPartyFile, err)
				}
				if !slices.Equal(inventoryRows(string(have)), inventoryRows(want)) {
					return softenGate(cmd, exitVerdict(fmt.Errorf("%s is stale; run: graphlume licenses", thirdPartyFile)))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s%s is current (%d modules)\n", donePrefix(cmd.OutOrStdout()), thirdPartyFile, len(mods))
				return nil
			}

			stop := func() {}
			if errOut := cmd.ErrOrStderr(); !g.Quiet && colorSupported(errOut) {
				stop = whileRunning(NewUI(errOut), "Reading module licences")
			}
			detectModuleLicenses(cmd.Context(), root, mods)
			stop()
			want := renderThirdParty(mods)
			if err := writeFileAtomic(path, []byte(want)); err != nil {
				return fmt.Errorf("write %s: %w", thirdPartyFile, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%swrote %s (%d modules)\n", donePrefix(cmd.OutOrStdout()), thirdPartyFile, len(mods))
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "verify the committed file is current instead of writing it")
	addFailOnCheck(cmd, "check", "drift")
	cmd.Flags().BoolVar(&gate, "gate", false, "fail on an unknown licence or one outside the allowlist (run 'go mod download' first); implies --check; with --policy, gate any project against its policy file")
	cmd.Flags().StringVar(&policy, "policy", "", "with --gate: check this project's dependencies against a licence policy file (allow, deny, review, exceptions), for any project")
	cmd.Flags().BoolVar(&notice, "notice", false, "write THIRD_PARTY_NOTICES.md: this project's declared dependencies and the licence found for each")
	cmd.Flags().StringArrayVar(&binaries, "binary", nil, "with --gate: also check this built binary's linked modules against the file (repeatable)")
	return cmd
}
