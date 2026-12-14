package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/doccheck"
)

// The public text (README, llms.txt, docs/growth/messaging.md and the package
// manifests) states facts the code decides: how many languages sit in each
// tier, how many agents `install` configures, the version, and the product's
// descriptions. These tests derive each fact from the code or a command and
// compare every copy with it, so a count typed by hand cannot drift: README
// once said 12/35/68/91 tiers after the binary moved to 13/37/66/90, and
// llms.txt said 49 tools after the full profile reached 55.

// publicFactDocs are the pages that restate the counts.
var publicFactDocs = []string{"README.md", "llms.txt", "docs/growth/messaging.md"}

// optionalRepoFile reads a file the public export may leave out
// (the publish exclude list); ok is false when it is absent.
func optionalRepoFile(t *testing.T, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// flatText joins a document's lines, so a figure wrapped across lines still
// matches.
func flatText(s string) string { return strings.Join(strings.Fields(s), " ") }

// messagingStrings parses the Strings table of docs/growth/messaging.md:
// rows "| `key` | where it goes | text |".
func messagingStrings(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	row := regexp.MustCompile("^\\| `([a-z0-9-]+)` \\| [^|]* \\| (.+) \\|$")
	for _, l := range strings.Split(repoFile(t, "docs/growth/messaging.md"), "\n") {
		if m := row.FindStringSubmatch(l); m != nil {
			out[m[1]] = m[2]
		}
	}
	for _, k := range []string{"name", "tagline", "category", "one-line", "short", "long", "action", "claude-plugin", "vscode", "jetbrains", "citation", "site-title", "site-description"} {
		if out[k] == "" {
			t.Fatalf("docs/growth/messaging.md has no %q string", k)
		}
	}
	return out
}

// messagingKeywords is the comma-separated list in messaging.md's Keywords
// section.
func messagingKeywords(t *testing.T) []string {
	t.Helper()
	m := regexp.MustCompile("(?s)### Keywords.*?```text\n(.+?)\n```").FindStringSubmatch(repoFile(t, "docs/growth/messaging.md"))
	if m == nil {
		t.Fatal("docs/growth/messaging.md has no keyword list")
	}
	var kw []string
	for _, k := range strings.Split(m[1], ",") {
		kw = append(kw, strings.TrimSpace(k))
	}
	return kw
}

// langDisplay maps the names public text uses to the grammar names
// `languages --json` prints.
var langDisplay = map[string]string{
	"C#": "c_sharp", "C++": "cpp", "C": "c", "Go": "go", "Java": "java", "JavaScript": "javascript",
	"Kotlin": "kotlin", "PHP": "php", "Python": "python", "Ruby": "ruby", "Rust": "rust",
	"Scala": "scala", "TSX": "tsx", "TypeScript": "typescript", "Swift": "swift", "Dart": "dart",
	"Elixir": "elixir", "Lua": "lua", "Bash": "bash", "Zig": "zig", "Haskell": "haskell",
	"Solidity": "solidity", "Vue": "vue", "Svelte": "svelte",
}

func TestPublicFactsLanguageTiers(t *testing.T) {
	parallelTest(t)
	out, err := run(t, t.TempDir(), "--json", "languages")
	if err != nil {
		t.Fatalf("languages: %v\n%s", err, out)
	}
	var rep languageReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	tiers := map[string]int{"typed": len(rep.Typed), "resolved": len(rep.Resolved), "parsed": len(rep.Parsed), "text only": len(rep.TextOnly)}
	sentence := fmt.Sprintf("%d languages in four tiers: %d typed, %d resolved, %d parsed and %d text only",
		rep.Total, tiers["typed"], tiers["resolved"], tiers["parsed"], tiers["text only"])
	for _, rel := range []string{"llms.txt", "docs/growth/messaging.md"} {
		if !strings.Contains(flatText(repoFile(t, rel)), sentence) {
			t.Errorf("%s does not say %q, which `graphlume languages` prints", rel, sentence)
		}
	}
	readme := repoFile(t, "README.md")
	if !strings.Contains(readme, fmt.Sprintf("%d languages in four tiers", rep.Total)) {
		t.Errorf("README.md does not say %d languages in four tiers", rep.Total)
	}
	tierRow := regexp.MustCompile(`(?m)^\| \*\*(Typed|Resolved|Parsed|Text only)\*\* \| (\d+) \|(.*)$`)
	rows := tierRow.FindAllStringSubmatch(readme, -1)
	if len(rows) != 4 {
		t.Fatalf("README.md has %d language tier rows, want 4", len(rows))
	}
	for _, r := range rows {
		if want := tiers[strings.ToLower(r[1])]; fmt.Sprint(want) != r[2] {
			t.Errorf("README.md says %s has %s languages; `graphlume languages` prints %d", r[1], r[2], want)
		}
		if r[1] != "Typed" {
			continue
		}
		// The typed row lists every typed grammar, by the name people write.
		list := r[3][strings.LastIndex(r[3], ":")+1:]
		var named []string
		for _, n := range strings.Split(strings.Trim(list, " |"), ",") {
			n = strings.TrimSpace(n)
			g, ok := langDisplay[n]
			if !ok {
				t.Errorf("README.md typed row names %q, which no grammar is", n)
				continue
			}
			named = append(named, g)
		}
		sort.Strings(named)
		got := append([]string(nil), rep.Typed...)
		sort.Strings(got)
		if strings.Join(named, ",") != strings.Join(got, ",") {
			t.Errorf("README.md typed row lists %v; `graphlume languages` prints %v", named, got)
		}
	}
	// "PHP, Swift and Dart have no compiler indexer": the heuristic-only list.
	var heur []string
	for _, l := range rep.HeuristicOnly {
		for name, g := range langDisplay {
			if g == l {
				heur = append(heur, name)
			}
		}
	}
	sort.Strings(heur)
	for _, rel := range publicFactDocs {
		m := regexp.MustCompile(`([A-Z][A-Za-z#+]*(?:, [A-Z][A-Za-z#+]*)* and [A-Z][A-Za-z#+]*) have no compiler indexer`).FindStringSubmatch(flatText(repoFile(t, rel)))
		if m == nil {
			t.Errorf("%s does not name the languages with no compiler indexer", rel)
			continue
		}
		named := strings.Split(strings.ReplaceAll(m[1], " and ", ", "), ", ")
		sort.Strings(named)
		if strings.Join(named, ",") != strings.Join(heur, ",") {
			t.Errorf("%s says %v have no compiler indexer; `graphlume languages` says %v", rel, named, heur)
		}
	}
}

// agentCounts are the products `install` configures and the products named
// by its manual steps, as `install --list` prints them. Project-scoped
// variants ("Claude Code (this project)") are the same product, and so is a
// name's parenthetical ("VS Code (Copilot)" is VS Code).
func agentCounts() (auto []string, manual []string) {
	seen := map[string]bool{}
	for _, c := range listedClients("/home", "/repo") {
		base := c.Name
		if i := strings.Index(base, " ("); i > 0 {
			base = base[:i]
		}
		if !seen[base] {
			seen[base] = true
			auto = append(auto, base)
		}
	}
	for _, m := range manualClients() {
		name := m.Name
		if i := strings.Index(name, " ("); i > 0 {
			name = name[:i]
		}
		name = strings.TrimSuffix(name, " IDEs")
		manual = append(manual, strings.Split(strings.ReplaceAll(name, " and ", ", "), ", ")...)
	}
	return auto, manual
}

func TestPublicFactsAgents(t *testing.T) {
	parallelTest(t)
	auto, manual := agentCounts()
	countRe := regexp.MustCompile(`(\d+) agents and editors[^.]*?steps for (\d+)`)
	for _, rel := range append(publicFactDocs, "docs/FAQ.md") {
		ms := countRe.FindAllStringSubmatch(flatText(repoFile(t, rel)), -1)
		if len(ms) == 0 && rel != "docs/FAQ.md" {
			t.Errorf("%s does not state how many agents install configures", rel)
		}
		for _, m := range ms {
			if m[1] != fmt.Sprint(len(auto)) || m[2] != fmt.Sprint(len(manual)) {
				t.Errorf("%s says %s agents and %s by hand; install --list has %d and %d", rel, m[1], m[2], len(auto), len(manual))
			}
		}
	}
	// FAQ and README phrase it "registers itself with N agents and editors ...
	// steps for M" too; the regex above already holds them when present.
	for _, rel := range []string{"README.md", "llms.txt"} {
		text := repoFile(t, rel)
		for _, a := range auto {
			if !strings.Contains(text, a) {
				t.Errorf("%s does not name %s, which install configures", rel, a)
			}
		}
	}
	// Every --client name in the README's agent table is one install accepts.
	ids := map[string]bool{}
	for _, c := range listedClients("/home", "/repo") {
		ids[clientShortName(c.Name)] = true
	}
	ids["zed"] = true // Zed is listed on macOS and Linux only; its name is fixed
	// Agent rows have three columns: name, --client, hooks.
	row := regexp.MustCompile("(?m)^\\| ([^|]+) \\| `([a-z0-9][a-z0-9-]*)` \\| [^|]+ \\|$")
	for _, rel := range []string{"README.md", "docs/guides/coding-agents.md"} {
		n := 0
		for _, m := range row.FindAllStringSubmatch(repoFile(t, rel), -1) {
			n++
			if !ids[m[2]] {
				t.Errorf("%s names --client %s for %s; install accepts no such client", rel, m[2], strings.TrimSpace(m[1]))
			}
		}
		if n == 0 {
			t.Errorf("%s has no agent table with --client names", rel)
		}
	}
}

func TestPublicFactsVersions(t *testing.T) {
	parallelTest(t)
	top := regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`).FindStringSubmatch(repoFile(t, "CHANGELOG.md"))
	if top == nil {
		t.Fatal("CHANGELOG.md has no release section")
	}
	if strings.Contains(repoFile(t, "CHANGELOG.md"), "## [Unreleased]") {
		t.Error("CHANGELOG.md has an [Unreleased] section; everything since the last release ships in the top release")
	}
	want := top[1]
	for _, rel := range []string{"server.json", "packaging/mcpb/manifest.json", "packaging/claude-plugin/.claude-plugin/plugin.json",
		"gemini-extension.json", ".cursor-plugin/plugin.json", "editors/vscode/package.json"} {
		var m struct{ Version string }
		if err := json.Unmarshal([]byte(repoFile(t, rel)), &m); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if m.Version != want {
			t.Errorf("%s version %q; CHANGELOG's latest release is %s", rel, m.Version, want)
		}
	}
	if !regexp.MustCompile(`(?m)^  version:\n(?:    .*\n)*?    default: 'v` + regexp.QuoteMeta(want) + `'`).MatchString(repoFile(t, "action.yml")) {
		t.Errorf("action.yml's version input does not default to v%s", want)
	}
}

// CITATION.cff names the release the CHANGELOG's top section records, and
// that section's date. update-manifests.sh stamps both from the tag and
// RELEASE_DATE; the CHANGELOG heading is dated by hand, so the two meet here.
func TestPublicFactsCitationMatchesTheChangelog(t *testing.T) {
	parallelTest(t)
	top := regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\] - (\d{4}-\d{2}-\d{2})$`).FindStringSubmatch(repoFile(t, "CHANGELOG.md"))
	if top == nil {
		t.Fatal("CHANGELOG.md has no dated release section")
	}
	cff := repoFile(t, "CITATION.cff")
	for _, f := range []struct{ key, want string }{{"version", top[1]}, {"date-released", top[2]}} {
		m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(f.key) + `: "?([^"\n]*)"?$`).FindStringSubmatch(cff)
		if m == nil {
			t.Errorf("CITATION.cff has no %s line", f.key)
			continue
		}
		if m[1] != f.want {
			t.Errorf("CITATION.cff %s is %q; CHANGELOG's latest release says %s", f.key, m[1], f.want)
		}
	}
}

func TestPublicFactsDescriptions(t *testing.T) {
	parallelTest(t)
	msg := messagingStrings(t)
	kw := messagingKeywords(t)
	if len(kw) != 20 {
		t.Errorf("messaging.md lists %d keywords; GitHub takes 20 topics", len(kw))
	}
	for _, k := range kw {
		if k == "code-search" {
			t.Error("messaging.md lists code-search; the first design non-goal is that GraphLume is not a code-search engine")
		}
	}
	limits := map[string]int{"one-line": 100, "category": 80, "action": 125, "long": 350, "site-title": 60, "site-description": 160}
	for k, n := range limits {
		if len(msg[k]) > n {
			t.Errorf("messaging.md %s is %d characters; its limit is %d", k, len(msg[k]), n)
		}
	}
	if strings.HasSuffix(msg["category"], ".") {
		t.Error("messaging.md category ends with a full stop; Homebrew refuses one")
	}
	jsonField := func(rel, field string) string {
		var m map[string]any
		if err := json.Unmarshal([]byte(repoFile(t, rel)), &m); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		cur := any(m)
		for _, f := range strings.Split(field, ".") {
			if mm, ok := cur.(map[string]any); ok {
				cur = mm[f]
			} else if arr, ok := cur.([]any); ok && len(arr) > 0 {
				cur = arr[0].(map[string]any)[f]
			}
		}
		s, _ := cur.(string)
		return s
	}
	lineValue := func(rel, re string) string {
		m := regexp.MustCompile(re).FindStringSubmatch(repoFile(t, rel))
		if m == nil {
			t.Errorf("%s has no line matching %s", rel, re)
			return ""
		}
		return strings.Trim(strings.TrimSpace(m[1]), `"'`)
	}
	checks := []struct {
		where, key, got string
	}{
		{"server.json description", "one-line", jsonField("server.json", "description")},
		{"packaging/mcpb/manifest.json description", "short", jsonField("packaging/mcpb/manifest.json", "description")},
		{"packaging/npm/graphlume/package.json description", "short", jsonField("packaging/npm/graphlume/package.json", "description")},
		{"packaging/claude-plugin plugin.json description", "claude-plugin", jsonField("packaging/claude-plugin/.claude-plugin/plugin.json", "description")},
		{".claude-plugin/marketplace.json plugin description", "claude-plugin", jsonField(".claude-plugin/marketplace.json", "plugins.description")},
		{"editors/vscode/package.json description", "vscode", jsonField("editors/vscode/package.json", "description")},
		{"packaging/scoop/graphlume.json description", "short", jsonField("packaging/scoop/graphlume.json", "description")},
		{"gemini-extension.json description", "short", jsonField("gemini-extension.json", "description")},
		{"context7.json description", "short", jsonField("context7.json", "description")},
		{".cursor-plugin/plugin.json description", "short", jsonField(".cursor-plugin/plugin.json", "description")},
		{"packaging/homebrew/graphlume.rb desc", "category", lineValue("packaging/homebrew/graphlume.rb", `(?m)^\s+desc (".*")$`)},
		{"render-homebrew-formula.sh desc", "category", lineValue("scripts/release/render-homebrew-formula.sh", `(?m)^\s+desc (".*")$`)},
		{"flake.nix description", "category", lineValue("flake.nix", `(?m)^  description = (".*");$`)},
		{"packaging/aqua/registry.yaml description", "one-line", lineValue("packaging/aqua/registry.yaml", `(?m)^\s+description: (.*)$`)},
		{"packaging/aur/PKGBUILD.in pkgdesc", "short", lineValue("packaging/aur/PKGBUILD.in", `(?m)^pkgdesc=(".*")$`)},
		{"render-aur.sh pkgdesc", "short", lineValue("scripts/release/render-aur.sh", `(?m)^\s+pkgdesc = (.*)$`)},
		{"packaging/nfpm/nfpm.yaml description", "short", lineValue("packaging/nfpm/nfpm.yaml", `(?m)^description: \|-\n  (.*)$`)},
		{"winget ShortDescription", "short", lineValue("packaging/winget/Sutrakam.GraphLume.locale.en-US.yaml", `(?m)^ShortDescription: (.*)$`)},
		{"winget Description", "long", lineValue("packaging/winget/Sutrakam.GraphLume.locale.en-US.yaml", `(?m)^Description: \|-\n  (.*)$`)},
		{"packaging/docker-mcp/server.yaml description", "short", lineValue("packaging/docker-mcp/server.yaml", `(?m)^about:\n  title: .*\n  description: (.*)$`)},
		{"packaging/choco summary", "short", lineValue("packaging/choco/graphlume.nuspec.in", `<summary>(.*)</summary>`)},
		{"build-pypi.py SUMMARY", "short", lineValue("scripts/release/build-pypi.py", `(?m)^SUMMARY = (".*")$`)},
		{"action.yml description", "action", lineValue("action.yml", `(?m)^description: (.*)$`)},
		{"JetBrains plugin description", "jetbrains", lineValue("editors/jetbrains/src/main/resources/META-INF/plugin.xml", `<description>(.*)</description>`)},
		{"CITATION.cff abstract", "citation", lineValue("CITATION.cff", `(?m)^abstract: (".*")$`)},
	}
	for _, c := range checks {
		if c.got != msg[c.key] {
			t.Errorf("%s is %q; it must copy messaging.md's %s string %q", c.where, c.got, c.key, msg[c.key])
		}
	}
	mcpb := jsonField("packaging/mcpb/manifest.json", "long_description")
	if !strings.HasPrefix(mcpb, msg["long"]+"\n\n") {
		t.Errorf("the .mcpb long_description does not open with messaging.md's long string")
	}
	if !strings.Contains(repoFile(t, "llms.txt"), "> "+msg["long"]) {
		t.Error("llms.txt's summary line is not messaging.md's long string")
	}
	readme := repoFile(t, "README.md")
	for _, k := range []string{"tagline"} {
		if !strings.Contains(readme, msg[k]) {
			t.Errorf("README.md lacks messaging.md's %s %q", k, msg[k])
		}
	}
	if !strings.Contains(flatText(readme), msg["category"]) {
		t.Errorf("README.md lacks messaging.md's category %q", msg["category"])
	}
	for _, rel := range []string{"packaging/npm/graphlume/package.json", "packaging/mcpb/manifest.json", "editors/vscode/package.json"} {
		var m struct {
			Keywords []string `json:"keywords"`
		}
		_ = json.Unmarshal([]byte(repoFile(t, rel)), &m)
		if strings.Join(m.Keywords, ",") != strings.Join(kw, ",") {
			t.Errorf("%s keywords %v; messaging.md lists %v", rel, m.Keywords, kw)
		}
	}
	if strings.Contains(repoFile(t, "editors/jetbrains/src/main/resources/META-INF/plugin.xml"), "<vendor>Satyendra Singh</vendor>") {
		t.Error("the JetBrains plugin's vendor is a person; it is Sutrakam")
	}
}

// TestPublicFactsNoPlaceholderHashes: server.json is the template the release
// fills, and keeps all-zero fileSha256 values on purpose; no other file may
// carry one, since a client refuses a bundle whose hash does not match.
func TestPublicFactsNoPlaceholderHashes(t *testing.T) {
	parallelTest(t)
	zero := regexp.MustCompile(`"fileSha256"\s*:\s*"0{64}"`)
	root := filepath.Join("..", "..")
	for _, rel := range doccheck.VisibleFiles(root) {
		if strings.HasSuffix(rel, "/testdata") || strings.Contains(rel, "/testdata/") || strings.HasPrefix(rel, ".graphlume/") {
			continue
		}
		if rel == "server.json" || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		switch filepath.Ext(rel) {
		case ".json", ".yaml", ".yml", ".md", ".txt", ".sh", ".rb", ".in", ".nix":
		default:
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err == nil && zero.Match(b) {
			t.Errorf("%s has a placeholder fileSha256; only the server.json template may", rel)
		}
	}
}

// TestPublicFactsRepositoryLinks: the module, the installers and the MCP
// Registry name all use github.com/sutrakam/graphlume, so every link to the
// repository must too.
func TestPublicFactsRepositoryLinks(t *testing.T) {
	parallelTest(t)
	for _, p := range repoLinkProblems(filepath.Join("..", "..")) {
		t.Error(p)
	}
}

// repoLinkProblems reports every link to the repository under root that names
// another owner. It reads the named release files and the pages of docs that
// the repository holds (doccheck.VisibleFiles): notes ignored by .gitignore
// are on the maintainer's disk only and are not checked.
func repoLinkProblems(root string) []string {
	link := regexp.MustCompile(`github\.com/([A-Za-z0-9_.-]+)/graphlume\b`)
	files := []string{"README.md", "llms.txt", "llms-install.md", "go.mod", "server.json", "action.yml",
		"packaging/npm/graphlume/package.json", "packaging/mcpb/manifest.json", "editors/vscode/package.json",
		".github/SECURITY.md", ".github/ISSUE_TEMPLATE/config.yml", "Dockerfile", "Dockerfile.full"}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f] = true
	}
	for _, rel := range doccheck.VisibleFiles(root) {
		if strings.HasPrefix(rel, "docs/") && strings.HasSuffix(rel, ".md") && strings.Count(rel, "/") <= 2 && !seen[rel] {
			files = append(files, rel)
		}
	}
	var out []string
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue // the public export may leave a file out
		}
		for _, m := range link.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "sutrakam" {
				out = append(out, fmt.Sprintf("%s links %s; the repository is github.com/sutrakam/graphlume", rel, m[0]))
			}
		}
	}
	return out
}

// An ignored note with a bad link is not part of the repository, so it must
// not fail the check; the same link in a tracked page must.
func TestPublicFactsRepositoryLinksReadOnlyVisibleFiles(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "/docs/notes/\n")
	write("docs/notes/old.md", "see github.com/satyendrakumarsingh/graphlume\n")
	write("docs/ok.md", "see github.com/sutrakam/graphlume\n")
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if got := repoLinkProblems(root); len(got) != 0 {
		t.Fatalf("an ignored file failed the check: %v", got)
	}
	write("docs/bad.md", "see github.com/satyendrakumarsingh/graphlume\n")
	if got := repoLinkProblems(root); len(got) != 1 || !strings.HasPrefix(got[0], "docs/bad.md") {
		t.Fatalf("a bad link in a visible page was not reported once: %v", got)
	}
}

// TestPublicFactsLLMSFullIsGenerated: the full-text llms file is the output of
// scripts/gen-llms-full.sh and is never edited by hand. The public export
// leaves the file out (the docs site generates it), so the test skips there.
func TestPublicFactsLLMSFullIsGenerated(t *testing.T) {
	parallelTest(t)
	script, ok := optionalRepoFile(t, "scripts/gen-llms-full.sh")
	committed, ok2 := optionalRepoFile(t, "llms-full.txt") // publish: private path
	if !ok || !ok2 {
		t.Skip("llms-full.txt or its generator is not in this tree") // publish: private path
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	m := regexp.MustCompile(`(?m)^files="([^"]+)"`).FindStringSubmatch(script)
	if m == nil {
		t.Fatal("gen-llms-full.sh has no files= line")
	}
	dir := t.TempDir()
	for _, f := range append(strings.Fields(m[1]), "scripts/gen-llms-full.sh") {
		src, ok := optionalRepoFile(t, f)
		if !ok {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "scripts/gen-llms-full.sh")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen-llms-full.sh: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "llms-full.txt")) // publish: private path
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != committed {
		t.Error("llms-full.txt differs from what scripts/gen-llms-full.sh writes; run it and commit the result") // publish: private path
	}
}

// TestPublicFactsDockerCatalogTools: the Docker MCP catalog's tools.json lists
// the tools the container serves, which is the default (minimal) profile.
func TestPublicFactsDockerCatalogTools(t *testing.T) {
	parallelTest(t)
	out, err := run(t, t.TempDir(), "tool", "list", "--profile", "minimal", "--json")
	if err != nil {
		t.Fatalf("tool list: %v\n%s", err, out)
	}
	var live struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(out), &live); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var file []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(repoFile(t, "packaging/docker-mcp/tools.json")), &file); err != nil {
		t.Fatal(err)
	}
	var a, b []string
	for _, x := range live.Tools {
		a = append(a, x.Name)
	}
	for _, x := range file {
		b = append(b, x.Name)
	}
	sort.Strings(a)
	sort.Strings(b)
	if strings.Join(a, ",") != strings.Join(b, ",") {
		t.Errorf("packaging/docker-mcp/tools.json lists %v; the minimal profile serves %v. Regenerate it from `graphlume tool list --profile minimal --json` (name, description and arguments of each tool)", b, a)
	}
}
