package scip

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

// Strategy names how a SCIP document path was reconciled with a repo-relative
// path. It is reported per index so that "SCIP produced no edges" always comes
// with an explanation of what was tried.
type Strategy string

const (
	// StrategyExplicit means the caller supplied Options.PathPrefix and it was
	// used verbatim. No fallback is attempted: if the caller states where the
	// sub-project sits, silently ignoring them hides their mistake.
	StrategyExplicit Strategy = "explicit-prefix"

	// StrategyProjectRoot means the prefix was derived by locating
	// Metadata.project_root underneath Options.RepoRoot. This is the normal
	// path for a monorepo sub-project or a Gradle module.
	StrategyProjectRoot Strategy = "project-root"

	// StrategyDocument means the document path already was repo-relative — the
	// usual case when the indexer ran at the repository root, and the fallback
	// when project_root is an absolute path from some other machine or
	// container and so cannot be related to RepoRoot at all.
	StrategyDocument Strategy = "document-path"

	// StrategySuffix means the document path matched exactly one known file as
	// a path suffix. This rescues indexes whose project_root is unusable and
	// whose documents are relative to a directory GraphLume cannot name, at the
	// cost of being a match rather than a derivation — which is why it is last
	// and why ambiguous matches are refused rather than picked from.
	StrategySuffix Strategy = "suffix-match"

	// StrategyCaseFold means the document path differed from exactly one
	// known file only in letter case, and no known file matched it exactly.
	// An indexer run on a case-insensitive file system (macOS, Windows) can
	// spell a path the way it was opened rather than the way it is stored.
	// Two known files that differ only in case are refused, as suffix
	// matching refuses two candidates.
	StrategyCaseFold Strategy = "case-insensitive"

	// StrategyUnverified means the caller supplied no file list, so the
	// computed path was accepted without checking that it names a file GraphLume
	// indexed. Mismatch counts are meaningless in this mode, and saying so is
	// better than reporting a confident zero.
	StrategyUnverified Strategy = "unverified"
)

// pathMapper reconciles indexer-relative document paths with GraphLume's
// repo-relative ones.
//
// The problem it solves: Document.relative_path is relative to
// Metadata.project_root, which is the *indexer's* notion of the project. For a
// Gradle module that is `services/billing`, so the index calls a file
// `src/main/java/Foo.java` while GraphLume knows it as
// `services/billing/src/main/java/Foo.java`. Joining the two is easy; noticing
// when the join produced a path that names nothing is the part that matters,
// because an unnoticed mismatch presents as an index that produced no edges
// with no indication of why.
type pathMapper struct {
	repoRoot string
	explicit string
	prefix   string // derived from Metadata.project_root, set during ingest

	known   map[string]struct{}
	byBase  map[string][]string // lazily built, only when suffix matching is reached
	byLower map[string][]string // lazily built, only when case folding is reached
}

func newPathMapper(opts Options) *pathMapper {
	m := &pathMapper{
		repoRoot: normalizePath(opts.RepoRoot),
		explicit: strings.Trim(filepath.ToSlash(opts.PathPrefix), "/"),
	}
	if opts.KnownPaths != nil {
		m.known = make(map[string]struct{}, len(opts.KnownPaths))
		for _, p := range opts.KnownPaths {
			if c, ok := cleanDocumentPath(p); ok {
				m.known[c] = struct{}{}
			}
		}
	}
	return m
}

// verifying reports whether the mapper can check a candidate against reality.
func (m *pathMapper) verifying() bool { return m.known != nil }

// setProjectRoot derives the sub-project prefix from the index metadata.
//
// Failure here is expected and not an error: indexers frequently run in a
// container or CI checkout whose absolute paths have nothing to do with the
// caller's, and the document-path and suffix strategies exist for exactly that
// case.
func (m *pathMapper) setProjectRoot(root string) {
	m.prefix = derivePrefix(m.repoRoot, root)
}

// svelteCandidate returns the candidate original .svelte path if clean is a
// generated or shadow svelte typescript file.
func svelteCandidate(clean string) string {
	target := clean
	if idx := strings.Index(target, ".graphlume/shadow/svelte/"); idx >= 0 {
		target = target[idx+len(".graphlume/shadow/svelte/"):]
	}
	if strings.HasSuffix(target, ".svelte.ts") {
		return strings.TrimSuffix(target, ".ts")
	}
	if strings.HasSuffix(target, ".svelte.tsx") {
		return strings.TrimSuffix(target, ".tsx")
	}
	return ""
}

// resolve maps one document path, reporting which strategy succeeded.
func (m *pathMapper) resolve(docPath string) (string, Strategy, bool) {
	clean, ok := cleanDocumentPath(docPath)
	if !ok {
		return "", "", false
	}

	if m.explicit != "" {
		cand := path.Join(m.explicit, clean)
		if !m.verifying() {
			if s := svelteCandidate(cand); s != "" {
				return s, StrategyExplicit, true
			}
			return cand, StrategyExplicit, true
		}
		if m.isKnown(cand) {
			return cand, StrategyExplicit, true
		}
		if s := svelteCandidate(cand); s != "" && m.isKnown(s) {
			return s, StrategyExplicit, true
		}
		return "", "", false
	}

	if !m.verifying() {
		cand := path.Join(m.prefix, clean)
		if s := svelteCandidate(cand); s != "" {
			return s, StrategyUnverified, true
		}
		return cand, StrategyUnverified, true
	}
	if m.prefix != "" {
		if cand := path.Join(m.prefix, clean); m.isKnown(cand) {
			return cand, StrategyProjectRoot, true
		}
		if cand := path.Join(m.prefix, clean); true {
			if s := svelteCandidate(cand); s != "" && m.isKnown(s) {
				return s, StrategyProjectRoot, true
			}
		}
	}
	if m.isKnown(clean) {
		return clean, StrategyDocument, true
	}
	if s := svelteCandidate(clean); s != "" {
		if m.isKnown(s) {
			return s, StrategyDocument, true
		}
		if cand, ok := m.suffixMatch(s); ok {
			return cand, StrategySuffix, true
		}
	}
	if cand, ok := m.suffixMatch(clean); ok {
		return cand, StrategySuffix, true
	}
	var cands []string
	if m.prefix != "" {
		cand := path.Join(m.prefix, clean)
		cands = append(cands, cand, svelteCandidate(cand))
	}
	cands = append(cands, clean, svelteCandidate(clean))
	if cand, ok := m.caseFoldMatch(cands); ok {
		return cand, StrategyCaseFold, true
	}
	return "", "", false
}

// caseFoldMatch returns the one known file that some candidate names when
// letter case is ignored. It is asked only after every exact strategy failed,
// and fails when the candidates fold onto two or more known files.
func (m *pathMapper) caseFoldMatch(cands []string) (string, bool) {
	if m.byLower == nil {
		m.byLower = make(map[string][]string, len(m.known))
		for p := range m.known {
			l := strings.ToLower(p)
			m.byLower[l] = append(m.byLower[l], p)
		}
	}
	var found string
	for _, c := range cands {
		if c == "" {
			continue
		}
		for _, p := range m.byLower[strings.ToLower(c)] {
			if found != "" && found != p {
				return "", false
			}
			found = p
		}
	}
	return found, found != ""
}

func (m *pathMapper) isKnown(p string) bool {
	_, ok := m.known[p]
	return ok
}

// suffixMatch finds the unique known file ending in "/"+clean.
//
// Indexed by base name so the cost is one map lookup plus a walk of the files
// sharing that name, rather than a scan of the whole repository per document.
// The index is built on first use because most indexes never reach this
// strategy.
func (m *pathMapper) suffixMatch(clean string) (string, bool) {
	if m.byBase == nil {
		m.byBase = make(map[string][]string, len(m.known))
		for p := range m.known {
			b := path.Base(p)
			m.byBase[b] = append(m.byBase[b], p)
		}
	}
	suffix := "/" + clean
	var found string
	for _, cand := range m.byBase[path.Base(clean)] {
		if !strings.HasSuffix(cand, suffix) {
			continue
		}
		if found != "" {
			// Two files match. Picking one would attribute compiler facts to
			// the wrong file, so refuse; the caller sees an unmatched document
			// and can supply PathPrefix.
			return "", false
		}
		found = cand
	}
	return found, found != ""
}

// derivePrefix returns the repo-relative directory that projectRoot names, or
// "" if it cannot be placed inside repoRoot.
func derivePrefix(repoRoot, projectRoot string) string {
	if repoRoot == "" || projectRoot == "" {
		return ""
	}
	pr := normalizeProjectRoot(projectRoot)
	if pr == "" || pr == repoRoot {
		return ""
	}
	rel, err := filepath.Rel(filepath.FromSlash(repoRoot), filepath.FromSlash(pr))
	if err != nil {
		return ""
	}
	s := filepath.ToSlash(rel)
	if s == "." || s == ".." || strings.HasPrefix(s, "../") {
		return ""
	}
	return s
}

// normalizeProjectRoot decodes Metadata.project_root, which the SCIP spec
// defines as a URI-encoded absolute path — in practice either a file:// URI or
// a bare path, depending on the indexer.
func normalizeProjectRoot(root string) string {
	s := strings.TrimSpace(root)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Path
		} else {
			s = strings.TrimPrefix(s, "file://")
		}
	} else if unescaped, err := url.PathUnescape(s); err == nil {
		s = unescaped
	}
	// A Windows file URI yields "/C:/src/repo"; the leading slash is part of
	// the URI syntax, not of the path.
	if len(s) >= 3 && s[0] == '/' && s[2] == ':' {
		s = s[1:]
	}
	return normalizePath(s)
}

func normalizePath(p string) string {
	s := strings.TrimSpace(filepath.ToSlash(p))
	if s == "" {
		return ""
	}
	s = path.Clean(s)
	if s != "/" {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// cleanDocumentPath normalises a document path and rejects anything that
// escapes the repository.
//
// A .scip file is untrusted input: it arrives with the repository, and a
// hostile one can name `../../../etc/passwd` or `/etc/shadow` as a document.
// Nothing here opens files, but the path is stored and later handed to an agent
// as a location to read, so it must never leave the tree. Rejected paths are
// counted as unmatched rather than dropped quietly.
func cleanDocumentPath(p string) (string, bool) {
	s := strings.TrimSpace(filepath.ToSlash(p))
	if s == "" {
		return "", false
	}
	if strings.HasPrefix(s, "/") {
		return "", false
	}
	// Windows drive-absolute ("C:/x") and UNC-ish forms.
	if len(s) >= 2 && s[1] == ':' {
		return "", false
	}
	if strings.ContainsRune(s, 0) {
		return "", false
	}
	c := path.Clean(s)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	// A Vue mirror in the shadow directory (vue_mirrors: shadow) stands for
	// the component at the same path without the shadow segment. Only .vue.ts
	// names: Svelte shadows live under .graphlume/shadow/svelte/ and are
	// mapped by pathMapper.resolve.
	const shadow = ".graphlume/shadow/"
	if strings.HasSuffix(c, ".vue.ts") {
		if strings.HasPrefix(c, shadow) {
			c = strings.TrimPrefix(c, shadow)
		} else if i := strings.Index(c, "/"+shadow); i >= 0 {
			c = c[:i+1] + c[i+1+len(shadow):]
		}
	}
	if strings.HasSuffix(c, ".vue.ts") {
		c = strings.TrimSuffix(c, ".ts")
	}
	if strings.HasSuffix(c, ".ipynb.py") {
		// The mirror scip-python read in place of the notebook (see
		// pipeline.stageIpynbMirrors); its lines are the notebook's.
		c = strings.TrimSuffix(c, ".py")
	}
	return c, true
}
