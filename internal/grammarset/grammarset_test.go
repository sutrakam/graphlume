package grammarset

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// copyleft is written out here, and not read from the package, so that taking
// a name off the package's list fails this file.
var copyleft = []string{"caddy", "disassembly", "jq", "nim"}

// TestCopyleftGrammarsAreNotOffered: in every build, tagged or not, GraphLume
// neither lists, detects nor loads caddy, disassembly, jq (GPL-3.0) or nim
// (MPL-2.0).
func TestCopyleftGrammarsAreNotOffered(t *testing.T) {
	if got := Excluded(); strings.Join(got, ",") != strings.Join(copyleft, ",") {
		t.Fatalf("Excluded() = %v, want %v", got, copyleft)
	}
	for _, entry := range AllLanguages() {
		if _, bad := ExcludedLicence(entry.Name); bad {
			t.Errorf("AllLanguages() offers %q", entry.Name)
		}
	}
	for _, name := range copyleft {
		if e := DetectLanguageByName(name); e != nil {
			t.Errorf("DetectLanguageByName(%q) = %q, want nothing", name, e.Name)
		}
		if b := BlobByName(name); len(b) != 0 {
			t.Errorf("BlobByName(%q) returned %d bytes, want none", name, len(b))
		}
	}
	for _, file := range []string{
		"Caddyfile", "site.caddyfile", "a.caddy",
		"dump.dis", "core.dump", "a.disassembly",
		"filter.jq",
		"app.nim", "config.nims", "pkg.nimble", "nim.cfg",
	} {
		if e := DetectLanguage(file); e != nil {
			if _, bad := ExcludedLicence(e.Name); bad {
				t.Errorf("DetectLanguage(%q) = %q", file, e.Name)
			}
		}
	}
	for _, line := range []string{"#!/usr/bin/jq -f", "#!/usr/bin/env jq", "#!/usr/bin/env nim", "#!/usr/bin/env -S nim e"} {
		if e := DetectLanguageByShebang(line); e != nil {
			if _, bad := ExcludedLicence(e.Name); bad {
				t.Errorf("DetectLanguageByShebang(%q) = %q", line, e.Name)
			}
		}
	}
}

// TestGrammarsFileIsTheOfferedSet: grammars.tsv, which the build tags are
// made from, names exactly the grammars GraphLume offers. In a build without
// the tags this compares it with everything gotreesitter carries less the four,
// so a grammar gotreesitter adds fails here until its licence has been read and
// it is listed (or excluded). In a tagged build it shows every listed grammar
// was compiled in and registered.
func TestGrammarsFileIsTheOfferedSet(t *testing.T) {
	var shipped []string
	for _, g := range Shipped() {
		if _, bad := ExcludedLicence(g.Name); bad {
			t.Errorf("grammars.tsv lists %q, which must not ship", g.Name)
		}
		shipped = append(shipped, g.Name)
	}
	var offered []string
	for _, entry := range AllLanguages() {
		offered = append(offered, entry.Name)
	}
	sort.Strings(offered)
	if strings.Join(shipped, "\n") != strings.Join(offered, "\n") {
		t.Errorf("grammars.tsv and the offered languages differ\nonly in grammars.tsv: %v\nonly offered: %v\n"+
			"a grammar that is new in gotreesitter needs its licence read (licenses/grammars.json in that module) before it is listed",
			minus(shipped, offered), minus(offered, shipped))
	}
}

// permissive are the licences a shipped grammar may carry. None asks anything
// of the program that contains the grammar beyond keeping its notice.
var permissive = map[string]bool{
	"MIT": true, "Apache-2.0": true, "ISC": true, "CC0-1.0": true, "Unlicense": true, "WTFPL": true,
	"BSD-2-Clause": true, "BSD-3-Clause": true, "0BSD": true,
	"Apache-2.0 OR MIT": true, "Apache-2.0 WITH LLVM-exception": true,
}

// TestShippedGrammarsArePermissive: every grammar in grammars.tsv states a
// licence, and it is a permissive one.
func TestShippedGrammarsArePermissive(t *testing.T) {
	shipped := Shipped()
	if len(shipped) == 0 {
		t.Fatal("grammars.tsv lists no grammar")
	}
	for _, g := range shipped {
		if !permissive[g.Licence] {
			t.Errorf("%s: licence %q is not one GraphLume ships a grammar under", g.Name, g.Licence)
		}
		if !strings.HasPrefix(g.Repository, "https://") {
			t.Errorf("%s: no repository (%q)", g.Name, g.Repository)
		}
	}
}

// TestGrammarLicencesAreGotreesitters: the licence and repository grammars.tsv
// records for each grammar are those of gotreesitter's own audit
// (licenses/grammars.json) at the version go.mod pins, that audit calls no
// shipped grammar copyleft, and every grammar it does call copyleft is
// excluded here. A gotreesitter upgrade that changes a grammar's licence, or
// brings a new copyleft grammar, fails here.
func TestGrammarLicencesAreGotreesitters(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/odvcencio/gotreesitter").Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		t.Skipf("the gotreesitter module directory is not available: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "licenses", "grammars.json"))
	if err != nil {
		t.Fatalf("gotreesitter's licence audit: %v", err)
	}
	var audit struct {
		Entries []struct {
			Name     string `json:"name"`
			Repo     string `json:"repo"`
			SPDX     string `json:"spdx"`
			Copyleft bool   `json:"copyleft"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit.Entries) == 0 {
		t.Fatal("gotreesitter's licence audit has no entries")
	}
	shipped := map[string]Grammar{}
	for _, g := range Shipped() {
		shipped[g.Name] = g
	}
	seen := map[string]bool{}
	for _, e := range audit.Entries {
		seen[e.Name] = true
		g, ships := shipped[e.Name]
		licence, left := ExcludedLicence(e.Name)
		switch {
		case e.Copyleft && (ships || !left):
			t.Errorf("%s: gotreesitter records it as copyleft (%s); it must be excluded and not listed", e.Name, e.SPDX)
		case left && licence != e.SPDX:
			t.Errorf("%s: excluded as %s, gotreesitter records %s", e.Name, licence, e.SPDX)
		case ships && (g.Licence != e.SPDX || g.Repository != e.Repo):
			t.Errorf("%s: grammars.tsv has %s %s, gotreesitter records %s %s", e.Name, g.Licence, g.Repository, e.SPDX, e.Repo)
		case !ships && !left:
			t.Errorf("%s (%s): in gotreesitter's audit, neither listed in grammars.tsv nor excluded", e.Name, e.SPDX)
		}
	}
	for name := range shipped {
		if !seen[name] {
			t.Errorf("%s: listed in grammars.tsv, absent from gotreesitter's licence audit", name)
		}
	}
}

// TestReleaseBuildLinksNoCopyleftGrammar: under the tags scripts/grammar-tags.sh
// prints, gotreesitter itself has none of the four: not registered, and with no
// table to load. It is skipped in a build without the tags, where gotreesitter
// embeds every table; GRAPHLUME_REQUIRE_RELEASE_GRAMMARS=1 (CI and the release
// set it) makes that a failure, so a build path that lost the tags is caught.
func TestReleaseBuildLinksNoCopyleftGrammar(t *testing.T) {
	if !Linked {
		const msg = "built without the grammar tags: run with -tags \"$(scripts/grammar-tags.sh)\""
		if os.Getenv("GRAPHLUME_REQUIRE_RELEASE_GRAMMARS") != "" {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	for _, entry := range grammars.AllLanguages() {
		if _, bad := ExcludedLicence(entry.Name); bad {
			t.Errorf("gotreesitter registers %q in this build", entry.Name)
		}
	}
	loaders := map[string]func(){
		"caddy":       func() { use(t, "caddy", grammars.CaddyLanguage()) },
		"disassembly": func() { use(t, "disassembly", grammars.DisassemblyLanguage()) },
		"jq":          func() { use(t, "jq", grammars.JqLanguage()) },
		"nim":         func() { use(t, "nim", grammars.NimLanguage()) },
	}
	for _, name := range copyleft {
		if e := grammars.DetectLanguageByName(name); e != nil {
			t.Errorf("gotreesitter resolves %q in this build", name)
		}
		if b := grammars.BlobByName(name); len(b) != 0 {
			t.Errorf("gotreesitter holds a %d-byte table for %q in this build", len(b), name)
		}
		// The loader that bypasses the registry finds no table either: it
		// returns nothing or panics, and must not return a grammar.
		func() {
			defer func() { _ = recover() }()
			loaders[name]()
		}()
	}
}

func use(t *testing.T, name string, lang *ts.Language) {
	t.Helper()
	if lang != nil {
		t.Errorf("gotreesitter loaded the %s grammar in this build", name)
	}
}

// grammarCall matches a direct question to gotreesitter about which languages
// exist. Only this package may ask one; everything else goes through it, so
// the four cannot come back by a new call site.
var grammarCall = regexp.MustCompile(`\bgrammars\.(AllLanguages|DetectLanguage|DetectLanguageByName|DetectLanguageByShebang|BlobByName|ParseFile\w*|WalkAndParse)\(`)

func TestOnlyThisPackageAsksGotreesitterForLanguages(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal", "pkg", "scripts", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "node_modules" || filepath.Base(path) == "grammarset" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if m := grammarCall.Find(src); m != nil {
				t.Errorf("%s calls %s directly; use internal/grammarset", filepath.ToSlash(path), strings.TrimSuffix(string(m), "("))
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func minus(a, b []string) []string {
	in := map[string]bool{}
	for _, s := range b {
		in[s] = true
	}
	var out []string
	for _, s := range a {
		if !in[s] {
			out = append(out, s)
		}
	}
	return out
}
