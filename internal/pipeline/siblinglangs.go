package pipeline

import (
	"encoding/xml"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/workspace"
	"github.com/sutrakam/graphlume/pkg/model"
)

// pySiblings follows the imports the index recorded, which in Python are all
// there are. Where an absolute import is found depends on the interpreter's
// path (an editable install, a .pth file, extraPaths), so a name counts
// wherever a module of that name lies in the repository, unless the area that
// imports it has one itself.
type pySiblings struct {
	sourceAreas
	imports  map[string][]string
	modules  map[string][]string // "a/b" to the files that can be module a.b
	projects map[string]bool     // directories with a Python project file
}

func pySiblingsOf(files []model.File, imports map[string][]string) *pySiblings {
	s := &pySiblings{sourceAreas: sourceAreasOf(files, languageFamily(indexer.LangPython)),
		imports: imports, modules: map[string][]string{}, projects: map[string]bool{}}
	s.leads = s.leadsTo
	for _, f := range files {
		switch path.Base(f.Path) {
		case "pyproject.toml", "setup.py", "setup.cfg":
			s.projects[path.Dir(f.Path)] = true
		}
	}
	inPackage := func(dir string) bool {
		_, py := s.hashes[path.Join(dir, "__init__.py")]
		_, pyi := s.hashes[path.Join(dir, "__init__.pyi")]
		return py || pyi
	}
	for _, f := range s.paths {
		mod := strings.TrimSuffix(strings.TrimSuffix(f, ".pyi"), ".py")
		mod = strings.TrimSuffix(mod, "/__init__")
		// Each directory above that is not itself inside a package can be on
		// the path. One without an __init__.py is not known to be a root: it
		// can be a namespace package.
		for i := len(mod); i > 0; {
			i = strings.LastIndexByte(mod[:i], '/')
			if dir := mod[:max(i, 0)]; !inPackage(dir) {
				s.modules[mod[i+1:]] = append(s.modules[mod[i+1:]], f)
			}
		}
	}
	return s
}

func (s *pySiblings) leadsTo(a area) []area {
	seen := map[area]bool{}
	var out []area
	add := func(f string) {
		if b := s.areaOf(a, f); !seen[b] && !a.has(b.path) {
			seen[b] = true
			out = append(out, b)
		}
	}
	done := map[string]bool{}
	for _, f := range s.filesIn(a) {
		for _, spec := range s.imports[f] {
			name := strings.TrimLeft(spec, ".")
			rel := strings.ReplaceAll(name, ".", "/")
			if up := len(spec) - len(name); up > 0 {
				dir := path.Dir(f)
				for range up - 1 {
					dir = path.Join(dir, "..")
				}
				if t := path.Join(dir, rel); !a.has(t) && t != ".." && !strings.HasPrefix(t, "../") {
					for _, m := range []string{t + ".py", t + ".pyi", t + "/__init__.py", t + "/__init__.pyi"} {
						if _, ok := s.hashes[m]; ok {
							add(m)
						}
					}
				}
				continue
			}
			if done[rel] {
				continue
			}
			done[rel] = true
			// The longest part of the name that is a module; the rest is what
			// is taken from it.
			for ; rel != "" && rel != "."; rel = path.Dir(rel) {
				hits := s.modules[rel]
				if len(hits) == 0 {
					continue
				}
				if !slices.ContainsFunc(hits, a.has) {
					for _, h := range hits {
						add(h)
					}
				}
				break
			}
		}
	}
	return out
}

// areaOf is the Python project file lies in, or, with none that leaves from
// out, its outermost package, or itself.
func (s *pySiblings) areaOf(from area, file string) area {
	for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
		if s.projects[dir] {
			if within(dir, from.path) {
				break
			}
			return area{path: dir}
		}
	}
	out := area{path: file, file: true}
	for dir := path.Dir(file); dir != "." && !within(dir, from.path); dir = path.Dir(dir) {
		if _, ok := s.hashes[dir+"/__init__.py"]; !ok {
			break
		}
		out = area{path: dir}
	}
	return out
}

// manifestSiblings follows the dependencies build files declare: the crates of
// a Cargo.toml, the projects and files a .csproj, .props, .targets or solution
// names, the projects a Gradle script does, the artifacts of a pom.xml.
type manifestSiblings struct {
	sourceAreas
	lang     indexer.Language
	deps     map[string][]buildDep // by the directory of the build file
	artifact map[string]string     // Maven: module directory to "group/artifact", as a path
}

// buildDep is a directory, or a file, a build file names. whole marks a build
// that can hold the project itself, which is otherwise no sibling.
type buildDep struct {
	path  string
	whole bool
}

// depend records what a build file in dir names. The text is the
// repository's: a path that is absolute, leaves the repository or holds a NUL
// is dropped.
func (s *manifestSiblings) depend(dir string, deps ...buildDep) {
	for _, d := range deps {
		d.path = path.Clean(d.path)
		if path.IsAbs(d.path) || d.path == ".." || strings.HasPrefix(d.path, "../") || strings.ContainsRune(d.path, 0) {
			continue
		}
		s.deps[dir] = append(s.deps[dir], d)
	}
}

var (
	msbuildItem   = regexp.MustCompile(`(?i)<(?:ProjectReference|Compile|Import)\b[^>]*?\b(?:Include|Project)\s*=\s*"([^"]+)"`)
	solutionItem  = regexp.MustCompile(`(?i)"([^"]+\.(?:cs|fs|vb)proj)"`)
	solutionXItem = regexp.MustCompile(`<Project\s+[^>]*Path="([^"]+)"`)
	gradleProject = regexp.MustCompile(`\bproject\(\s*(?:path\s*[:=]\s*)?['"]:?([^'"]*)['"]`)
	gradleCall    = regexp.MustCompile(`\bproject\(\s*[^\s)]`)
	gradleTyped   = regexp.MustCompile(`\bprojects\.\w`)
	gradleBuild   = regexp.MustCompile(`\bincludeBuild\b\s*\(?\s*['"]([^'"]+)['"]`)
)

func manifestSiblingsOf(root string, lang indexer.Language, files []model.File) *manifestSiblings {
	family := languageFamily(lang)
	if lang == indexer.LangCSharp {
		// A C# project can reference one in another .NET language.
		family = map[string]bool{"csharp": true, "c_sharp": true, "fsharp": true, "vb": true, "visualbasic": true}
	}
	s := &manifestSiblings{sourceAreas: sourceAreasOf(files, family), lang: lang,
		deps: map[string][]buildDep{}, artifact: map[string]string{}}
	s.leads = s.leadsTo
	repo, err := os.OpenRoot(root)
	if err != nil {
		return s
	}
	defer func() { _ = repo.Close() }()
	isInput := memberInputs[lang]
	texts := map[string][]byte{}
	var paths []string
	for _, f := range files {
		if !isInput(path.Base(f.Path)) {
			continue
		}
		if data, truncated, err := readKeyedInput(repo, filepath.FromSlash(f.Path)); err == nil && !truncated {
			texts[f.Path] = data
			paths = append(paths, f.Path)
		}
	}
	slices.Sort(paths)
	switch lang {
	case indexer.LangRust:
		s.members(texts)
	case indexer.LangCSharp:
		s.msbuild(paths, texts)
	case indexer.LangJava:
		poms := map[string][]byte{}
		for p, data := range texts {
			if path.Base(p) == "pom.xml" {
				poms[p] = data
				if ga := mavenArtifact(data); ga != "" {
					s.artifact[path.Dir(p)] = ga
				}
			}
		}
		s.members(poms)
		s.gradle(paths, texts)
	}
	return s
}

// members takes the dependencies workspace.Discover resolves by name.
func (s *manifestSiblings) members(manifests map[string][]byte) {
	members := workspace.Discover(manifests)
	dirs := map[string][]string{}
	for _, m := range members {
		dirs[m.Name] = append(dirs[m.Name], m.Dir)
	}
	for _, m := range members {
		for _, d := range m.Deps {
			for _, dir := range dirs[d] {
				s.depend(m.Dir, buildDep{path: dir})
			}
		}
	}
}

// msbuild reads references by path. One written with a property
// ($(SolutionDir)src\Core\Core.csproj) is found by its file name.
func (s *manifestSiblings) msbuild(paths []string, texts map[string][]byte) {
	byName := map[string][]string{}
	for _, p := range paths {
		n := strings.ToLower(path.Base(p))
		byName[n] = append(byName[n], p)
	}
	for _, p := range paths {
		dir := path.Dir(p)
		re := msbuildItem
		if hasAnySuffix(p, ".sln") {
			re = solutionItem
		} else if hasAnySuffix(p, ".slnx") {
			re = solutionXItem
		}
		for _, m := range re.FindAllSubmatch(texts[p], -1) {
			for ref := range strings.SplitSeq(string(m[1]), ";") {
				ref = strings.ReplaceAll(strings.TrimSpace(ref), `\`, "/")
				ref = strings.TrimPrefix(ref, "$(MSBuildThisFileDirectory)")
				ref = strings.TrimPrefix(ref, "$(MSBuildProjectDirectory)/")
				if strings.Contains(ref, "$(") {
					for _, named := range byName[strings.ToLower(path.Base(ref))] {
						s.depend(dir, buildDep{path: path.Dir(named)})
					}
					continue
				}
				if i := strings.IndexAny(ref, "*?"); i >= 0 {
					ref = ref[:strings.LastIndexByte(ref[:i], '/')+1] + "."
				}
				t := path.Join(dir, ref)
				if hasAnySuffix(strings.ToLower(t), "proj", ".projitems", ".props", ".targets") {
					t = path.Dir(t)
				}
				s.depend(dir, buildDep{path: t})
			}
		}
	}
}

// gradle reads project(":a:b") as a directory of the build, the nearest one
// above with a settings file. A name that is not a directory there (projectDir
// moves it) or is not written out counts as the whole build.
func (s *manifestSiblings) gradle(paths []string, texts map[string][]byte) {
	builds := map[string]bool{}
	scripts := map[string]bool{}
	for _, p := range paths {
		if strings.HasPrefix(path.Base(p), "settings.gradle") {
			builds[path.Dir(p)] = true
		}
		if hasAnySuffix(p, ".gradle", ".gradle.kts") {
			scripts[path.Dir(p)] = true
		}
	}
	for _, p := range paths {
		if !hasAnySuffix(p, ".gradle", ".gradle.kts") {
			continue
		}
		dir := path.Dir(p)
		build := dir
		for !builds[build] && build != "." {
			build = path.Dir(build)
		}
		for _, m := range gradleBuild.FindAllSubmatch(texts[p], -1) {
			s.depend(dir, buildDep{path: path.Join(dir, string(m[1]))})
		}
		if builds[dir] && strings.HasPrefix(path.Base(p), "settings.gradle") {
			continue // it lists the build's projects; each script says what it uses
		}
		literal := gradleProject.FindAllSubmatch(texts[p], -1)
		whole := gradleTyped.Match(texts[p]) || len(gradleCall.FindAll(texts[p], -1)) > len(literal)
		for _, m := range literal {
			t := path.Join(build, strings.ReplaceAll(string(m[1]), ":", "/"))
			if !scripts[t] && len(s.filesIn(area{path: t})) == 0 {
				whole = true
				continue
			}
			s.depend(dir, buildDep{path: t})
		}
		if whole {
			s.depend(dir, buildDep{path: build, whole: true})
		}
	}
}

func (s *manifestSiblings) leadsTo(a area) []area {
	if a.file {
		return nil
	}
	seen := map[area]bool{}
	var out []area
	add := func(dir string) {
		for _, d := range s.deps[dir] {
			b := area{path: d.path}
			if _, isFile := s.hashes[b.path]; isFile {
				b.file = true
			}
			if a.has(b.path) || (within(b.path, a.path) && !d.whole) || seen[b] {
				continue
			}
			seen[b] = true
			out = append(out, b)
		}
	}
	for dir := range s.deps {
		if within(a.path, dir) {
			add(dir)
		}
	}
	if s.lang == indexer.LangCSharp || s.lang == indexer.LangJava {
		// Directory.Build.props, a root build.gradle: those above apply too.
		for dir := a.path; dir != "." && dir != "/"; {
			dir = path.Dir(dir)
			add(dir)
		}
	}
	slices.SortFunc(out, func(x, y area) int { return strings.Compare(x.path, y.path) })
	return out
}

// keyLines is what the cache key takes for p, given lines(p). For Maven that is
// what is installed: the sources only decide whether an index another machine
// built can be adopted, where installed times never agree.
func (s *siblingSources) keyLines(p indexer.Project, lines []string) []string {
	if p.Language == indexer.LangJava && slices.Contains(p.Markers, "pom.xml") {
		return s.installed(p)
	}
	return lines
}

// installed stamps the artifacts a Maven project takes from the local
// repository though their sources are here. Built on its own, a module gets
// the module beside it as it was last installed: editing that one's source
// changes nothing, installing it again does.
func (s *siblingSources) installed(p indexer.Project) []string {
	if s == nil {
		return nil
	}
	m := s.manifests[p.Language]
	own := projectArea(p)
	if m == nil || own.path == "." {
		return nil
	}
	repo := mavenLocalRepository()
	var out []string
	for _, a := range m.reached(own, nil) {
		ga := m.artifact[a.path]
		if ga == "" || repo == "" {
			continue
		}
		jars, _ := filepath.Glob(filepath.Join(repo, filepath.FromSlash(ga), "*", "*.jar"))
		for _, jar := range jars {
			if fi, err := os.Stat(jar); err == nil {
				out = append(out, fmt.Sprintf("installed:%s/%s\x00%d\x00%d", ga, filepath.Base(jar), fi.Size(), fi.ModTime().UnixNano()))
			}
		}
	}
	slices.Sort(out)
	return out
}

// mavenArtifact is the directory of a pom's artifact in a Maven repository,
// without the version, or "" when a property or a glob's character is in it.
func mavenArtifact(pom []byte) string {
	var x struct {
		Group    string `xml:"groupId"`
		Artifact string `xml:"artifactId"`
		Parent   struct {
			Group string `xml:"groupId"`
		} `xml:"parent"`
	}
	if xml.Unmarshal(pom, &x) != nil {
		return ""
	}
	group, artifact := strings.TrimSpace(x.Group), strings.TrimSpace(x.Artifact)
	if group == "" {
		group = strings.TrimSpace(x.Parent.Group)
	}
	if group == "" || artifact == "" || strings.ContainsAny(group+artifact, `$*?[\/`) || strings.Contains(group+"."+artifact, "..") {
		return ""
	}
	return strings.ReplaceAll(group, ".", "/") + "/" + artifact
}

// mavenLocalRepository is the user's: the one their settings.xml names, or
// the default.
func mavenLocalRepository() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var x struct {
		Local string `xml:"localRepository"`
	}
	// Often a link into a directory of dotfiles.
	file, err := filepath.EvalSymlinks(filepath.Join(home, ".m2", "settings.xml"))
	if err != nil {
		return filepath.Join(home, ".m2", "repository")
	}
	if data, err := readRegular(filepath.Dir(file), filepath.Base(file), maxKeyedInput); err == nil && xml.Unmarshal(data, &x) == nil {
		if dir := strings.TrimSpace(strings.ReplaceAll(x.Local, "${user.home}", home)); filepath.IsAbs(dir) && !strings.Contains(dir, "${") {
			return dir
		}
	}
	return filepath.Join(home, ".m2", "repository")
}
