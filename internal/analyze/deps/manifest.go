// Package deps reads dependency manifests: what a project declares it needs.
//
// # Why manifests and not lock files
//
// A lock file is the resolved transitive closure — hundreds of packages, most of
// which no line of this repository mentions. A manifest is what the authors
// chose. "You declare cobra and never import it" is an actionable finding;
// "your lock file contains golang.org/x/sys" is noise, because it is there
// because something else needs it.
//
// Lock files are therefore read only for the VERSION of a declared dependency
// where the manifest gives a range, never as a source of dependencies. What a
// project depends on is a statement its authors made.
//
// # What this deliberately does not do
//
// No vulnerability data. Spec §27 is explicit — "do not invent vulnerability
// information", and a scanner that ships a stale embedded advisory list is
// exactly that. Vulnerability lookup belongs in an integration layer against a
// live database, and reporting a version accurately is the useful half GraphLume
// can do honestly today. internal/capability/supplychain keeps to the same rule
// from the other side: it compares these versions against advisories the USER
// supplies as files, and ships none of its own.
//
// No license inference either. A license is a legal fact about a package, not
// something to guess from a name.
package deps

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Ecosystem names the packaging system a manifest belongs to.
type Ecosystem string

const (
	EcosystemGo     Ecosystem = "go"
	EcosystemNPM    Ecosystem = "npm"
	EcosystemMaven  Ecosystem = "maven"
	EcosystemPyPI   Ecosystem = "pypi"
	EcosystemCargo  Ecosystem = "cargo"
	EcosystemGradle Ecosystem = "gradle"
)

// Scope separates dependencies that ship from those that only build or test.
//
// The distinction carries real weight in an unused-dependency report: an unused
// runtime dependency is dead weight in a deployed artefact, while an unused test
// dependency is usually a fixture helper invoked by a framework rather than
// imported by name.
type Scope string

const (
	ScopeRuntime Scope = "runtime"
	ScopeDev     Scope = "dev"
)

// Dependency is one declared dependency.
type Dependency struct {
	// Name is the identifier the ecosystem uses and that source imports:
	// `github.com/spf13/cobra`, `react`, `com.google.guava:guava`, `requests`.
	Name string
	// Version is as declared — a pin, a range, or empty when the manifest
	// defers to a lock file or a parent POM. Reported verbatim rather than
	// resolved, because resolving a range means running the ecosystem's solver.
	Version   string
	Ecosystem Ecosystem
	Scope     Scope
	Line      int
	// Indirect marks a dependency the manifest itself records as transitive —
	// Go's `// indirect` marker. Reporting one as unused would be noise: no
	// line of this repository is supposed to import it.
	Indirect bool
	// Local marks a Go requirement that a replace directive points at a
	// directory on disk (`replace m => ../..`): its source is read from that
	// directory, typically elsewhere in the same repository, so it is not code
	// from outside.
	Local bool
}

// Manifest is one dependency file.
type Manifest struct {
	Path         string
	Ecosystem    Ecosystem
	Dependencies []Dependency
	// Module is the project's own name where the manifest declares one. Needed
	// to tell an internal import from a third-party one: in Go, everything
	// under the module path is this repository's own code.
	Module string
}

// IsManifest reports whether a repo-relative path is a dependency manifest.
func IsManifest(path string) bool {
	return ecosystemOf(path) != ""
}

func ecosystemOf(path string) Ecosystem {
	base := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		base = path[i+1:]
	}
	switch base {
	case "go.mod":
		return EcosystemGo
	case "package.json":
		return EcosystemNPM
	case "pom.xml":
		return EcosystemMaven
	case "pyproject.toml":
		return EcosystemPyPI
	case "Cargo.toml":
		return EcosystemCargo
	case "build.gradle", "build.gradle.kts":
		return EcosystemGradle
	}
	if isRequirements(path) {
		return EcosystemPyPI
	}
	return ""
}

// isRequirements reports whether a path is a list of Python requirements:
// requirements.txt, requirements-prod.txt, dev-requirements.txt, the .in file
// pip-compile reads, or either extension in a directory named requirements.
// constraints.txt is not one: it limits versions and requires nothing.
func isRequirements(path string) bool {
	lower := strings.ToLower(path)
	dir, base := "", lower
	if i := strings.LastIndex(lower, "/"); i >= 0 {
		dir, base = lower[:i], lower[i+1:]
	}
	stem, ok := strings.CutSuffix(base, ".txt")
	if !ok {
		if stem, ok = strings.CutSuffix(base, ".in"); !ok {
			return false
		}
	}
	if strings.HasPrefix(stem, "requirements") || strings.HasSuffix(stem, "requirements") {
		return true
	}
	return (dir == "requirements" || strings.HasSuffix(dir, "/requirements")) && !strings.HasPrefix(stem, "constraints")
}

// mostlyRequirements reports whether at least half of the lines that are not
// blank, a comment or an option gave a requirement. A file is called a
// requirements list by its name, and system-requirements.txt is prose.
func mostlyRequirements(src string, found int) bool {
	lines := 0
	for _, line := range strings.Split(src, "\n") {
		if t := strings.TrimSpace(line); t != "" && t[0] != '#' && t[0] != '-' {
			lines++
		}
	}
	return found*2 >= lines
}

// maxManifestBytes bounds a manifest. A package.json larger than this is
// generated or a bundle; a hand-written one is measured in kilobytes.
const maxManifestBytes = 2 << 20

// Parse reads one manifest.
func Parse(path string, src []byte) (Manifest, bool) {
	eco := ecosystemOf(path)
	if eco == "" || len(src) == 0 || len(src) > maxManifestBytes {
		return Manifest{}, false
	}
	m := Manifest{Path: path, Ecosystem: eco}

	switch eco {
	case EcosystemGo:
		m.Module, m.Dependencies = parseGoMod(string(src))
	case EcosystemNPM:
		m.Module, m.Dependencies = parsePackageJSON(src)
	case EcosystemMaven:
		m.Dependencies = parsePOM(string(src))
	case EcosystemPyPI:
		if strings.HasSuffix(path, "pyproject.toml") {
			m.Dependencies = parsePyProject(string(src))
		} else {
			m.Dependencies = parseRequirements(string(src), strings.Contains(path, "dev"))
			if !mostlyRequirements(string(src), len(m.Dependencies)) {
				return Manifest{}, false
			}
		}
	case EcosystemCargo:
		m.Dependencies = parseCargo(string(src))
	case EcosystemGradle:
		m.Dependencies = parseGradle(string(src))
	}

	if len(m.Dependencies) == 0 && m.Module == "" {
		return m, false
	}
	return m, true
}

// ---------------------------------------------------------------- Go

var (
	goModuleLine = regexp.MustCompile(`^module\s+(\S+)`)
	goRequire    = regexp.MustCompile(`^\s*([^\s/][^\s]*)\s+(v\S+)`)
)

func parseGoMod(src string) (module string, deps []Dependency) {
	inBlock, inReplace := false, false
	local := map[string]bool{}
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if m := goModuleLine.FindStringSubmatch(trimmed); m != nil {
			module = m[1]
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "require ("):
			inBlock = true
			continue
		case strings.HasPrefix(trimmed, "replace ("):
			inReplace = true
			continue
		case trimmed == ")":
			inBlock, inReplace = false, false
			continue
		case strings.HasPrefix(trimmed, "replace "):
			goLocalReplace(strings.TrimPrefix(trimmed, "replace "), local)
			continue
		case inReplace:
			goLocalReplace(trimmed, local)
			continue
		case strings.HasPrefix(trimmed, "require "):
			trimmed = strings.TrimPrefix(trimmed, "require ")
		case !inBlock:
			continue
		}
		m := goRequire.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		deps = append(deps, Dependency{
			Name: m[1], Version: m[2], Ecosystem: EcosystemGo,
			Scope: ScopeRuntime, Line: i + 1,
			// Go's own marker for a dependency no first-party file imports.
			// Flagging one as unused would be reporting a fact the manifest
			// already states.
			Indirect: strings.Contains(trimmed, "// indirect"),
		})
	}
	// A replace may come before or after the require it applies to.
	for i := range deps {
		deps[i].Local = local[deps[i].Name]
	}
	return module, deps
}

// goLocalReplace records the module of one replace directive
// (`old [version] => new [version]`) when its replacement is a directory: a
// path that is absolute or starts with ./ or ../, as the go command reads it.
func goLocalReplace(spec string, local map[string]bool) {
	if i := strings.Index(spec, "//"); i >= 0 {
		spec = spec[:i]
	}
	from, to, ok := strings.Cut(spec, "=>")
	if !ok {
		return
	}
	old, repl := strings.Fields(from), strings.Fields(to)
	if len(old) == 0 || len(repl) == 0 {
		return
	}
	r := repl[0]
	if strings.HasPrefix(r, "./") || strings.HasPrefix(r, "../") || strings.HasPrefix(r, "/") || r == "." || r == ".." {
		local[old[0]] = true
	}
}

// ---------------------------------------------------------------- npm

func parsePackageJSON(src []byte) (name string, deps []Dependency) {
	var pkg struct {
		Name            string            `json:"name"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		PeerDeps        map[string]string `json:"peerDependencies"`
	}
	if err := json.Unmarshal(src, &pkg); err != nil {
		return "", nil
	}
	// A blank key is dropped. JSON permits `{"": "1.0.0"}` and npm itself would
	// refuse to install it, so it is never a dependency a person declared — but
	// it decodes cleanly, and it would reach the unused-dependency report as
	// an empty row that matches no import under any rule in Matches. That row
	// reads as "declared and never used", which is a finding about a package
	// that does not exist.
	add := func(m map[string]string, scope Scope, indirect bool) {
		for _, n := range slices.Sorted(maps.Keys(m)) {
			if strings.TrimSpace(n) == "" {
				continue
			}
			deps = append(deps, Dependency{
				Name: n, Version: m[n], Ecosystem: EcosystemNPM, Scope: scope,
				Indirect: indirect, Line: jsonLineOf(string(src), n),
			})
		}
	}
	add(pkg.Dependencies, ScopeRuntime, false)
	add(pkg.DevDependencies, ScopeDev, false)
	// Peer dependencies are declared but supplied by the consumer, so the
	// project genuinely does not import them. Marked indirect so an unused
	// report does not flag every one.
	add(pkg.PeerDeps, ScopeRuntime, true)
	return pkg.Name, deps
}

// jsonLineOf finds the line a key appears on, so a report can cite a location.
// A linear scan rather than a positional parser: manifests are small, and a
// JSON decoder that tracked offsets would be a lot of machinery for one column
// of output.
func jsonLineOf(src, key string) int {
	needle := `"` + key + `"`
	for i, line := range strings.Split(src, "\n") {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	return 0
}

// ---------------------------------------------------------------- Maven

var (
	pomDependency = regexp.MustCompile(`(?s)<dependency>(.*?)</dependency>`)
	pomGroup      = regexp.MustCompile(`<groupId>\s*([^<]+?)\s*</groupId>`)
	pomArtifact   = regexp.MustCompile(`<artifactId>\s*([^<]+?)\s*</artifactId>`)
	pomVersion    = regexp.MustCompile(`<version>\s*([^<]+?)\s*</version>`)
	pomScope      = regexp.MustCompile(`<scope>\s*([^<]+?)\s*</scope>`)
)

func parsePOM(src string) []Dependency {
	var out []Dependency
	for _, m := range pomDependency.FindAllStringSubmatchIndex(src, -1) {
		block := src[m[2]:m[3]]
		g := firstGroup(pomGroup, block)
		a := firstGroup(pomArtifact, block)
		if g == "" || a == "" {
			continue
		}
		scope := ScopeRuntime
		if s := firstGroup(pomScope, block); s == "test" || s == "provided" {
			scope = ScopeDev
		}
		out = append(out, Dependency{
			// Maven coordinates are group:artifact. Java source imports the
			// PACKAGE, which usually but not always matches the group, so
			// usage matching is prefix-based rather than exact — see
			// deps.Matches.
			Name: g + ":" + a, Version: firstGroup(pomVersion, block),
			Ecosystem: EcosystemMaven, Scope: scope,
			Line: lineOfOffset(src, m[0]),
		})
	}
	return out
}

// ---------------------------------------------------------------- Python

// requirementLine splits a requirement into its name, optional extras and the
// rest. The rest is cleaned by requirementSpec, not by this pattern: a version
// specifier can be followed by an environment marker, pip options and a line
// continuation, and a requirement can have a marker with no specifier at all
// (`pywin32 ; sys_platform == "win32"`), which is still a dependency.
var requirementLine = regexp.MustCompile(`^([A-Za-z0-9._-]+)\s*(\[[^\]]*\])?\s*(.*)$`)

// requirementSpec reduces what follows a requirement's name to its version
// specifier: `==2.11.2 ; python_version >= "3.6" --hash=sha256:...` is
// `==2.11.2`.
//
// ok is false when what remains is neither empty, a specifier, nor a direct
// reference (`@ https://...`) — the line was not a requirement.
func requirementSpec(rest string) (spec string, ok bool) {
	if i := strings.Index(rest, ";"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.Index(rest, " --"); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), `\`))
	if rest == "" || strings.ContainsAny(rest[:1], "=<>!~@") {
		return rest, true
	}
	return "", false
}

func parseRequirements(src string, dev bool) []Dependency {
	scope := ScopeRuntime
	if dev {
		scope = ScopeDev
	}
	var out []Dependency
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "-") {
			// A leading dash is an option line (-r, -e, --index-url), not a
			// package.
			continue
		}
		if i := strings.Index(trimmed, "#"); i >= 0 {
			trimmed = strings.TrimSpace(trimmed[:i])
		}
		m := requirementLine.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		spec, ok := requirementSpec(m[3])
		if !ok {
			continue
		}
		out = append(out, Dependency{
			Name: m[1], Version: spec,
			Ecosystem: EcosystemPyPI, Scope: scope, Line: i + 1,
			Indirect: pulledInByPackage(lines[i:]),
		})
	}
	return out
}

// pulledInByPackage reads the note pip-compile writes under the requirement on
// lines[0] (`# via requests`, or `# via` and one name a line) and reports
// whether other packages brought it in and no requirements file asked for it
// (`-r requirements.in`). Without a note it is false: a person wrote the line.
func pulledInByPackage(lines []string) bool {
	noted := false
	for n, line := range lines {
		text, comment, isComment := strings.Cut(line, "#")
		text, comment = strings.TrimSpace(text), strings.TrimSpace(comment)
		if n > 0 && text != "" && !strings.HasPrefix(text, "--hash") {
			break // the next requirement
		}
		if !isComment {
			if text == "" {
				break
			}
			continue
		}
		if rest, ok := strings.CutPrefix(comment, "via"); ok && (rest == "" || rest[0] == ' ') {
			noted, comment = true, strings.TrimSpace(rest)
		}
		if noted && strings.HasPrefix(comment, "-") {
			return false
		}
	}
	return noted
}

// pyprojectDep reads one PEP 508 requirement string from a `dependencies`
// array. The specifier is kept WITH its operator and in full: `>=2.0,<3` and
// `==2.0` are different statements, and recording both as "2.0" would let a
// range be read as a pin by anything that compares versions.
var pyprojectDep = regexp.MustCompile(`^\s*([A-Za-z0-9._-]+)\s*(?:\[[^\]]*\])?\s*(.*)$`)

// pyprojectInlineItem matches one quoted requirement of a single-line array.
var pyprojectInlineItem = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)

func parsePyProject(src string) []Dependency {
	var out []Dependency
	inDeps, dev := false, false
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "["):
			inDeps = false
			dev = strings.Contains(trimmed, "dev") || strings.Contains(trimmed, "test")
			continue
		case strings.HasPrefix(trimmed, "dependencies"):
			// `dependencies = ["a>=1", "b"]` opens and closes on one line.
			// Read as the start of a block, it lost both requirements and
			// then took every following key (`requires-python = ...`) for a
			// dependency until some later "]".
			_, value, _ := strings.Cut(trimmed, "=")
			value = strings.TrimSpace(value)
			if strings.HasPrefix(value, "[") && strings.Contains(value, "]") {
				for _, item := range pyprojectInlineItem.FindAllStringSubmatch(value, -1) {
					if d, ok := pyprojectRequirement(item[1]+item[2], dev, i+1); ok {
						out = append(out, d)
					}
				}
				continue
			}
			// `dependencies = {file = ["requirements.txt"]}` is setuptools
			// saying where the list lives, not the list.
			if value != "" && !strings.HasPrefix(value, "[") {
				continue
			}
			inDeps = true
			continue
		}
		if !inDeps || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "]" || trimmed == "}" {
			inDeps = false
			continue
		}
		// Each requirement is a quoted string. Taking the string rather than
		// the line keeps a trailing comment, or the array's closing bracket,
		// out of the version specifier.
		for _, item := range pyprojectInlineItem.FindAllStringSubmatch(trimmed, -1) {
			if d, ok := pyprojectRequirement(item[1]+item[2], dev, i+1); ok {
				out = append(out, d)
			}
		}
		if strings.Contains(pyprojectInlineItem.ReplaceAllString(trimmed, ""), "]") {
			inDeps = false
		}
	}
	return out
}

func pyprojectRequirement(req string, dev bool, line int) (Dependency, bool) {
	m := pyprojectDep.FindStringSubmatch(req)
	if m == nil || m[1] == "" {
		return Dependency{}, false
	}
	spec, ok := requirementSpec(m[2])
	if !ok {
		return Dependency{}, false
	}
	scope := ScopeRuntime
	if dev {
		scope = ScopeDev
	}
	return Dependency{
		Name: m[1], Version: spec,
		Ecosystem: EcosystemPyPI, Scope: scope, Line: line,
	}, true
}

// ---------------------------------------------------------------- Cargo

var cargoDep = regexp.MustCompile(`^([A-Za-z0-9._-]+)\s*=\s*(?:"([^"]*)"|\{[^}]*version\s*=\s*"([^"]*)")`)

func parseCargo(src string) []Dependency {
	var out []Dependency
	section := ""
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			section = strings.Trim(trimmed, "[]")
			continue
		}
		if !strings.HasSuffix(section, "dependencies") {
			continue
		}
		m := cargoDep.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		version := m[2]
		if version == "" {
			version = m[3]
		}
		scope := ScopeRuntime
		if strings.Contains(section, "dev") || strings.Contains(section, "build") {
			scope = ScopeDev
		}
		out = append(out, Dependency{
			Name: m[1], Version: version, Ecosystem: EcosystemCargo,
			Scope: scope, Line: i + 1,
		})
	}
	return out
}

// ---------------------------------------------------------------- Gradle

var gradleDep = regexp.MustCompile(
	`^\s*(implementation|api|compileOnly|runtimeOnly|testImplementation|testCompileOnly|annotationProcessor)\s*\(?\s*["']([^"']+)["']`)

func parseGradle(src string) []Dependency {
	var out []Dependency
	for i, line := range strings.Split(src, "\n") {
		m := gradleDep.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		coord := m[2]
		scope := ScopeRuntime
		if strings.HasPrefix(m[1], "test") || m[1] == "compileOnly" ||
			m[1] == "annotationProcessor" {
			scope = ScopeDev
		}
		// group:artifact:version — the version is optional when a BOM supplies it.
		//
		// A blank group or artifact is refused rather than carried. Gradle's
		// syntax admits `implementation ':'` and `implementation ' '`, and
		// neither resolves to anything; taken at face value they produced
		// dependencies named ":" and " ", which match no import under the
		// group-prefix rule in Matches and so appear in an unused-dependency
		// report as artefacts nobody can look up or remove.
		parts := strings.Split(coord, ":")
		name, version := strings.TrimSpace(coord), ""
		if len(parts) >= 2 {
			group, artifact := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			if group == "" || artifact == "" {
				continue
			}
			name = group + ":" + artifact
		}
		if len(parts) >= 3 {
			version = strings.TrimSpace(parts[2])
		}
		if name == "" {
			continue
		}
		out = append(out, Dependency{
			Name: name, Version: version, Ecosystem: EcosystemGradle,
			Scope: scope, Line: i + 1,
		})
	}
	return out
}

// ---------------------------------------------------------------- matching

// NoMatchIsAFinding reports whether "no import matched" shows the dependency is
// unused. For Maven and Gradle it does not: a coordinate names a group and an
// artifact, source imports a package, and the two agree only when the group
// happens to be the package prefix (org.springframework.boot:spring-boot-starter-web
// is imported as org.springframework.web.*, com.google.guava:guava as
// com.google.common.*). Measured on a fixture, every Maven dependency whose
// group was not a prefix read "not imported". Matches stays the way it is; this
// only stops its silence from being read as a verdict.
//
// A PyPI distribution is not named after the modules it installs either, so
// for one whose modules are not known (PyPIModulesKnown) a miss is as empty.
func NoMatchIsAFinding(dep Dependency) bool {
	if dep.Ecosystem == EcosystemPyPI {
		return PyPIModulesKnown(dep.Name)
	}
	return dep.Ecosystem != EcosystemMaven && dep.Ecosystem != EcosystemGradle
}

// Matches reports whether an import path uses a declared dependency.
//
// The rule differs per ecosystem because the relationship between a package
// name and what source writes differs per ecosystem, and getting this wrong in
// either direction is costly: too strict and every dependency looks unused, too
// loose and nothing does.
func Matches(dep Dependency, importPath string) bool {
	if importPath == "" {
		return false
	}
	switch dep.Ecosystem {
	case EcosystemGo:
		// Go imports the module path or a package beneath it.
		// `github.com/go-git/go-git/v5/plumbing` uses `github.com/go-git/go-git/v5`.
		return importPath == dep.Name || strings.HasPrefix(importPath, dep.Name+"/")
	case EcosystemNPM:
		// `import x from "lodash/fp"` uses `lodash`. Scoped packages
		// (`@scope/pkg`) contain a slash themselves, so a prefix test is right
		// for both.
		return importPath == dep.Name || strings.HasPrefix(importPath, dep.Name+"/")
	case EcosystemMaven, EcosystemGradle:
		// Java imports a package, not a coordinate. The group is USUALLY the
		// package prefix — `com.google.guava:guava` is imported as
		// `com.google.common.*`, which it is NOT. So this matches on the group
		// prefix and accepts that some libraries rename their packages; a
		// missed match reports a used dependency as unused, which is why the
		// unused report is worded as a prompt to check rather than a verdict.
		group := dep.Name
		if i := strings.Index(group, ":"); i >= 0 {
			group = group[:i]
		}
		return importPath == group || strings.HasPrefix(importPath, group+".")
	case EcosystemPyPI:
		// PyPI distribution names and import names differ freely
		// (`PyYAML` -> `yaml`, `beautifulsoup4` -> `bs4`). The table holds the
		// well-known ones, and a distribution in it installs those modules and
		// no other. For the rest, normalising the separators handles the
		// common case, and a miss is not a verdict (NoMatchIsAFinding).
		lower := strings.ToLower(importPath)
		for _, module := range PyPIModules(dep.Name) {
			m := strings.ToLower(module)
			if lower == m || strings.HasPrefix(lower, m+".") {
				return true
			}
		}
		if PyPIModulesKnown(dep.Name) {
			return false
		}
		norm := func(s string) string {
			return strings.ToLower(strings.NewReplacer("-", "_", ".", "_").Replace(s))
		}
		d, imp := norm(dep.Name), norm(importPath)
		return imp == d || strings.HasPrefix(imp, d+"_") ||
			strings.HasPrefix(imp, d+".") || strings.HasPrefix(importPath, dep.Name+".")
	case EcosystemCargo:
		// Rust replaces hyphens with underscores in crate identifiers.
		crate := strings.ReplaceAll(dep.Name, "-", "_")
		root := importPath
		if i := strings.Index(root, "::"); i >= 0 {
			root = root[:i]
		}
		return root == crate || root == dep.Name
	}
	return false
}

func firstGroup(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func lineOfOffset(src string, off int) int {
	if off > len(src) {
		return 0
	}
	return strings.Count(src[:off], "\n") + 1
}
