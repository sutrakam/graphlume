package deps

import (
	"context"
	"sort"
	"strings"
)

// Imports are a repository's import paths, grouped by the ecosystem whose
// manifests pin them.
type Imports struct {
	Go, NPM, PyPI []string
}

// EcosystemOfLanguage is the ecosystem an indexed file's imports belong to,
// by the language the index recorded for it; "" for a language deps.db has
// no reader for.
func EcosystemOfLanguage(language string) string {
	switch language {
	case "go":
		return EcosystemGo
	case "typescript", "tsx", "javascript":
		return EcosystemNPM
	case "python":
		return EcosystemPyPI
	}
	return ""
}

// Add records one import of a file in language.
func (im *Imports) Add(language, importPath string) {
	switch EcosystemOfLanguage(language) {
	case EcosystemGo:
		im.Go = append(im.Go, importPath)
	case EcosystemNPM:
		im.NPM = append(im.NPM, importPath)
	case EcosystemPyPI:
		im.PyPI = append(im.PyPI, importPath)
	}
}

// SelectOptions configures Select.
type SelectOptions struct {
	Go     GoOptions
	Python PythonOptions
}

// Select runs every ecosystem's selection and merges them, each list in
// (ecosystem, import path) order.
func Select(ctx context.Context, repoRoot string, im Imports, opts SelectOptions) (Selection, error) {
	var all Selection
	merge := func(s Selection) {
		all.Candidates = append(all.Candidates, s.Candidates...)
		all.Missing = append(all.Missing, s.Missing...)
		all.Excluded = append(all.Excluded, s.Excluded...)
	}
	if len(im.Go) > 0 {
		s, err := SelectGo(ctx, repoRoot, im.Go, opts.Go)
		if err != nil {
			return all, err
		}
		merge(s)
	}
	if len(im.NPM) > 0 {
		s, err := SelectNPM(repoRoot, im.NPM)
		if err != nil {
			return all, err
		}
		merge(s)
	}
	if len(im.PyPI) > 0 {
		s, err := SelectPython(repoRoot, im.PyPI, opts.Python)
		if err != nil {
			return all, err
		}
		merge(s)
	}
	all.sort()
	return all, nil
}

func (s *Selection) sort() {
	sort.SliceStable(s.Candidates, func(i, j int) bool {
		return lessKey(s.Candidates[i].Ecosystem, s.Candidates[i].ImportPath, s.Candidates[j].Ecosystem, s.Candidates[j].ImportPath)
	})
	sort.SliceStable(s.Missing, func(i, j int) bool {
		return lessKey(s.Missing[i].Ecosystem, s.Missing[i].ImportPath, s.Missing[j].Ecosystem, s.Missing[j].ImportPath)
	})
	sort.SliceStable(s.Excluded, func(i, j int) bool {
		return lessKey(s.Excluded[i].Ecosystem, s.Excluded[i].ImportPath, s.Excluded[j].Ecosystem, s.Excluded[j].ImportPath)
	})
}

// Only narrows a selection to the packages keys names, so a fill for one
// lookup reads that package and no other. Missing entries for those
// packages are kept so a moved pin still invalidates them.
func (s Selection) Only(keys ...PackageKey) Selection {
	want := map[PackageKey]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var out Selection
	for _, c := range s.Candidates {
		if want[PackageKey{c.Ecosystem, c.ImportPath}] {
			out.Candidates = append(out.Candidates, c)
		}
	}
	for _, m := range s.Missing {
		if want[PackageKey{m.Ecosystem, m.ImportPath}] {
			out.Missing = append(out.Missing, m)
		}
	}
	return out
}

// PackageKey names one stored package.
type PackageKey struct {
	Ecosystem  string
	ImportPath string
}

// PackageOf is the package an import path is stored under: a Go import of a
// dependency is its own package, an npm specifier belongs to its package ("lodash" for
// "lodash/fp"), a Python import to its top-level module ("requests" for
// "requests.adapters"). "" when no package supplies it.
func PackageOf(ecosystem, importPath string) string {
	switch ecosystem {
	case EcosystemGo:
		// A dependency's import path starts with a domain; the standard
		// library's does not, and an npm scope or a Python module is not a
		// Go path at all.
		if isGoStd(importPath) || strings.ContainsAny(importPath, "@ \\:") {
			return ""
		}
		return importPath
	case EcosystemNPM:
		return npmPackageOf(importPath)
	case EcosystemPyPI:
		top, _, _ := strings.Cut(strings.TrimSpace(importPath), ".")
		if !pyIdentifier.MatchString(top) {
			return ""
		}
		return top
	}
	return ""
}
