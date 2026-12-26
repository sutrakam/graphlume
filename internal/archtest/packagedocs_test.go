package archtest

import (
	"flag"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// Rule 17: every package has a package comment, and docs/development/
// package-map.md is built from those comments.
//
// A newcomer to a module of this size finds their way by the one sentence
// each package says about itself. The rule fails a non-test package none of
// whose files carries a comment, directly above the package clause, that
// begins "Package <name>" ("Command <name>" for a main package, or the
// directory's name for a tool under scripts/). Fixtures, test-only
// directories and testdata are not packages of the product and are skipped.
//
// The map is generated from the same comments. Run
//
//	go test ./internal/archtest/ -run TestPackageMapIsCurrent -update-package-map
//
// to rewrite it after adding a package or changing the first sentence of a
// package comment.

var updatePackageMap = flag.Bool("update-package-map", false, "rewrite docs/development/package-map.md")

// packageMapFile is the generated map, relative to the module root.
const packageMapFile = "docs/development/package-map.md"

// productPackage reports whether p is code the product ships or a tool of the
// maintainers: it has non-test files and is not a fixture, an eval or a test
// directory.
func productPackage(p *packages.Package) bool {
	if len(p.GoFiles) == 0 {
		return false
	}
	rel := strings.TrimPrefix(p.PkgPath, modulePath+"/")
	for _, skip := range []string{"fixtures/", "tests/", "evals/", "testdata/"} {
		if strings.HasPrefix(rel, skip) || strings.Contains(rel, "/"+skip) {
			return false
		}
	}
	return true
}

// packageDoc returns the package comment of p, "" if it has none.
func packageDoc(p *packages.Package) (string, *ast.File) {
	var first *ast.File
	for _, f := range p.Syntax {
		if first == nil {
			first = f
		}
		if f.Doc != nil {
			return f.Doc.Text(), f
		}
	}
	return "", first
}

func packageDocRule(pkgs []*packages.Package) []finding {
	var out []finding
	for _, p := range pkgs {
		if !productPackage(p) {
			continue
		}
		doc, file := packageDoc(p)
		if file == nil {
			continue
		}
		rel := strings.TrimPrefix(p.PkgPath, modulePath+"/")
		var msg string
		switch {
		case doc == "":
			msg = "package " + p.Name + " has no package comment directly above its package clause; add a doc.go that says what it owns"
		case !docNamesPackage(doc, p.Name, rel):
			msg = "the package comment of " + rel + " should begin \"Package " + p.Name + "\" (\"Command " + p.Name + "\" for a main package)"
		default:
			continue
		}
		out = append(out, finding{
			pos: p.Fset.Position(file.Package),
			key: rel,
			msg: msg,
		})
	}
	return out
}

func docNamesPackage(doc, name, rel string) bool {
	if strings.HasPrefix(doc, "Package "+name+" ") {
		return true
	}
	if name != "main" {
		return false
	}
	return strings.HasPrefix(doc, "Command ") || strings.HasPrefix(doc, filepath.Base(rel)+" ")
}

func TestEveryPackageHasADocComment(t *testing.T) {
	allowList{}.check(t, packageDocRule(loadModule(t)))
}

func TestPackageDocRuleCatchesPlantedPackages(t *testing.T) {
	for _, dir := range []string{"pkgdocmissing", "pkgdocwrong"} {
		pkgs := loadFixture(t, dir)
		for _, p := range pkgs {
			p.PkgPath = modulePath + "/internal/" + dir // the fixture stands in for a product package
		}
		wantFindings(t, pkgs, packageDocRule(pkgs))
	}
}

func TestPackageDocRuleAcceptsADocumentedPackage(t *testing.T) {
	pkgs := loadFixture(t, "pkgdocok")
	for _, p := range pkgs {
		p.PkgPath = modulePath + "/internal/pkgdocok"
	}
	if got := packageDocRule(pkgs); len(got) != 0 {
		t.Fatalf("a package with a proper comment was reported: %v", got)
	}
}

// layer is one group of the package map. A package belongs to the first layer
// with a matching entry: an entry matches that import path (relative to the
// module) and everything below it.
type layer struct {
	title   string
	summary string
	paths   []string
}

var packageLayers = []layer{
	{"Entry points", "The binary and the command tree wired over everything below.",
		[]string{"cmd", "internal/cli"}},
	{"Domain core", "Language-independent entities. Imports nothing of the product.",
		[]string{"pkg/model"}},
	{"Acquire and detect", "What is in the repository and which language each file is.",
		[]string{"internal/acquire", "internal/workspace", "internal/langdetect", "internal/grammarset", "internal/notebook",
			"internal/sourcemap", "internal/codeowners", "internal/extractver", "internal/discover"}},
	{"Parse and resolve", "Source text to symbols, and references to the definitions they mean.",
		[]string{"internal/parse", "internal/parsecache", "internal/pipeline", "internal/resolve",
			"internal/indexer", "internal/enrich", "internal/lsp", "internal/proofcache",
			"internal/proofsource", "internal/calibration", "internal/pattern", "internal/declared",
			"internal/symarena", "internal/hashcache", "internal/stacktrace"}},
	{"Analysis", "Facts read from parsed code: APIs, tables, configuration, dependencies, architecture.",
		[]string{"internal/analyze", "internal/arch", "internal/taint", "internal/observed",
			"internal/trace", "internal/deps", "internal/diffguard"}},
	{"Storage and graph", "The index database, its writer, and the in-memory views and searches over it.",
		[]string{"internal/store", "internal/registry", "internal/graph", "internal/snapshot",
			"internal/sharedstore", "internal/multirepo", "internal/revision", "internal/snapcompare",
			"internal/diffgraph", "internal/search", "internal/semantic", "internal/indexhealth",
			"internal/dx", "internal/answercache"}},
	{"Capabilities", "The questions an agent asks of an index, and the shaping of what comes back.",
		[]string{"internal/capability", "internal/compat", "internal/compile", "internal/context",
			"internal/verify", "internal/edit", "internal/estate", "internal/diffmini", "internal/prune",
			"internal/slice", "internal/compress", "internal/repeats", "internal/tee", "internal/sandbox", "internal/policy", "internal/docs"}},
	{"Servers and outputs", "The ways an index is served or written out: MCP, HTTP, the portal, reports.",
		[]string{"internal/mcp", "internal/restapi", "internal/portal", "internal/uihub", "internal/pagekey", "internal/studio", // publish: private path
			"internal/httpx", "internal/githubapp", "internal/sync", "internal/codehost", "internal/report",
			"internal/export", "internal/ratelimit"}},
	{"Agent integration", "Hooks, instruction files and settings of the coding agents GraphLume works with.",
		[]string{"internal/hookindex", "internal/hookledger", "internal/hookrouter", "internal/claudeconfig",
			"internal/instrfile", "internal/cacheobs", "internal/autorun", "packaging"}},
	{"Process and platform support", "Locks, scheduling, processes, files, the network and the environment.",
		[]string{"internal/governor", "internal/sched", "internal/power", "internal/proc", "internal/procreg",
			"internal/janitor", "internal/watch", "internal/phasetrace", "internal/observe", "internal/lease",
			"internal/lockfile", "internal/ticket", "internal/config", "internal/engine", "internal/errs",
			"internal/download", "internal/childenv", "internal/gitexec", "internal/safefile",
			"internal/archive", "internal/untrusted", "internal/security", "internal/csvcell",
			"internal/globmatch", "internal/relazy", "internal/sqltext", "internal/jsonschema", "internal/auditfile",
			"internal/testhome", "internal/binname"}},
	{"Measurement and quality gates", "Benchmarks, baselines and the checks that hold the code to its rules.",
		[]string{"internal/archtest", "internal/doccheck", "internal/bench", "internal/baseline"}},
	{"Maintainer tools", "Programs the maintainers run; not part of the binary.",
		[]string{"scripts", "internal/manpages"}},
}

func pathUnder(rel, prefix string) bool {
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

// layerOf returns the index of the layer rel belongs to, -1 if none. The most
// specific entry (the longest path) wins, so a subtree can leave its parent's
// layer.
func layerOf(rel string) int {
	best, bestLen := -1, -1
	for i, l := range packageLayers {
		for _, path := range l.paths {
			if pathUnder(rel, path) && len(path) > bestLen {
				best, bestLen = i, len(path)
			}
		}
	}
	return best
}

// firstSentence is the first sentence of a package comment on one line.
func firstSentence(doc string) string {
	s := strings.Join(strings.Fields(doc), " ")
	for i := 0; i < len(s); i++ {
		if s[i] == '.' && (i+1 == len(s) || s[i+1] == ' ') {
			return s[:i+1]
		}
	}
	return s
}

// buildPackageMap renders the map and lists the packages no layer claims.
func buildPackageMap(pkgs []*packages.Package) (string, []string) {
	byLayer := make([][]string, len(packageLayers))
	var unplaced []string
	for _, p := range pkgs {
		if !productPackage(p) {
			continue
		}
		rel := strings.TrimPrefix(p.PkgPath, modulePath+"/")
		doc, _ := packageDoc(p)
		i := layerOf(rel)
		if i < 0 {
			unplaced = append(unplaced, rel)
			continue
		}
		row := fmt.Sprintf("| `%s` | %s |", rel, strings.ReplaceAll(firstSentence(doc), "|", "\\|"))
		byLayer[i] = append(byLayer[i], row)
	}
	var b strings.Builder
	b.WriteString("# Package map\n\n")
	b.WriteString("<!-- Generated by internal/archtest (TestPackageMapIsCurrent). Do not edit by hand:\n")
	b.WriteString("     go test ./internal/archtest/ -run TestPackageMapIsCurrent -update-package-map -->\n\n")
	b.WriteString("Every package of the module, grouped by the layer it sits in, with the first sentence of its package comment. ")
	b.WriteString("The import rules that are checked are in `tests/architecture` and `internal/archtest`. ")
	b.WriteString("To add a package, give it a package comment (`doc.go`) and name it in `packageLayers` in `internal/archtest/packagedocs_test.go`.\n")
	for i, l := range packageLayers {
		if len(byLayer[i]) == 0 {
			continue
		}
		sort.Strings(byLayer[i])
		fmt.Fprintf(&b, "\n## %s\n\n%s\n\n| Package | What it owns |\n| --- | --- |\n", l.title, l.summary)
		b.WriteString(strings.Join(byLayer[i], "\n"))
		b.WriteString("\n")
	}
	sort.Strings(unplaced)
	return b.String(), unplaced
}

func TestPackageMapIsCurrent(t *testing.T) {
	got, unplaced := buildPackageMap(loadModule(t))
	if len(unplaced) > 0 {
		t.Fatalf("packages in no layer of packageLayers (add each to the layer it belongs to): %v", unplaced)
	}
	file := filepath.Join(moduleRoot, filepath.FromSlash(packageMapFile))
	if *updatePackageMap {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%s is missing: run the test with -update-package-map: %v", packageMapFile, err)
	}
	if string(want) != got {
		t.Errorf("%s is out of date with the package comments; run: go test ./internal/archtest/ -run TestPackageMapIsCurrent -update-package-map", packageMapFile)
	}
}

// privateLayerPaths are layer entries that the public export leaves out of
// the public tree. Where the directory is absent the entry is not stale.
var privateLayerPaths = map[string]bool{"internal/studio": true} // publish: private path

func TestEveryLayerEntryNamesAPackage(t *testing.T) {
	pkgs := loadModule(t)
	for _, l := range packageLayers {
		for _, path := range l.paths {
			if privateLayerPaths[path] {
				if _, err := os.Stat(filepath.Join(moduleRoot, filepath.FromSlash(path))); err != nil {
					continue
				}
			}
			found := false
			for _, p := range pkgs {
				if productPackage(p) && pathUnder(strings.TrimPrefix(p.PkgPath, modulePath+"/"), path) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("layer %q names %q, which holds no package; remove it", l.title, path)
			}
		}
	}
}
