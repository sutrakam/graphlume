package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Release is one published version of an npm package, as the registry's
// packument describes it.
type Release struct {
	Version, License, Integrity             string
	Dependencies, PeerDependencies, Scripts map[string]string
	// OptionalDependencies are installed by npm where they can be; OS and
	// CPU restrict a package to some platforms.
	OptionalDependencies map[string]string
	OS, CPU              []string
	GypFile              bool
	Published            time.Time
}

// platformSpecific reports whether r runs only on some platforms.
func (r Release) platformSpecific() bool { return len(r.OS) > 0 || len(r.CPU) > 0 }

// Registry returns every release of an npm package, keyed by version.
type Registry interface {
	Releases(name string) (map[string]Release, error)
}

// Pkg is one package of a closure. InstallDir is empty when the package sits
// at node_modules/<Name>.
type Pkg struct{ Name, Version, Integrity, License, InstallDir string }

// Closure is every package an npm tool needs, placed the way Node's module
// resolution finds them.
type Closure struct {
	Top   Pkg
	Deps  []Pkg    // sorted by InstallDir
	Peers []string // exact pins that are the top package's peerDependencies, sorted
}

// refusedScripts are the lifecycle scripts npm runs when it installs a
// registry tarball. prepare is not one of them.
var refusedScripts = []string{"preinstall", "install", "postinstall"}

type placed struct {
	dir string
	rel Release
	pkg Pkg
}

// Resolve walks the closure of top@topVersion breadth-first. A dependency
// resolves to its exact pin when one is given, else to the highest plain
// release its range allows that was published on or before before. A package
// is placed where Node would find it from its dependant's directory, and a
// conflicting version is nested under the dependant. A package with an
// install script or a native addon is refused.
//
// Optional dependencies are resolved as npm installs them, except one that
// names an os or cpu: it is platform-specific, and the closure is installed
// on every platform, so it is left out (it is optional, so the tool runs
// without it). A required package that names an os or cpu is refused.
func Resolve(reg Registry, top, topVersion string, exact map[string]string, before time.Time) (Closure, error) {
	var cl Closure
	cache := map[string]map[string]Release{}
	releases := func(name string) (map[string]Release, error) {
		if r, ok := cache[name]; ok {
			return r, nil
		}
		r, err := reg.Releases(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		cache[name] = r
		return r, nil
	}
	byDir := map[string]*placed{}
	var queue []*placed
	place := func(name, version, dir string) (*placed, error) {
		rs, err := releases(name)
		if err != nil {
			return nil, err
		}
		r, ok := rs[version]
		if !ok {
			return nil, fmt.Errorf("%s@%s is not in the registry", name, version)
		}
		if err := checkScripts(name, version, r); err != nil {
			return nil, err
		}
		if r.platformSpecific() {
			return nil, fmt.Errorf("%s@%s runs only on some platforms (os %v, cpu %v): refusing", name, version, r.OS, r.CPU)
		}
		p := &placed{dir: dir, rel: r, pkg: Pkg{Name: name, Version: version, Integrity: r.Integrity, License: r.License}}
		if dir != "node_modules/"+name {
			p.pkg.InstallDir = dir
		}
		byDir[dir] = p
		queue = append(queue, p)
		return p, nil
	}

	topPlaced, err := place(top, topVersion, "node_modules/"+top)
	if err != nil {
		return cl, err
	}
	for _, name := range sortedKeys(exact) {
		if name == top {
			continue
		}
		if _, err := place(name, exact[name], "node_modules/"+name); err != nil {
			return cl, err
		}
	}

	for i := 0; i < len(queue); i++ {
		dependant := queue[i]
		deps := map[string]string{}
		for k, v := range dependant.rel.Dependencies {
			deps[k] = v
		}
		for k, v := range dependant.rel.OptionalDependencies {
			deps[k] = v // npm lets the optional entry win
		}
		for _, name := range sortedKeys(deps) {
			rng := deps[name]
			_, optional := dependant.rel.OptionalDependencies[name]
			version, err := pick(releases, name, rng, exact, dependant.pkg, before)
			if err != nil {
				if optional {
					continue
				}
				return cl, err
			}
			if optional {
				rs, rerr := releases(name)
				if rerr != nil {
					return cl, rerr
				}
				if rs[version].platformSpecific() {
					continue
				}
			}
			hit := lookup(byDir, dependant.dir, name)
			switch {
			case hit != nil && hit.pkg.Version == version:
				// Node finds this one already.
			case hit != nil:
				if _, err := place(name, version, dependant.dir+"/node_modules/"+name); err != nil {
					return cl, err
				}
			default:
				if _, err := place(name, version, "node_modules/"+name); err != nil {
					return cl, err
				}
			}
		}
	}

	for _, name := range sortedKeys(topPlaced.rel.PeerDependencies) {
		v, ok := exact[name]
		if !ok {
			continue
		}
		if rng := topPlaced.rel.PeerDependencies[name]; !satisfies(v, rng) {
			return cl, fmt.Errorf("%s@%s is pinned but %s wants %s", name, v, top, rng)
		}
		cl.Peers = append(cl.Peers, name)
	}

	cl.Top = topPlaced.pkg
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		if d != topPlaced.dir {
			dirs = append(dirs, d)
		}
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		cl.Deps = append(cl.Deps, byDir[d].pkg)
	}
	return cl, nil
}

func checkScripts(name, version string, r Release) error {
	for _, s := range refusedScripts {
		if _, ok := r.Scripts[s]; ok {
			return fmt.Errorf("%s@%s has a %s script: refusing", name, version, s)
		}
	}
	if r.GypFile {
		return fmt.Errorf("%s@%s builds a native addon (binding.gyp): refusing", name, version)
	}
	return nil
}

// pick chooses the version of name that dependant's range rng resolves to.
func pick(releases func(string) (map[string]Release, error), name, rng string, exact map[string]string, dependant Pkg, before time.Time) (string, error) {
	if v, ok := exact[name]; ok {
		if !satisfies(v, rng) {
			return "", fmt.Errorf("%s@%s is pinned but %s wants %s", name, v, dependant.Name, rng)
		}
		return v, nil
	}
	rs, err := releases(name)
	if err != nil {
		return "", err
	}
	var best semver
	found := false
	for v, r := range rs {
		sv, ok := parsePlain(v)
		if !ok || r.Published.After(before) || !satisfies(v, rng) {
			continue
		}
		if !found || sv.cmp(best) > 0 {
			best, found = sv, true
		}
	}
	if !found {
		return "", fmt.Errorf("%s@%s wants %s %s: no release allows it published on or before %s", dependant.Name, dependant.Version, name, rng, before.Format("2006-01-02"))
	}
	return best.String(), nil
}

// lookup follows Node's resolution of name from the package at dir: its own
// node_modules, then each ancestor's, up to the top-level node_modules.
func lookup(byDir map[string]*placed, dir, name string) *placed {
	for d := dir; ; d = parentDir(d) {
		key := "node_modules/" + name
		if d != "" {
			key = d + "/" + key
		}
		if p, ok := byDir[key]; ok {
			return p
		}
		if d == "" {
			return nil
		}
	}
}

// parentDir is the directory of the package that dir is nested under, or ""
// for a top-level package.
func parentDir(dir string) string {
	if i := strings.LastIndex(dir, "/node_modules/"); i >= 0 {
		return dir[:i]
	}
	return ""
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type semver [3]int

func (a semver) cmp(b semver) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (a semver) String() string { return fmt.Sprintf("%d.%d.%d", a[0], a[1], a[2]) }

// parsePlain parses a plain X.Y.Z release; a prerelease or build tag is not one.
func parsePlain(v string) (semver, bool) {
	var s semver
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return s, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return s, false
		}
		s[i] = n
	}
	return s, true
}

// satisfies reports whether the plain release version is in the npm range rng.
func satisfies(version, rng string) bool {
	v, ok := parsePlain(version)
	if !ok {
		return false
	}
	for _, set := range strings.Split(rng, "||") {
		cs, ok := comparators(strings.TrimSpace(set))
		if !ok {
			continue
		}
		all := true
		for _, c := range cs {
			if !c.match(v) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

type comparator struct {
	op string // one of > >= < <= =
	v  semver
}

func (c comparator) match(v semver) bool {
	d := v.cmp(c.v)
	switch c.op {
	case ">":
		return d > 0
	case ">=":
		return d >= 0
	case "<":
		return d < 0
	case "<=":
		return d <= 0
	default:
		return d == 0
	}
}

// partial is a version with n leading numbers given (0 to 3); the rest are
// wildcards.
type partial struct {
	n int
	v semver
}

func parsePartial(s string) (partial, bool) {
	var p partial
	s = strings.TrimPrefix(strings.TrimPrefix(s, "="), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i] // a prerelease or build tag is dropped
	}
	if s == "" {
		return p, true
	}
	for i, part := range strings.Split(s, ".") {
		if i > 2 {
			return p, false
		}
		if part == "x" || part == "X" || part == "*" {
			break
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return p, false
		}
		p.v[i] = n
		p.n = i + 1
	}
	return p, true
}

// next is the lowest version above every version the partial covers.
func (p partial) next() semver {
	switch p.n {
	case 1:
		return semver{p.v[0] + 1, 0, 0}
	case 2:
		return semver{p.v[0], p.v[1] + 1, 0}
	}
	return p.v
}

// comparators desugars one space-joined comparator set; ok is false when the
// set does not parse, and an empty slice matches everything.
func comparators(set string) ([]comparator, bool) {
	if set == "" {
		return nil, true
	}
	if lo, hi, ok := strings.Cut(set, " - "); ok {
		l, ok1 := parsePartial(strings.TrimSpace(lo))
		h, ok2 := parsePartial(strings.TrimSpace(hi))
		if !ok1 || !ok2 {
			return nil, false
		}
		cs := []comparator{{">=", l.v}}
		switch h.n {
		case 0:
		case 3:
			cs = append(cs, comparator{"<=", h.v})
		default:
			cs = append(cs, comparator{"<", h.next()})
		}
		return cs, true
	}
	var tokens []string
	pending := ""
	for _, f := range strings.Fields(set) {
		if strings.Trim(f, "<>=^~") == "" {
			pending += f // an operator separated from its version by a space
			continue
		}
		tokens = append(tokens, pending+f)
		pending = ""
	}
	var cs []comparator
	for _, t := range tokens {
		op := ""
		for _, o := range []string{">=", "<=", ">", "<", "^", "~", "="} {
			if strings.HasPrefix(t, o) {
				op, t = o, t[len(o):]
				break
			}
		}
		p, ok := parsePartial(t)
		if !ok {
			return nil, false
		}
		c, ok := desugar(op, p)
		if !ok {
			return nil, false
		}
		cs = append(cs, c...)
	}
	return cs, true
}

// never is a comparator set nothing satisfies.
var never = []comparator{{"<", semver{0, 0, 0}}}

func desugar(op string, p partial) ([]comparator, bool) {
	if p.n == 0 {
		switch op {
		case ">", "<":
			return never, true
		}
		return nil, true
	}
	switch op {
	case "", "=":
		if p.n == 3 {
			return []comparator{{"=", p.v}}, true
		}
		return []comparator{{">=", p.v}, {"<", p.next()}}, true
	case "^":
		var hi semver
		switch {
		case p.v[0] > 0 || p.n == 1:
			hi = semver{p.v[0] + 1, 0, 0}
		case p.v[1] > 0 || p.n == 2:
			hi = semver{0, p.v[1] + 1, 0}
		default:
			hi = semver{0, 0, p.v[2] + 1}
		}
		return []comparator{{">=", p.v}, {"<", hi}}, true
	case "~":
		if p.n == 1 {
			return []comparator{{">=", p.v}, {"<", semver{p.v[0] + 1, 0, 0}}}, true
		}
		return []comparator{{">=", p.v}, {"<", semver{p.v[0], p.v[1] + 1, 0}}}, true
	case ">":
		if p.n == 3 {
			return []comparator{{">", p.v}}, true
		}
		return []comparator{{">=", p.next()}}, true
	case ">=":
		return []comparator{{">=", p.v}}, true
	case "<":
		return []comparator{{"<", p.v}}, true
	case "<=":
		if p.n == 3 {
			return []comparator{{"<=", p.v}}, true
		}
		return []comparator{{"<", p.next()}}, true
	}
	return nil, false
}
