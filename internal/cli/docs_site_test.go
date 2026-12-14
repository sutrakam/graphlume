package cli

import (
	"encoding/json"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/doccheck"
)

// siteExcludePatterns is mkdocs.yml's exclude_docs block, one pattern a line.
func siteExcludePatterns(t *testing.T) []string {
	t.Helper()
	m := regexp.MustCompile(`(?s)\nexclude_docs: \|\n(.*?)\n\S`).FindStringSubmatch(repoFile(t, "mkdocs.yml"))
	if m == nil {
		t.Fatal("mkdocs.yml has no exclude_docs block")
	}
	var out []string
	for _, l := range strings.Split(m[1], "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// siteExcluded reports whether rel (a path under docs/) matches a pattern:
// "/dir/" is a prefix, a pattern with "*" a glob, anything else one file.
func siteExcluded(rel string, patterns []string) bool {
	for _, p := range patterns {
		p = strings.TrimPrefix(p, "/")
		switch {
		case strings.HasSuffix(p, "/"):
			if strings.HasPrefix(rel, p) {
				return true
			}
		case strings.Contains(p, "*"):
			if ok, _ := path.Match(p, rel); ok {
				return true
			}
		case rel == p:
			return true
		}
	}
	return false
}

// TestPublicFactsDocsSiteExcludes: the site leaves out what the public tree
// leaves out, so it builds the same in both, plus the maintainer pages.
func TestPublicFactsDocsSiteExcludes(t *testing.T) {
	parallelTest(t)
	patterns := siteExcludePatterns(t)
	for _, must := range []string{"/README.md", "/growth/", "/development.md", "/development/", "/brand/README.md"} {
		found := false
		for _, p := range patterns {
			found = found || p == must
		}
		if !found {
			t.Errorf("mkdocs.yml exclude_docs does not leave out %s", must)
		}
	}
	list, ok := optionalRepoFile(t, "scripts/publish-exclude.txt") // publish: private path
	if !ok {
		return // the public export does not carry the list
	}
	for _, l := range strings.Split(list, "\n") {
		l = strings.TrimSpace(strings.SplitN(l, "#", 2)[0])
		if !strings.HasPrefix(l, "docs/") {
			continue
		}
		// A directory pattern ("/growth/") covers the files under it.
		want := "/" + strings.TrimPrefix(l, "docs/")
		if !siteExcluded(strings.TrimPrefix(l, "docs/"), patterns) {
			t.Errorf("the public tree leaves out %s but mkdocs.yml exclude_docs does not cover %s", l, want)
		}
	}
}

// TestPublicFactsDocsSiteNav: every page the site builds is in the nav once,
// and every nav entry is a page the site builds.
func TestPublicFactsDocsSiteNav(t *testing.T) {
	parallelTest(t)
	site := repoFile(t, "mkdocs.yml")
	navAt := strings.Index(site, "\nnav:\n")
	if navAt < 0 {
		t.Fatal("mkdocs.yml has no nav")
	}
	inNav := map[string]int{}
	for _, m := range regexp.MustCompile(`(?m)^\s+- [^:]+: (\S+\.md)$`).FindAllStringSubmatch(site[navAt:], -1) {
		if !strings.Contains(m[1], "://") {
			inNav[m[1]]++
		}
	}
	patterns := siteExcludePatterns(t)
	pages := map[string]bool{}
	for _, f := range doccheck.VisibleFiles(filepath.Join("..", "..")) {
		if !strings.HasPrefix(f, "docs/") || !strings.HasSuffix(f, ".md") {
			continue
		}
		rel := strings.TrimPrefix(f, "docs/")
		if siteExcluded(rel, patterns) {
			continue
		}
		pages[rel] = true
		if inNav[rel] != 1 {
			t.Errorf("docs/%s is in the mkdocs.yml nav %d times; it must be there once", rel, inNav[rel])
		}
	}
	for rel := range inNav {
		if !pages[rel] {
			t.Errorf("the mkdocs.yml nav lists %s, which is not a page the site builds", rel)
		}
	}
}

// TestPublicFactsDocsSiteHome: the landing page copies messaging.md's
// definition, tagline and second proof point verbatim.
func TestPublicFactsDocsSiteHome(t *testing.T) {
	parallelTest(t)
	msg := messagingStrings(t)
	home := flatText(repoFile(t, "docs/index.md"))
	for _, k := range []string{"definition", "tagline", "short"} {
		if !strings.Contains(home, flatText(msg[k])) {
			t.Errorf("docs/index.md lacks messaging.md's %s %q", k, msg[k])
		}
	}
	m := regexp.MustCompile(`(?m)^\| 2 \| (.+?) \| `).FindStringSubmatch(repoFile(t, "docs/growth/messaging.md"))
	if m == nil {
		t.Fatal("messaging.md has no proof point 2")
	}
	if !strings.Contains(home, m[1]) {
		t.Errorf("docs/index.md lacks proof point 2 %q", m[1])
	}
}

// siteJSONField reads a string field from a JSON file; an int key indexes an
// array.
func siteJSONField(t *testing.T, rel string, keys ...any) string {
	t.Helper()
	var cur any
	if err := json.Unmarshal([]byte(repoFile(t, rel)), &cur); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, _ := cur.(map[string]any)
			cur = m[k]
		case int:
			a, _ := cur.([]any)
			if k >= len(a) {
				return ""
			}
			cur = a[k]
		}
	}
	s, _ := cur.(string)
	return s
}

// TestPublicFactsHomepage: once mkdocs.yml names the site's address, every
// manifest's homepage is that address, the repository fields still name
// GitHub, and llms.txt points at the generated full text. Until the owner
// chooses a domain it skips.
func TestPublicFactsHomepage(t *testing.T) {
	parallelTest(t)
	m := regexp.MustCompile(`(?m)^site_url: (https://\S+/)$`).FindStringSubmatch(repoFile(t, "mkdocs.yml"))
	if m == nil {
		t.Skip("mkdocs.yml names no site address yet (owner decision 5: no domain)")
	}
	site := m[1]
	const repo = "https://github.com/sutrakam/graphlume"
	got := map[string]string{
		"server.json websiteUrl":                          siteJSONField(t, "server.json", "websiteUrl"),
		"packaging/npm/graphlume/package.json homepage":   siteJSONField(t, "packaging/npm/graphlume/package.json", "homepage"),
		"packaging/npm/platform/package.json homepage":    siteJSONField(t, "packaging/npm/platform/package.json", "homepage"),
		"packaging/mcpb/manifest.json homepage":           siteJSONField(t, "packaging/mcpb/manifest.json", "homepage"),
		".claude-plugin/marketplace.json plugin homepage": siteJSONField(t, ".claude-plugin/marketplace.json", "plugins", 0, "homepage"),
		".cursor-plugin/plugin.json homepage":             siteJSONField(t, ".cursor-plugin/plugin.json", "homepage"),
		"packaging/claude-plugin plugin.json homepage":    siteJSONField(t, "packaging/claude-plugin/.claude-plugin/plugin.json", "homepage"),
		"packaging/scoop/graphlume.json homepage":         siteJSONField(t, "packaging/scoop/graphlume.json", "homepage"),
	}
	lines := map[string][2]string{
		"packaging/homebrew/graphlume.rb homepage": {"packaging/homebrew/graphlume.rb", `(?m)^\s+homepage "([^"]+)"$`},
		"render-homebrew-formula.sh homepage":      {"scripts/release/render-homebrew-formula.sh", `(?m)^\s+homepage "([^"]+)"$`},
		"CITATION.cff url":                         {"CITATION.cff", `(?m)^url: "([^"]+)"$`},
		"flake.nix homepage":                       {"flake.nix", `(?m)^\s+homepage = "([^"]+)";$`},
		"build-pypi.py HOMEPAGE":                   {"scripts/release/build-pypi.py", `(?m)^HOMEPAGE = "([^"]+)"$`},
		"packaging/aur/PKGBUILD.in url":            {"packaging/aur/PKGBUILD.in", `(?m)^url="([^"]+)"$`},
		"render-aur.sh url":                        {"scripts/release/render-aur.sh", `(?m)^url=(\S+)$`},
		"packaging/nfpm/nfpm.yaml homepage":        {"packaging/nfpm/nfpm.yaml", `(?m)^homepage: (\S+)$`},
		"winget PackageUrl":                        {"packaging/winget/Sutrakam.GraphLume.locale.en-US.yaml", `(?m)^PackageUrl: (\S+)$`},
	}
	for where, l := range lines {
		if mm := regexp.MustCompile(l[1]).FindStringSubmatch(repoFile(t, l[0])); mm != nil {
			got[where] = mm[1]
		} else {
			got[where] = ""
		}
	}
	for where, v := range got {
		if v != site {
			t.Errorf("%s is %q; the site is %q (mkdocs.yml site_url)", where, v, site)
		}
	}
	if v := siteJSONField(t, "server.json", "repository", "url"); v != repo {
		t.Errorf("server.json repository.url is %q; it stays %s", v, repo)
	}
	if !regexp.MustCompile(`(?m)^repository-code: "` + regexp.QuoteMeta(repo) + `"$`).MatchString(repoFile(t, "CITATION.cff")) {
		t.Errorf("CITATION.cff repository-code must stay %s", repo)
	}
	if !strings.Contains(repoFile(t, "llms.txt"), site+"llms-full.txt") {
		t.Errorf("llms.txt does not link %sllms-full.txt", site)
	}
}
