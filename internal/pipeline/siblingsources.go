package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/workspace"
	"github.com/sutrakam/graphlume/pkg/model"
)

// siblingSources finds the sources outside a project that its index depends
// on. An indexer that type-checks reads the projects its own one uses, and a
// declaration changed in one of them can move a call inside the project to
// another definition, with no file of the project edited.
//
// It works on areas: a directory with everything below it, or one file. From
// the project's own directory it follows what each area reached leads to,
// which is the language's to say: see tsSiblings, pySiblings and
// manifestSiblings. A project reached by none of it does not make the index
// stale. It is made once a pass; what an area leads to and its digest are
// kept, so a thousand packages that share a library read it once.
type siblingSources struct {
	ts        *tsSiblings
	py        *pySiblings
	manifests map[indexer.Language]*manifestSiblings
}

// newSiblingSources reads what siblingSources needs for the languages of
// steps that have a project below the repository root: one at the root has
// every file under it.
func newSiblingSources(ctx context.Context, reg *registry.Registry, runID int64, root string, steps []indexer.Step, files []model.File) (*siblingSources, error) {
	below := map[indexer.Language]bool{}
	for _, s := range steps {
		if !s.Blocked && projectArea(s.Project).path != "." {
			below[s.Project.Language] = true
		}
	}
	s := &siblingSources{manifests: map[indexer.Language]*manifestSiblings{}}
	if below[indexer.LangTypeScript] || below[indexer.LangPython] {
		sites, err := reg.ImportSites(ctx, runID)
		if err != nil {
			return nil, err
		}
		if below[indexer.LangTypeScript] {
			s.ts = tsSiblingsOf(root, files, importsOf(sites, false))
		}
		if below[indexer.LangPython] {
			s.py = pySiblingsOf(files, importsOf(sites, true))
		}
	}
	for _, l := range []indexer.Language{indexer.LangCSharp, indexer.LangRust, indexer.LangJava} {
		if below[l] {
			s.manifests[l] = manifestSiblingsOf(root, l, files)
		}
	}
	return s, nil
}

// importsOf lists what each file imports. python keeps the Python files, with
// the name a "from a import b" takes as "a.b" beside "a", since b can be a
// module; otherwise the rest are kept.
func importsOf(sites []registry.ImportSite, python bool) map[string][]string {
	out := map[string][]string{}
	for _, s := range sites {
		if (s.Language == "python") != python {
			continue
		}
		l := out[s.File]
		if len(l) == 0 || !slices.Contains(l[max(0, len(l)-2):], s.Path) {
			l = append(l, s.Path)
		}
		if python && strings.HasPrefix(s.Alias, ".") {
			l = append(l, strings.TrimSuffix(s.Path, ".")+s.Alias)
		}
		out[s.File] = l
	}
	return out
}

// lines names each area outside p that p's index depends on, with a digest of
// the paths and content hashes of its sources. It is empty for a project that
// uses nothing outside itself, whose key then stays what it was.
func (s *siblingSources) lines(p indexer.Project) []string {
	own := projectArea(p)
	if s == nil || own.path == "." {
		return nil
	}
	switch m := s.manifests[p.Language]; {
	case p.Language == indexer.LangTypeScript && s.ts != nil:
		return s.ts.walk(own, s.ts.start(own))
	case p.Language == indexer.LangPython && s.py != nil:
		return s.py.walk(own, nil)
	case m != nil:
		return m.walk(own, nil)
	}
	return nil
}

// sourceAreas is the part every language shares.
type sourceAreas struct {
	paths   []string          // the indexed files of the language, sorted
	hashes  map[string]string // their content hashes
	leads   func(area) []area
	next    map[area][]area
	digests map[area]string
}

func sourceAreasOf(files []model.File, family map[string]bool) sourceAreas {
	s := sourceAreas{hashes: map[string]string{}, next: map[area][]area{}, digests: map[area]string{}}
	for _, f := range files {
		if family[f.Language] {
			s.paths = append(s.paths, f.Path)
			s.hashes[f.Path] = f.ContentHash
		}
	}
	slices.Sort(s.paths)
	return s
}

// reached lists the areas outside own that it leads to, start included.
func (s *sourceAreas) reached(own area, start []area) []area {
	seen := map[area]bool{own: true}
	queue := []area{own}
	var out []area
	add := func(as []area) {
		for _, a := range as {
			if !seen[a] {
				seen[a] = true
				queue = append(queue, a)
			}
		}
	}
	add(start)
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		next, ok := s.next[a]
		if !ok {
			next = s.leads(a)
			s.next[a] = next
		}
		add(next)
		if !own.has(a.path) {
			out = append(out, a)
		}
	}
	return out
}

func (s *sourceAreas) walk(own area, start []area) []string {
	var lines []string
	for _, a := range s.reached(own, start) {
		lines = append(lines, "sibling:"+a.path+"\x00"+s.digest(a))
	}
	slices.Sort(lines)
	return lines
}

// area is a directory and everything below it, or one file. The repository
// root is ".".
type area struct {
	path string
	file bool
}

func (a area) has(p string) bool {
	return a.path == p || (!a.file && within(a.path, p))
}

// within reports whether p is dir or lies below it.
func within(dir, p string) bool {
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}

// aliasTable is the import aliases that apply beneath one directory.
type aliasTable struct {
	exact  map[string][]string // the whole specifier
	prefix map[string][]string // "p" for a pattern "p/*"
	other  []indexer.ScriptAlias
}

// tsSiblings follows, through every area reached, the imports the index
// recorded (relative, through a tsconfig's paths and baseUrl, and by a
// workspace package's name), the dependencies each package.json declares, and
// what the project's tsconfig names. What that leaves unseen is an undeclared
// package used only by a form of import the index does not record, such as
// import("x"), and a declaration file the index leaves out (build output).
type tsSiblings struct {
	sourceAreas
	root     string
	imports  map[string][]string
	packages map[string]bool     // directories with a package.json
	named    map[string][]string // a package's name to its directories
	deps     map[string][]string // package directory to those of its declared dependencies
	aliases  map[string]*aliasTable
}

func tsSiblingsOf(root string, files []model.File, imports map[string][]string) *tsSiblings {
	s := &tsSiblings{
		sourceAreas: sourceAreasOf(files, languageFamily(indexer.LangTypeScript)),
		root:        root, imports: imports,
		packages: map[string]bool{}, named: map[string][]string{}, deps: map[string][]string{}, aliases: map[string]*aliasTable{},
	}
	s.leads = s.leadsTo
	var configs []string
	manifests := map[string][]byte{}
	repo, err := os.OpenRoot(root)
	if err == nil {
		defer func() { _ = repo.Close() }()
	} else {
		repo = nil
	}
	for _, f := range files {
		switch path.Base(f.Path) {
		case "package.json":
			s.packages[path.Dir(f.Path)] = true
			if data, truncated, err := readKeyedInput(repo, filepath.FromSlash(f.Path)); err == nil && !truncated {
				manifests[f.Path] = data
			}
			configs = append(configs, f.Path)
		case "tsconfig.json", "jsconfig.json":
			configs = append(configs, f.Path)
		}
	}

	members := workspace.Discover(manifests)
	for _, m := range members {
		s.named[m.Name] = append(s.named[m.Name], m.Dir)
	}
	for _, m := range members {
		for _, d := range m.Deps {
			s.deps[m.Dir] = append(s.deps[m.Dir], s.named[d]...)
		}
	}
	for _, a := range indexer.ScriptAliases(root, configs) {
		dir := a.Project
		if dir == "" {
			dir = "."
		}
		t := s.aliases[dir]
		if t == nil {
			t = &aliasTable{exact: map[string][]string{}, prefix: map[string][]string{}}
			s.aliases[dir] = t
		}
		switch p, star := strings.CutSuffix(a.Pattern, "/*"); {
		case star && !strings.Contains(p, "*"):
			t.prefix[p] = append(t.prefix[p], a.Targets...)
		case !strings.Contains(a.Pattern, "*"):
			t.exact[a.Pattern] = append(t.exact[a.Pattern], a.Targets...)
		default:
			t.other = append(t.other, a)
		}
	}
	return s
}

func projectArea(p indexer.Project) area {
	return area{path: path.Clean(p.Dir)} // Clean makes "" the root, "."
}

// start is what a project leads to beyond its own files and manifest.
func (s *tsSiblings) start(own area) []area {
	var out []area
	// A project can sit below the package it belongs to (packages/app/web),
	// whose manifest is then the one that declares what it uses.
	for dir := own.path; dir != "."; dir = path.Dir(dir) {
		if s.packages[dir] {
			out = append(out, s.declared(dir)...)
			break
		}
	}
	outside := indexer.ReadTsconfigOutside(s.root, own.path)
	for _, r := range outside.Reads {
		out = append(out, s.areasOf(own, r)...)
	}
	if outside.BaseURL != "" && outside.BaseURL != own.path {
		for _, f := range s.filesIn(own) {
			for _, spec := range s.imports[f] {
				if !relativeSpecifier(spec) {
					out = append(out, s.areasOf(own, path.Join(outside.BaseURL, spec))...)
				}
			}
		}
	}
	return out
}

// leadsTo lists the areas outside a that the files and the manifest in a name.
func (s *tsSiblings) leadsTo(a area) []area {
	seen := map[area]bool{}
	var out []area
	add := func(as []area) {
		for _, b := range as {
			if !seen[b] && !a.has(b.path) {
				seen[b] = true
				out = append(out, b)
			}
		}
	}
	if !a.file {
		add(s.declared(a.path))
	}
	for _, f := range s.filesIn(a) {
		for _, spec := range s.imports[f] {
			if relativeSpecifier(spec) {
				if t := path.Join(path.Dir(f), spec); !a.has(t) {
					add(s.areasOf(a, t))
				}
				continue
			}
			// By name as well as by alias: an alias needs the source file the
			// package's entry stands for, which a built entry may not have.
			add(packageAreas(a.path, s.named[packageName(spec)]))
			for _, t := range s.aliased(path.Dir(f), spec) {
				if !a.has(t) {
					add(s.areasOf(a, t))
				}
			}
		}
	}
	return out
}

func (s *tsSiblings) declared(dir string) []area {
	return packageAreas(dir, s.deps[dir])
}

// packageAreas are the packages at dirs, without one that holds from: the
// root's package is no sibling.
func packageAreas(from string, dirs []string) []area {
	var out []area
	for _, d := range dirs {
		if !within(d, from) {
			out = append(out, area{path: d})
		}
	}
	return out
}

// packageName is the package a bare specifier names: "@x/lib" in
// "@x/lib/util", "lib" in "lib/util".
func packageName(spec string) string {
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func relativeSpecifier(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// aliased is where the aliases that apply in dir send a specifier. Every
// directory above counts, and every target: one too many costs a run of the
// indexer, one too few an outdated edge.
func (s *tsSiblings) aliased(dir, spec string) []string {
	var out []string
	for ; ; dir = path.Dir(dir) {
		if t := s.aliases[dir]; t != nil {
			out = append(out, t.exact[spec]...)
			for i := range len(spec) {
				if spec[i] == '/' {
					for _, target := range t.prefix[spec[:i]] {
						out = append(out, path.Clean(strings.Replace(target, "*", spec[i+1:], 1)))
					}
				}
			}
			for _, a := range t.other {
				before, after, _ := strings.Cut(a.Pattern, "*")
				if len(spec) >= len(before)+len(after) && strings.HasPrefix(spec, before) && strings.HasSuffix(spec, after) {
					for _, target := range a.Targets {
						out = append(out, path.Clean(strings.Replace(target, "*", spec[len(before):len(spec)-len(after)], 1)))
					}
				}
			}
		}
		if dir == "." {
			return out
		}
	}
}

// areasOf is the area a target outside from stands for: the package it lies
// in, or, with none of its own, its directory; one that holds from as well
// (the repository's root, most often) is cut down to the files of that name.
// A target no indexed source answers to has none.
func (s *tsSiblings) areasOf(from area, target string) []area {
	if path.IsAbs(target) || target == ".." || strings.HasPrefix(target, "../") || !s.exists(target) {
		return nil
	}
	for dir := target; dir != "."; dir = path.Dir(dir) {
		if s.packages[dir] {
			if within(dir, from.path) {
				break
			}
			return []area{{path: dir}}
		}
	}
	if len(s.filesIn(area{path: target})) > 0 && !within(target, from.path) {
		if _, isFile := s.hashes[target]; !isFile {
			return []area{{path: target}}
		}
	}
	if dir := path.Dir(target); !within(dir, from.path) {
		return []area{{path: dir}}
	}
	var out []area
	for _, f := range append(s.filesNamed(target), s.filesNamed(path.Join(target, "index"))...) {
		out = append(out, area{path: f, file: true})
	}
	return out
}

func (s *tsSiblings) exists(target string) bool {
	return len(s.filesNamed(target)) > 0 || len(s.filesIn(area{path: target})) > 0
}

// filesNamed lists the files a specifier's path can mean: itself, or with an
// extension put on, or in place of the .js a TypeScript import writes.
func (s *tsSiblings) filesNamed(target string) []string {
	if target == "." {
		return nil
	}
	stem := target
	switch path.Ext(target) {
	case ".js", ".jsx", ".mjs", ".cjs":
		stem = strings.TrimSuffix(target, path.Ext(target))
	}
	var out []string
	i, _ := slices.BinarySearch(s.paths, stem)
	for ; i < len(s.paths) && strings.HasPrefix(s.paths[i], stem); i++ {
		if rest := s.paths[i][len(stem):]; rest == "" || (rest[0] == '.' && !strings.Contains(rest, "/")) {
			out = append(out, s.paths[i])
		}
	}
	return out
}

// filesIn lists the sources in an area, sorted.
func (s *sourceAreas) filesIn(a area) []string {
	if a.path == "." {
		return s.paths
	}
	if a.file {
		if _, ok := s.hashes[a.path]; ok {
			return []string{a.path}
		}
		return nil
	}
	from, _ := slices.BinarySearch(s.paths, a.path+"/")
	to, _ := slices.BinarySearch(s.paths, a.path+"0") // '0' follows '/'
	return s.paths[from:to]
}

func (s *sourceAreas) digest(a area) string {
	if d, ok := s.digests[a]; ok {
		return d
	}
	h := sha256.New()
	for _, f := range s.filesIn(a) {
		_, _ = io.WriteString(h, f+"\x00"+s.hashes[f]+"\x00")
	}
	d := hex.EncodeToString(h.Sum(nil))
	s.digests[a] = d
	return d
}
