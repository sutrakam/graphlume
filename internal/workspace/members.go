// Package workspace finds the members of a multi-module repository (Go
// modules, npm/pnpm/yarn workspaces, Maven and Gradle modules, Cargo crates)
// from their manifests, and answers which members a set of changed files puts
// at risk: the owners of the changed files, then every member that depends on
// one of them, directly or through others.
//
// The package reads no files. Callers hand it the manifests they found as a
// map from repository-relative slash path to content, so what is read, and how,
// stays the caller's decision.
package workspace

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Tiers an affected member can carry. A tier states how well the reason is
// proven: the weakest edge on the strongest path from a changed member.
const (
	// TierExact marks a member that owns a changed file itself.
	TierExact = "exact"
	// TierHigh marks a dependency a manifest names and that resolves to a
	// member.
	TierHigh = "high"
	// TierLow marks a member that has a dependency edge the manifests did not
	// let us resolve: it is reported because it cannot be proven unaffected.
	TierLow = "low"
)

var tierRank = map[string]int{TierLow: 1, TierHigh: 2, TierExact: 3}

// Manifest file names Discover understands.
var ManifestNames = []string{
	"go.mod", "package.json", "pnpm-workspace.yaml", "yarn.lock",
	"Cargo.toml", "pom.xml", "build.gradle", "build.gradle.kts",
}

// Member is one buildable unit of the repository.
type Member struct {
	Name string `json:"name"`
	// Dir is the member's directory, repository-relative with slashes; "." for
	// the repository root.
	Dir  string `json:"dir"`
	Kind string `json:"kind"` // go, npm, pnpm, yarn, maven, gradle, cargo
	// Deps are the names of the other members this one depends on, sorted.
	Deps []string `json:"deps,omitempty"`
	// Unknown lists dependency edges the manifests did not let us resolve.
	Unknown []string `json:"unknown,omitempty"`
}

type depRef struct {
	name string // match by member name
	dir  string // match by member directory (a path dependency), when set
	// opaque marks an edge whose target cannot be read from the manifest.
	opaque string
}

type rawMember struct {
	Member
	refs []depRef
}

// Discover builds the member list from manifests (relative slash path to
// content). Paths without a recognised manifest name are ignored. The result
// is sorted by directory then name.
func Discover(manifests map[string][]byte) []Member {
	npmKind := "npm"
	if _, ok := manifests["pnpm-workspace.yaml"]; ok {
		npmKind = "pnpm"
	} else if _, ok := manifests["yarn.lock"]; ok {
		npmKind = "yarn"
	}
	var raws []rawMember
	paths := make([]string, 0, len(manifests))
	for p := range manifests {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		dir := path.Dir(p)
		var rm *rawMember
		switch path.Base(p) {
		case "go.mod":
			rm = parseGoMod(dir, manifests[p])
		case "package.json":
			rm = parsePackageJSON(dir, manifests[p], npmKind)
		case "Cargo.toml":
			rm = parseCargo(dir, manifests[p])
		case "pom.xml":
			rm = parsePom(dir, manifests[p])
		case "build.gradle", "build.gradle.kts":
			rm = parseGradle(dir, manifests[p])
		}
		if rm != nil {
			raws = append(raws, *rm)
		}
	}
	byName := map[string]string{}
	byDir := map[string]string{}
	for _, r := range raws {
		byName[r.Kind+"\x00"+r.Name] = r.Name
		byDir[r.Dir+"\x00"+r.Kind] = r.Name
	}
	out := make([]Member, 0, len(raws))
	for _, r := range raws {
		m := r.Member
		seen := map[string]bool{}
		for _, ref := range r.refs {
			switch {
			case ref.opaque != "":
				m.Unknown = append(m.Unknown, ref.opaque)
			case ref.dir != "":
				if n, ok := byDir[ref.dir+"\x00"+m.Kind]; ok {
					if n != m.Name && !seen[n] {
						seen[n] = true
						m.Deps = append(m.Deps, n)
					}
				} else {
					m.Unknown = append(m.Unknown, "path dependency "+ref.name+" at "+ref.dir+" is not a workspace member")
				}
			default:
				if n, ok := byName[m.Kind+"\x00"+ref.name]; ok && n != m.Name && !seen[n] {
					seen[n] = true
					m.Deps = append(m.Deps, n)
				}
			}
		}
		sort.Strings(m.Deps)
		sort.Strings(m.Unknown)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func isLocalPath(p string) bool {
	return strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || p == "." || p == ".."
}

func joinDir(dir, rel string) string { return path.Clean(path.Join(dir, rel)) }

// --- Go ---------------------------------------------------------------

func parseGoMod(dir string, data []byte) *rawMember {
	rm := &rawMember{Member: Member{Dir: dir, Kind: "go"}}
	block := ""
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if block != "" {
			if f[0] == ")" {
				block = ""
				continue
			}
			goDirective(rm, dir, block, f)
			continue
		}
		if len(f) >= 2 && f[1] == "(" {
			block = f[0]
			continue
		}
		if f[0] == "module" && len(f) >= 2 {
			rm.Name = strings.Trim(f[1], `"`)
			continue
		}
		goDirective(rm, dir, f[0], f[1:])
	}
	if rm.Name == "" {
		return nil
	}
	return rm
}

func goDirective(rm *rawMember, dir, kind string, f []string) {
	switch kind {
	case "require":
		if len(f) >= 1 {
			rm.refs = append(rm.refs, depRef{name: f[0]})
		}
	case "replace":
		for i, t := range f {
			if t == "=>" && i+1 < len(f) {
				target := strings.Trim(f[i+1], `"`)
				if isLocalPath(target) {
					rm.refs = append(rm.refs, depRef{name: f[0], dir: joinDir(dir, target)})
				}
			}
		}
	}
}

// --- npm / pnpm / yarn -----------------------------------------------

func parsePackageJSON(dir string, data []byte, kind string) *rawMember {
	var pj struct {
		Name string            `json:"name"`
		Deps map[string]string `json:"dependencies"`
		Dev  map[string]string `json:"devDependencies"`
		Peer map[string]string `json:"peerDependencies"`
		Opt  map[string]string `json:"optionalDependencies"`
	}
	if json.Unmarshal(data, &pj) != nil || pj.Name == "" {
		return nil
	}
	rm := &rawMember{Member: Member{Name: pj.Name, Dir: dir, Kind: kind}}
	for _, set := range []map[string]string{pj.Deps, pj.Dev, pj.Peer, pj.Opt} {
		for name, spec := range set {
			switch {
			case strings.HasPrefix(spec, "file:"), strings.HasPrefix(spec, "link:"):
				target := spec[5:]
				rm.refs = append(rm.refs, depRef{name: name, dir: joinDir(dir, target)})
			default:
				rm.refs = append(rm.refs, depRef{name: name})
			}
		}
	}
	return rm
}

// --- Cargo ------------------------------------------------------------

var (
	cargoPathRe = regexp.MustCompile(`path\s*=\s*"([^"]+)"`)
	secRe       = regexp.MustCompile(`^\[+\s*([^\]]+?)\s*\]+$`)
)

func parseCargo(dir string, data []byte) *rawMember {
	rm := &rawMember{Member: Member{Dir: dir, Kind: "cargo"}}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := secRe.FindStringSubmatch(line); m != nil {
			section = m[1]
			if i := strings.LastIndex(section, "dependencies."); i >= 0 && isDepSection(section[:i+len("dependencies")]) {
				rm.refs = append(rm.refs, depRef{name: strings.Trim(section[i+len("dependencies."):], `"'`)})
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch {
		case section == "package" && key == "name":
			rm.Name = strings.Trim(val, `"'`)
		case isDepSection(section):
			name := strings.Trim(strings.SplitN(key, ".", 2)[0], `"'`)
			if pm := cargoPathRe.FindStringSubmatch(val); pm != nil {
				rm.refs = append(rm.refs, depRef{name: name, dir: joinDir(dir, pm[1])})
			} else {
				rm.refs = append(rm.refs, depRef{name: name})
			}
		}
	}
	if rm.Name == "" {
		return nil
	}
	return rm
}

func isDepSection(s string) bool {
	return s == "dependencies" || s == "dev-dependencies" || s == "build-dependencies" ||
		strings.HasSuffix(s, ".dependencies") || strings.HasSuffix(s, ".dev-dependencies") ||
		strings.HasSuffix(s, ".build-dependencies")
}

// --- Maven ------------------------------------------------------------

var (
	pomParent  = regexp.MustCompile(`(?s)<parent>.*?</parent>`)
	pomMgmt    = regexp.MustCompile(`(?s)<dependencyManagement>.*?</dependencyManagement>`)
	pomDepsBlk = regexp.MustCompile(`(?s)<dependencies>.*?</dependencies>`)
	pomDep     = regexp.MustCompile(`(?s)<dependency>.*?</dependency>`)
	pomArtefct = regexp.MustCompile(`<artifactId>\s*([^<]*?)\s*</artifactId>`)
)

func parsePom(dir string, data []byte) *rawMember {
	s := pomParent.ReplaceAllString(string(data), "")
	s = pomMgmt.ReplaceAllString(s, "")
	noDeps := pomDepsBlk.ReplaceAllString(s, "")
	m := pomArtefct.FindStringSubmatch(noDeps)
	if m == nil {
		return nil
	}
	rm := &rawMember{Member: Member{Name: m[1], Dir: dir, Kind: "maven"}}
	for _, d := range pomDep.FindAllString(s, -1) {
		if a := pomArtefct.FindStringSubmatch(d); a != nil {
			if strings.Contains(a[1], "${") {
				rm.refs = append(rm.refs, depRef{opaque: "dependency " + a[1] + " has a property-valued artifactId"})
				continue
			}
			rm.refs = append(rm.refs, depRef{name: a[1]})
		}
	}
	return rm
}

// --- Gradle -----------------------------------------------------------

var (
	gradleLit  = regexp.MustCompile(`project\(\s*(?:path\s*[:=]\s*)?['"](:[^'"]*)['"]`)
	gradleCall = regexp.MustCompile(`\bproject\(`)
)

func parseGradle(dir string, data []byte) *rawMember {
	name := ":" + strings.ReplaceAll(dir, "/", ":")
	if dir == "." {
		name = ":"
	}
	rm := &rawMember{Member: Member{Name: name, Dir: dir, Kind: "gradle"}}
	s := string(data)
	lits := gradleLit.FindAllStringSubmatch(s, -1)
	for _, l := range lits {
		rm.refs = append(rm.refs, depRef{name: l[1]})
	}
	if n := len(gradleCall.FindAllString(s, -1)); n > len(lits) {
		rm.refs = append(rm.refs, depRef{opaque: "project(...) dependency whose path is not a literal"})
	}
	return rm
}

// --- Affected ---------------------------------------------------------

// Change is what the caller knows changed: file paths (repository-relative,
// slashes) and, optionally, the changed symbols by file.
type Change struct {
	Files   []string
	Symbols map[string][]string // file path to changed symbol names
}

// Affected is one member the change puts at risk.
type Affected struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	Kind string `json:"kind"`
	// Reason says why the member is affected.
	Reason string `json:"reason"`
	// Via is the member this one was reached through; empty for a member that
	// owns a changed file.
	Via string `json:"via,omitempty"`
	// Tier is the weakest edge on the strongest path from a changed member.
	Tier    string   `json:"tier"`
	Symbols []string `json:"symbols,omitempty"`
}

// Report is the answer of Affect.
type Report struct {
	Affected []Affected `json:"affected"`
	// Unowned are changed files that belong to no member.
	Unowned []string `json:"unowned,omitempty"`
}

// Owner returns the member whose directory is the longest prefix of file, or
// -1 when none contains it.
func Owner(members []Member, file string) int {
	best, bestLen := -1, -1
	for i, m := range members {
		if m.Dir == "." || file == m.Dir || strings.HasPrefix(file, m.Dir+"/") {
			if l := len(m.Dir); l > bestLen {
				best, bestLen = i, l
			}
		}
	}
	return best
}

// Affect computes the members a change puts at risk. A member with a
// dependency edge that could not be resolved is affected whenever anything
// outside it changed, because the change cannot be proven not to reach it.
func Affect(members []Member, ch Change) Report {
	idx := map[string]int{}
	for i, m := range members {
		idx[m.Kind+"\x00"+m.Name] = i
	}
	tier := map[int]string{}
	res := map[int]*Affected{}
	var rep Report

	set := func(i int, a Affected) {
		cur, ok := tier[i]
		if ok && tierRank[cur] >= tierRank[a.Tier] {
			return
		}
		tier[i] = a.Tier
		a.Name, a.Dir, a.Kind = members[i].Name, members[i].Dir, members[i].Kind
		res[i] = &a
	}

	for _, f := range ch.Files {
		i := Owner(members, f)
		if i < 0 {
			rep.Unowned = append(rep.Unowned, f)
			continue
		}
		var syms []string
		syms = append(syms, ch.Symbols[f]...)
		if prev := res[i]; prev != nil {
			prev.Symbols = append(prev.Symbols, syms...)
			continue
		}
		set(i, Affected{Tier: TierExact, Reason: "contains changed files", Symbols: syms})
	}
	for _, a := range res {
		sort.Strings(a.Symbols)
		a.Symbols = dedup(a.Symbols)
	}

	if len(res) > 0 {
		for i, m := range members {
			if len(m.Unknown) > 0 && res[i] == nil {
				set(i, Affected{Tier: TierLow,
					Reason: "unresolved dependency, cannot prove it unaffected: " + m.Unknown[0]})
			}
		}
	}

	// Propagate to dependents until nothing improves: a member's tier is the
	// weakest edge on the strongest path that reaches it.
	for changed := true; changed; {
		changed = false
		for i, m := range members {
			for _, d := range m.Deps {
				j, ok := idx[m.Kind+"\x00"+d]
				if !ok || res[j] == nil {
					continue
				}
				t := minTier(res[j].Tier, TierHigh)
				if cur, has := tier[i]; has && tierRank[cur] >= tierRank[t] {
					continue
				}
				set(i, Affected{Tier: t, Via: members[j].Name, Reason: "depends on " + members[j].Name})
				changed = true
			}
		}
	}

	for i := range members {
		if a := res[i]; a != nil {
			rep.Affected = append(rep.Affected, *a)
		}
	}
	sort.Strings(rep.Unowned)
	rep.Unowned = dedup(rep.Unowned)
	return rep
}

func minTier(a, b string) string {
	if tierRank[a] < tierRank[b] {
		return a
	}
	return b
}

func dedup(s []string) []string {
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}
