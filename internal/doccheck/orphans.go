package doccheck

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// notIndexed are the directories and pages under docs/ that are maintainer
// material rather than user documentation: design notes, the marketing
// source of record and the corpus gate's rationale. None is in the public
// tree's index.
var notIndexed = []string{"docs/design/", "docs/growth/", "docs/corpus.md"} // publish: private path

var mdLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)

// linkTargets returns the repository-relative files the Markdown link
// destinations in text point at, resolved against the directory of from.
func linkTargets(from, text string) []string {
	var out []string
	for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
		d := m[1]
		if strings.Contains(d, "://") || strings.HasPrefix(d, "mailto:") || strings.HasPrefix(d, "#") {
			continue
		}
		if i := strings.IndexAny(d, "#?"); i >= 0 {
			d = d[:i]
		}
		if d == "" {
			continue
		}
		out = append(out, path.Clean(path.Join(path.Dir(from), d)))
	}
	return out
}

// Orphans reports the documentation pages of the repository at root that the
// docs index does not list exactly once, or that no page links to. A page is
// a Markdown file under docs/ (see VisibleFiles for which files count) other
// than the index and the maintainer material in notIndexed. The messages name
// the page and the problem.
func Orphans(root string) []string {
	files := VisibleFiles(root)
	var pages []string
	read := map[string]string{}
	for _, f := range files {
		if !strings.HasSuffix(f, ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f))) //nolint:gosec // G304: f comes from VisibleFiles, a listing of the repository under root
		if err != nil {
			continue
		}
		read[f] = string(b)
		if !strings.HasPrefix(f, "docs/") || f == "docs/README.md" {
			continue
		}
		skip := false
		for _, n := range notIndexed {
			if strings.HasPrefix(f, n) {
				skip = true
			}
		}
		if !skip {
			pages = append(pages, f)
		}
	}
	index, ok := read["docs/README.md"]
	if !ok {
		return []string{"docs/README.md is missing: the docs need one index"}
	}
	inIndex := map[string]int{}
	for _, t := range linkTargets("docs/README.md", index) {
		inIndex[t]++
	}
	linkedBy := map[string]bool{}
	for f, text := range read {
		for _, t := range linkTargets(f, text) {
			if t != f {
				linkedBy[t] = true
			}
		}
	}
	var out []string
	for _, p := range pages {
		switch {
		case inIndex[p] == 0 && !linkedBy[p]:
			out = append(out, p+": no page links to it; add it to docs/README.md or delete it")
		case inIndex[p] == 0:
			out = append(out, p+": linked from other pages but missing from docs/README.md")
		case inIndex[p] > 1:
			out = append(out, p+": listed more than once in docs/README.md")
		}
	}
	sort.Strings(out)
	return out
}
