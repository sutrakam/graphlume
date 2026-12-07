package fs

import (
	"bufio"
	"bytes"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"strings"
)

// Why this file exists rather than a dependency:
//
// The obvious candidate, github.com/sabhiram/go-gitignore, was last pushed in
// February 2024 and has 166 stars with 8 open issues — stale by the standard in
// CONTRIBUTING.md ("new dependencies without a clear justification"). More
// importantly it models a single flat pattern list, whereas correct .gitignore
// semantics require every rule to remember the directory of the file it came
// from: `build/` in `src/.gitignore` must not touch `docs/build/`. Bolting that
// on from outside means reimplementing the matcher anyway. Ignore rules are also
// attacker-controlled input — a cloned repository writes them — so this is
// exactly the code we want to own and fuzz. Hence ~250 lines here, no new
// dependency, and CGO_ENABLED=0 stays trivially true.

// maxIgnoreFileBytes caps how much of an ignore file we will read. A hostile
// repository can commit a multi-gigabyte .gitignore; refusing to buffer it is
// cheaper than discovering the limit through an OOM on a build agent.
const maxIgnoreFileBytes = 1 << 20

// ignoreFileNames are the per-directory rule files, in increasing precedence.
// .graphlumeignore is read last so a repository can carve out GraphLume-specific
// exclusions without perturbing what git sees.
var ignoreFileNames = []string{".gitignore", ".graphlumeignore"}

// seg is one '/'-delimited component of a compiled pattern.
type seg struct {
	s string
	// lit compares with == instead of path.Match. Set for components with no
	// metacharacters (the overwhelming majority, and much cheaper) and also for
	// malformed ones such as "[abc": git treats an unterminated bracket as a
	// literal, and so must we, or a typo in a .gitignore silently degrades into
	// a rule that matches nothing and indexes what the author meant to hide.
	lit bool
}

// pattern is one compiled ignore rule.
type pattern struct {
	comps   []seg
	negate  bool // leading '!' — re-includes a path excluded by an earlier rule
	dirOnly bool // trailing '/' — matches directories only

	// contentsOnly records that the pattern ended in "/**", i.e. "everything
	// inside". comps then carries a synthetic trailing "*"; see compilePattern.
	contentsOnly bool

	// base is the repo-relative directory of the ignore file this rule came
	// from ("" for the repository root). Rules apply only at or below their own
	// directory; this is what makes nested .gitignore files behave like git
	// rather than like one concatenated list.
	base string
	// baseDepth is how many components base has (0 for the root): a path
	// under base, split at '/', has the rule's own subpath from this index on.
	baseDepth int

	raw string // original line, for debugging and test failure messages
}

// relPath is a candidate path with its components split at most once.
//
// The walk tests every entry against the config exclusions and then against
// every rule in scope, and each test used to split the path again. Carrying
// the split with the path makes it one split per entry, made only if some
// rule gets as far as comparing components.
type relPath struct {
	rel   string
	parts []string
}

func (rp *relPath) split() []string {
	if rp.parts == nil {
		rp.parts = strings.Split(rp.rel, "/")
	}
	return rp.parts
}

// name is the path's last component, without splitting it.
func (rp *relPath) name() string {
	return rp.rel[strings.LastIndexByte(rp.rel, '/')+1:]
}

// compilePattern parses one ignore-file line. ok is false for blank lines,
// comments, and lines that carry no rule.
func compilePattern(line, base string) (pattern, bool) {
	line = strings.TrimSuffix(line, "\r")
	line = trimUnescapedTrailingSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return pattern{}, false
	}

	p := pattern{base: base, raw: line}
	if base != "" {
		p.baseDepth = strings.Count(base, "/") + 1
	}
	switch {
	case strings.HasPrefix(line, "!"):
		p.negate = true
		line = line[1:]
	case strings.HasPrefix(line, `\`) && len(line) > 1 && (line[1] == '!' || line[1] == '#'):
		// `\!foo` and `\#foo` are literal names, not a negation and not a
		// comment.
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}

	// A pattern containing a slash anywhere is anchored to the directory of its
	// ignore file; one without is matched against every path component. We
	// express the second case by prepending "**" so a single matcher handles
	// both shapes.
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")
	if line == "" {
		return pattern{}, false
	}

	parts := strings.Split(line, "/")
	if !anchored {
		parts = append([]string{"**"}, parts...)
	}
	for _, part := range parts {
		switch part {
		case "":
			continue // "a//b" — git collapses empty components
		case "**":
			// Collapse runs of "**". Without this, "**/**/**/**/x" costs a DP
			// row per component for no added expressiveness: a cheap denial of
			// service from a committed file.
			if n := len(p.comps); n > 0 && p.comps[n-1].s == "**" {
				continue
			}
			p.comps = append(p.comps, seg{s: "**"})
		default:
			p.comps = append(p.comps, seg{s: part, lit: literalSeg(part)})
		}
	}
	if len(p.comps) == 0 {
		return pattern{}, false
	}

	// A trailing "**" means "everything inside": git's `a/**` matches `a/b` but
	// not `a` itself. Our "**" spans zero or more components, so append a "*"
	// to force at least one. Doing it here keeps the matcher free of a special
	// case that would otherwise have to be repeated at every call site.
	if n := len(p.comps); p.comps[n-1].s == "**" {
		p.contentsOnly = true
		p.comps = append(p.comps, seg{s: "*"})
	}
	return p, true
}

// literalSeg reports whether a component must be compared byte-for-byte.
func literalSeg(part string) bool {
	if !strings.ContainsAny(part, `*?[\`) {
		return true
	}
	// path.Match reports ErrBadPattern only for input it cannot parse; those
	// degrade to literal comparison rather than to "matches nothing".
	if _, err := path.Match(part, "x"); err != nil {
		return true
	}
	return false
}

// trimUnescapedTrailingSpace drops trailing spaces, which git ignores unless
// they were quoted with a backslash.
func trimUnescapedTrailingSpace(s string) string {
	i := len(s)
	for i > 0 && s[i-1] == ' ' {
		back := 0
		for j := i - 2; j >= 0 && s[j] == '\\'; j-- {
			back++
		}
		if back%2 == 1 {
			break
		}
		i--
	}
	return s[:i]
}

// scope trims rel to the portion this rule governs, reporting false when rel
// lies outside the directory that owns the rule.
//
// The subpath is returned as components: rel split at '/', from baseDepth
// on, which is the subpath split at '/' (splitting base+"/"+sub gives base's
// components followed by sub's). An empty subpath — rel is the rule's own
// directory, or the root — is outside it too.
func (p *pattern) scope(rp *relPath) ([]string, bool) {
	rel := rp.rel
	if p.base == "" {
		if rel == "" {
			return nil, false
		}
		return rp.split(), true
	}
	if !strings.HasPrefix(rel, p.base) || len(rel) <= len(p.base)+1 || rel[len(p.base)] != '/' {
		return nil, false
	}
	return rp.split()[p.baseDepth:], true
}

// match reports whether the rule applies to rel, a repo-relative slash path.
func (p *pattern) match(rel string, isDir bool) bool {
	return p.matchPath(&relPath{rel: rel}, isDir)
}

// matchPath is match for a path whose split is shared between rules.
func (p *pattern) matchPath(rp *relPath, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	sub, ok := p.scope(rp)
	if !ok {
		return false
	}
	return matchComps(p.comps, sub)
}

// coversDir reports whether the rule excludes a directory outright — either by
// matching it, or by being of the form "dir/**", which can only ever match
// things beneath it. Recognising the second form is what stops the walk at
// `.git` instead of descending and rejecting every loose object individually.
func (p *pattern) coversDir(rel string) bool {
	return p.coversDirPath(&relPath{rel: rel})
}

// coversDirPath is coversDir for a path whose split is shared between rules.
func (p *pattern) coversDirPath(rp *relPath) bool {
	if p.matchPath(rp, true) {
		return true
	}
	if !p.contentsOnly {
		return false
	}
	// Drop the trailing "**" and its synthetic "*": what remains names the
	// directory whose contents the rule covers.
	base := p.comps[:len(p.comps)-2]
	if len(base) == 0 {
		return true // a bare "**" covers every directory
	}
	sub, ok := p.scope(rp)
	if !ok {
		return false
	}
	return matchComps(base, sub)
}

// literalName is the name a rule can only match a path ending in, when it
// has one: a rule whose last component is literal matches a path only if the
// path's last component is exactly that (matchComps aligns its last fixed
// component with the path's last component in every shape, "**" or not). A
// "dir/**" rule has the synthetic "*" last and no such name, which also keeps
// it out of the index for coversDir's second form.
func (p *pattern) literalName() (string, bool) {
	last := p.comps[len(p.comps)-1]
	if !last.lit || p.contentsOnly {
		return "", false
	}
	return last.s, true
}

// matchComps matches compiled components against path components, where "**"
// spans zero or more components.
func matchComps(comps []seg, parts []string) bool {
	// Two fast paths that avoid allocating DP rows. Between them they cover
	// every pattern shape that occurs in practice; the general case below is
	// the correctness backstop for forms like "a/**/b/**/c".
	switch {
	case len(comps) == 0:
		return false
	case !hasDoubleStar(comps):
		if len(comps) != len(parts) {
			return false
		}
		// len(comps) == len(parts) was established immediately above; indexing
		// parts by a comps index is therefore in range. Ranging over the
		// shorter slice explicitly makes that legible to a reader and to
		// gosec's bounds analysis.
		if len(comps) != len(parts) {
			return false
		}
		// Iterate parts, not comps, and index comps: gosec tracks the bound on
		// the ranged slice, so ranging the one being indexed is what makes the
		// safety visible to it as well as to a reader.
		for i, part := range parts {
			if !matchSeg(comps[i], part) {
				return false
			}
		}
		return true
	case comps[0].s == "**" && !hasDoubleStar(comps[1:]):
		// A leading "**" followed by fixed-arity components: only one
		// alignment is possible, so no search is needed.
		tail := comps[1:]
		if len(parts) < len(tail) {
			return false
		}
		off := len(parts) - len(tail)
		for i := range tail {
			if !matchSeg(tail[i], parts[off+i]) {
				return false
			}
		}
		return true
	}

	// next[j] reports whether comps[i+1:] matches parts[j:]. The table is
	// O(len(comps)*len(parts)) and never backtracks, so an adversarial pattern
	// costs time linear in its own size rather than exponential.
	n, m := len(comps), len(parts)
	next := make([]bool, m+1)
	cur := make([]bool, m+1)
	next[m] = true
	for i := n - 1; i >= 0; i-- {
		if comps[i].s == "**" {
			cur[m] = next[m]
			for j := m - 1; j >= 0; j-- {
				// Either "**" matches nothing here, or it swallows parts[j].
				cur[j] = next[j] || cur[j+1]
			}
		} else {
			cur[m] = false
			for j := m - 1; j >= 0; j-- {
				cur[j] = next[j+1] && matchSeg(comps[i], parts[j])
			}
		}
		cur, next = next, cur
	}
	return next[0]
}

func hasDoubleStar(comps []seg) bool {
	for i := range comps {
		if comps[i].s == "**" {
			return true
		}
	}
	return false
}

func matchSeg(s seg, name string) bool {
	if s.lit {
		return s.s == name
	}
	// path.Match never lets '*' cross '/', which is exactly the per-component
	// semantics we want, and its star handling is iterative rather than
	// recursive so a hostile glob cannot blow the stack or hang.
	ok, err := path.Match(s.s, name)
	return err == nil && ok
}

// ruleSet is an ordered, immutable list of rules. Later rules win, which is
// both git's within-file rule (the last match decides) and its across-file rule
// (a deeper .gitignore overrides a shallower one), given rules are appended in
// root-to-leaf order.
type ruleSet struct {
	pats []pattern
	// idx, when set, narrows which rules can match a path; nil (a set built
	// by hand) means every rule is a candidate. See ruleIndex.
	idx *ruleIndex
}

// ruleIndex splits a ruleSet's rules by whether they can only match a path
// with one particular last component (literalName): most rules in real ignore
// files are such names (node_modules, dist, .env, Thumbs.db), and a path is
// tested only against the ones naming its own last component plus every rule
// with no such name. Both lists hold rule indices in increasing order, so
// walking the two from the end together visits the candidates exactly in the
// order the plain backward scan would, and the first hit is the same rule:
// the last match still decides, negations included. A rule left out can never
// match the path, so leaving it out changes no answer.
type ruleIndex struct {
	byName map[string][]int32
	rest   []int32
}

func indexRules(pats []pattern) *ruleIndex {
	idx := &ruleIndex{byName: make(map[string][]int32)}
	for i := range pats {
		if name, ok := pats[i].literalName(); ok {
			idx.byName[name] = append(idx.byName[name], int32(i)) //nolint:gosec // bounded: ignore files are capped at maxIgnoreFileBytes each
		} else {
			idx.rest = append(idx.rest, int32(i)) //nolint:gosec // bounded as above
		}
	}
	return idx
}

// extend returns a ruleSet with extra appended. It always copies: a child
// directory's rules are built while sibling goroutines still read the parent's
// slice, and appending in place would be a data race. The index is rebuilt
// with the copy, which costs what the copy does.
func (r ruleSet) extend(extra []pattern) ruleSet {
	if len(extra) == 0 {
		return r
	}
	out := make([]pattern, 0, len(r.pats)+len(extra))
	out = append(out, r.pats...)
	out = append(out, extra...)
	return ruleSet{pats: out, idx: indexRules(out)}
}

// lastHit returns the last rule, in rule order, for which hit is true, or
// nil. Without an index it is the plain backward scan; with one it visits
// only the candidates (see ruleIndex), in the same order.
func (r ruleSet) lastHit(rp *relPath, isDir, prune bool) *pattern {
	hit := func(p *pattern) bool {
		if prune {
			return p.coversDirPath(rp)
		}
		return p.matchPath(rp, isDir)
	}
	if r.idx == nil {
		for i := len(r.pats) - 1; i >= 0; i-- {
			if hit(&r.pats[i]) {
				return &r.pats[i]
			}
		}
		return nil
	}
	named, rest := r.idx.byName[rp.name()], r.idx.rest
	i, j := len(named)-1, len(rest)-1
	for i >= 0 || j >= 0 {
		var k int32
		if j < 0 || i >= 0 && named[i] > rest[j] {
			k, i = named[i], i-1
		} else {
			k, j = rest[j], j-1
		}
		if hit(&r.pats[k]) {
			return &r.pats[k]
		}
	}
	return nil
}

// ignored reports whether rel is excluded. It scans backwards and stops at the
// first hit, because the last matching rule is the one that decides.
func (r ruleSet) ignored(rel string, isDir bool) bool {
	return r.ignoredPath(&relPath{rel: rel}, isDir)
}

// ignoredPath is ignored for a path whose split is shared with other checks.
func (r ruleSet) ignoredPath(rp *relPath, isDir bool) bool {
	if p := r.lastHit(rp, isDir, false); p != nil {
		return !p.negate
	}
	return false
}

// prunes reports whether a directory can be skipped without descending.
//
// This deliberately implements git's documented rule that "it is not possible
// to re-include a file if a parent directory of that file is excluded" — a
// negation below an excluded directory does not buy the subtree a walk. Authors
// who want re-inclusion write "build/*" rather than "build/", and that form is
// handled correctly here because "build" itself then fails to match.
func (r ruleSet) prunes(rel string) bool {
	return r.prunesPath(&relPath{rel: rel})
}

// prunesPath is prunes for a path whose split is shared with other checks.
func (r ruleSet) prunesPath(rp *relPath) bool {
	if p := r.lastHit(rp, true, true); p != nil {
		return !p.negate
	}
	return false
}

// parseIgnoreFile compiles every rule in an ignore file that lives in base.
func parseIgnoreFile(data []byte, base string) []pattern {
	var out []pattern
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), maxIgnoreFileBytes)
	for sc.Scan() {
		if p, ok := compilePattern(sc.Text(), base); ok {
			out = append(out, p)
		}
	}
	return out
}

// loadDirRules reads the ignore files in dir and layers them onto parent.
//
// entries is the directory listing the caller already holds. An ignore file
// is opened only when the listing names it: most directories have none, and
// two failed opens per directory were a measurable share of a walk that reads
// nothing else.
//
// Only a regular file is read. An ignore file that is a symbolic link is
// skipped, as git skips one, so rules from outside the repository never shape
// the walk; a FIFO or device is skipped rather than waited on. The read goes
// through root (rootopen.go), which also refuses anything swapped in after
// the listing.
func loadDirRules(root *os.Root, parent ruleSet, rel string, entries []iofs.DirEntry) ruleSet {
	var extra []pattern
	for _, name := range ignoreFileNames {
		if !listedRegular(entries, name) {
			continue
		}
		data, err := readCapped(root, path.Join(rel, name), maxIgnoreFileBytes)
		if err != nil {
			// A missing or unreadable ignore file must not abort indexing. The
			// worst outcome is indexing more than the author wanted, which the
			// user can see and correct; failing the whole run is not.
			continue
		}
		extra = append(extra, parseIgnoreFile(data, rel)...)
	}
	return parent.extend(extra)
}

// listedRegular reports whether a directory listing holds a regular file with
// this name. Entries are sorted by name, but nothing here depends on it.
func listedRegular(entries []iofs.DirEntry, name string) bool {
	for _, e := range entries {
		if e.Name() == name {
			return e.Type().IsRegular()
		}
	}
	return false
}

// readCapped reads at most limit bytes of rel, a repo-relative slash path,
// through root. Anything but a regular file is refused without blocking.
func readCapped(root *os.Root, rel string, limit int64) ([]byte, error) {
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}
